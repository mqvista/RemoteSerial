// Package remote 是控制端：保存远端、保持连接，把远端的串口与管理界面开在本机端口上。
//
// 每台启用的远端有一个 peerLink，它一直挂着一条 watch 连接：连得上就是在线，设备清单随它推送，断了就
// 重连。使用设备时另开连接（link 包，一条连接一个目标）。watch 断开时其余连接一并断开，本机的串口软件
// 能立刻知道，不必等 TCP 自己超时。
//
// 远端的地址与令牌都是秘密，整个清单经 internal/secret 保存；Status 里没有秘密。
package remote

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"tailscale.com/types/key"

	"rsagent/internal/link"
	"rsagent/internal/msg"
	"rsagent/internal/secret"
	"rsagent/internal/update"
	"rsagent/internal/vserial"
)

// Remote 是保存的一台远端。
type Remote struct {
	ID       string    `json:"id"`
	Name     string    `json:"name,omitempty"` // 空时用远端自报的电脑名
	Address  string    `json:"address"`        // link.Address.String()，Tailcat 地址整串都是秘密
	Token    string    `json:"token,omitempty"`
	Enabled  bool      `json:"enabled"`
	Forwards []Forward `json:"forwards,omitempty"`
	Updating string    `json:"updating,omitempty"` // 已让它安装、还没有确认的版本（update.go）
}

// Forward 是一个本机端口，只监听 127.0.0.1。
type Forward struct {
	Target  string `json:"target"`           // link.TargetSerial、link.TargetForward、link.TargetUSB 或 link.TargetWeb
	Device  string `json:"device,omitempty"` // 设备编号，web 时为空
	Name    string `json:"name,omitempty"`   // 设备名，远端不在线时显示
	Port    int    `json:"port"`             // 0 表示自动选择，保存的是选定的端口
	Form    string `json:"form,omitempty"`   // 串口：link.FormControl（RFC2217）或 link.FormRaw；端口转发：link.FormTCP 或 link.FormUDP
	Enabled bool   `json:"enabled"`
	Virtual bool   `json:"virtual,omitempty"` // 串口：另在本机给出虚拟串口（R-011），与本机端口各自开关；USB 设备：接到本机（R-015）
}

func (f Forward) key() string { return f.Target + "/" + f.Device }

// Options 是 Manager 的参数。
type Options struct {
	Dir         string
	Log         *slog.Logger
	Name        string // 本机名，显示在远端的授权列表里
	DialTailnet func(ctx context.Context, network, addr string) (net.Conn, error)
	OnChange    func()
	Releases    Releases // 升级远端用的安装文件，空表示不支持
}

// Manager 管理全部远端。
type Manager struct {
	o       Options
	key     key.NodePrivate // 本机的 Tailcat 身份，远端按它授权
	certKey string          // 直连证书的指纹，缩短的
	ctx     context.Context
	cancel  context.CancelFunc

	opMu sync.Mutex // 串行化改动、落盘与启停；持有它时可以再取 mu，反过来不行

	mu      sync.Mutex
	remotes []Remote
	links   map[string]*peerLink
	updates map[string]UpdateStatus
	probes  map[string]*probe // tailnet 地址 → 是不是 rsagent

	probing    chan struct{}
	background sync.WaitGroup
}

// New 读入保存的远端并开始连接。
func New(o Options) (*Manager, error) {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.OnChange == nil {
		o.OnChange = func() {}
	}
	m := &Manager{o: o, links: map[string]*peerLink{}, updates: map[string]UpdateStatus{}, probes: map[string]*probe{}, probing: make(chan struct{}, maxProbes)}
	if err := secret.ReadJSON(m.path(), &m.remotes); err != nil {
		return nil, err
	}
	var err error
	if m.key, err = loadKey(filepath.Join(o.Dir, "client.dat")); err != nil {
		return nil, err
	}
	_, fp, err := link.LoadCert(o.Dir)
	if err != nil {
		return nil, err
	}
	m.certKey = link.ShortKey(fp)
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.reconcile()
	for _, r := range m.snapshot() {
		if r.Updating != "" {
			m.background.Go(func() { m.confirmUpdate(r.ID, r.Updating) })
		}
	}
	return m, nil
}

func (m *Manager) path() string { return filepath.Join(m.o.Dir, "remotes.dat") }

// loadKey 读出本机的 Tailcat 身份，第一次使用时生成。读不出已有的文件时返回错误，不擅自换掉：
// 那会让每台远端都要重新批准。
func loadKey(path string) (key.NodePrivate, error) {
	var s struct {
		Key key.NodePrivate `json:"key"`
	}
	if err := secret.ReadJSON(path, &s); err != nil {
		return s.Key, err
	}
	if s.Key.IsZero() {
		s.Key = key.NewNode()
		return s.Key, secret.WriteJSON(path, s)
	}
	return s.Key, nil
}

// Close 断开全部远端并关闭本机端口。
func (m *Manager) Close() {
	defer m.background.Wait()
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.cancel()
	m.mu.Lock()
	links := m.links
	m.links = map[string]*peerLink{}
	m.mu.Unlock()
	for _, l := range links {
		l.stop()
	}
}

// PublicKey 返回本机缩短的公钥，供使用者与远端待批准列表中的核对。
func (m *Manager) PublicKey() string { return link.ShortKey(m.key.Public().String()) }

// modify 在副本上改动，落盘成功后才生效。
func (m *Manager) modify(change func([]Remote) ([]Remote, error)) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	next, err := change(m.snapshot())
	if err != nil {
		return err
	}
	if err := secret.WriteJSON(m.path(), next); err != nil {
		return err
	}
	m.mu.Lock()
	m.remotes = next
	m.mu.Unlock()
	m.reconcile()
	m.o.OnChange()
	return nil
}

func (m *Manager) snapshot() []Remote {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.remotes)
	for i := range out {
		out[i].Forwards = slices.Clone(out[i].Forwards)
	}
	return out
}

// change 改动一台远端。
func (m *Manager) change(id string, f func(r *Remote, all []Remote) error) error {
	return m.modify(func(all []Remote) ([]Remote, error) {
		i := slices.IndexFunc(all, func(r Remote) bool { return r.ID == id })
		if i < 0 {
			return nil, msg.RemoteNotFound()
		}
		return all, f(&all[i], all)
	})
}

// reconcile 让运行中的连接与清单一致：地址、令牌没变的不受影响。调用方持有 opMu。
func (m *Manager) reconcile() {
	want := map[string]Remote{}
	for _, r := range m.snapshot() {
		if r.Enabled {
			want[r.ID] = r
		}
	}
	m.mu.Lock()
	var stale []*peerLink
	for id, l := range m.links {
		if r, ok := want[id]; !ok || r.Address != l.saved.Address || r.Token != l.saved.Token {
			stale = append(stale, l)
			delete(m.links, id)
		}
	}
	m.mu.Unlock()
	for _, l := range stale {
		l.stop()
	}
	if m.ctx.Err() != nil {
		return
	}
	for id, r := range want {
		m.mu.Lock()
		l := m.links[id]
		m.mu.Unlock()
		if l == nil {
			l = m.startLink(r)
			m.mu.Lock()
			m.links[id] = l
			m.mu.Unlock()
		}
		l.setForwards(r.Forwards)
		l.setVirtuals(r.Forwards)
	}
}

// Add 保存一台远端并开始连接。token 为空时用地址中带的。
func (m *Manager) Add(name, address, token string) (id string, err error) {
	addr, tok, err := parse(address, token)
	if err != nil {
		return "", err
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	id = hex.EncodeToString(b)
	return id, m.modify(func(all []Remote) ([]Remote, error) {
		if err := checkUnique(all, id, addr); err != nil {
			return nil, err
		}
		return append(all, Remote{ID: id, Name: strings.TrimSpace(name), Address: addr, Token: tok, Enabled: true}), nil
	})
}

func parse(address, token string) (string, string, error) {
	a, err := link.ParseAddress(address)
	if err != nil {
		return "", "", err
	}
	return a.String(), cmp.Or(strings.TrimSpace(token), a.Token), nil
}

func checkUnique(all []Remote, id, addr string) error {
	for _, r := range all {
		if r.ID != id && r.Address == addr {
			return msg.RemoteExists()
		}
	}
	return nil
}

// Update 改名称、地址或令牌。name 为 nil 表示不改；address 与 token 为空表示不改：它们是秘密，界面拿不到原值。
func (m *Manager) Update(id string, name *string, address, token string) error {
	return m.change(id, func(r *Remote, all []Remote) error {
		if name != nil {
			r.Name = strings.TrimSpace(*name)
		}
		if strings.TrimSpace(address) != "" {
			addr, tok, err := parse(address, token)
			if err != nil {
				return err
			}
			if err := checkUnique(all, id, addr); err != nil {
				return err
			}
			if addr != r.Address {
				r.Address, r.Token = addr, "" // 旧令牌属于旧地址，不能发给新的
			}
			token = tok
		}
		if t := strings.TrimSpace(token); t != "" {
			r.Token = t
		}
		return nil
	})
}

// SetEnabled 连接或断开一台远端；停用时它的本机端口也关闭。
func (m *Manager) SetEnabled(id string, on bool) error {
	return m.change(id, func(r *Remote, _ []Remote) error {
		r.Enabled = on
		return nil
	})
}

// Remove 删除一台远端。
func (m *Manager) Remove(id string) error {
	return m.modify(func(all []Remote) ([]Remote, error) {
		n := len(all)
		if all = slices.DeleteFunc(all, func(r Remote) bool { return r.ID == id }); len(all) == n {
			return nil, msg.RemoteNotFound()
		}
		return all, nil
	})
}

// SetForward 新增或改动一个本机端口，按目标与设备认定；返回实际使用的端口。
func (m *Manager) SetForward(id string, f Forward) (int, error) {
	switch {
	case f.Target == link.TargetWeb:
		f.Device, f.Form, f.Virtual = "", "", false
	case f.Target == link.TargetSerial && f.Device != "" && (f.Form == link.FormControl || f.Form == link.FormRaw):
	case f.Target == link.TargetForward && f.Device != "" && (f.Form == link.FormTCP || f.Form == link.FormUDP):
		f.Virtual = false
	case f.Target == link.TargetUSB && f.Device != "":
		f.Form, f.Port, f.Enabled = link.FormUSBIP, 0, false
	default:
		return 0, msg.RemoteBadForward()
	}
	if f.Target == link.TargetUSB {
		if f.Virtual && !canUseUSB() {
			return 0, msg.UsbUnsupported()
		}
	} else if f.Virtual && !vserial.Supported() {
		return 0, msg.VirtualUnsupported()
	}
	if f.Port < 0 || f.Port > 65535 {
		return 0, msg.AddressBadHostPort(f.Port)
	}
	err := m.change(id, func(r *Remote, all []Remote) error {
		used := map[int]bool{}
		for _, x := range all {
			for _, y := range x.Forwards {
				if x.ID != id || y.key() != f.key() {
					used[y.Port] = true
				}
			}
		}
		if f.Port == 0 && !f.Enabled {
			// 只用虚拟串口，不占端口
		} else if f.Port == 0 {
			if f.Port = freePort(used, f); f.Port == 0 {
				return msg.RemoteNoFreePort()
			}
		} else if used[f.Port] {
			return msg.RemotePortTaken(f.Port)
		}
		if i := slices.IndexFunc(r.Forwards, func(x Forward) bool { return x.key() == f.key() }); i >= 0 {
			r.Forwards[i] = f
		} else {
			r.Forwards = append(r.Forwards, f)
		}
		return nil
	})
	return f.Port, err
}

// RemoveForward 删除一个本机端口。
func (m *Manager) RemoveForward(id, target, device string) error {
	k := Forward{Target: target, Device: device}.key()
	return m.change(id, func(r *Remote, _ []Remote) error {
		r.Forwards = slices.DeleteFunc(r.Forwards, func(f Forward) bool { return f.key() == k })
		return nil
	})
}

// 自动分配本机端口的范围，避开程序自己的端口。
const (
	autoPortMin = 7901
	autoPortMax = 7999
)

func freePort(used map[int]bool, f Forward) int {
	for p := autoPortMin; p <= autoPortMax; p++ {
		if used[p] {
			continue
		}
		f.Port = p
		if ln, err := listenLocal(f); err == nil {
			_ = ln.Close()
			return p
		}
	}
	return 0
}

// listenLocal 打开一个本机端口：UDP 的转发为 net.PacketConn，其余为 net.Listener。
func listenLocal(f Forward) (io.Closer, error) {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(f.Port))
	if f.Target == link.TargetForward && f.Form == link.FormUDP {
		return net.ListenPacket("udp", addr)
	}
	return net.Listen("tcp", addr)
}

func (m *Manager) link(id string) *peerLink {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.links[id]
}

// Retry 立即重连；被远端拒绝而停下的远端也由它重新开始。
func (m *Manager) Retry(id string) error {
	l := m.link(id)
	if l == nil {
		return msg.RemoteNotFound()
	}
	select {
	case l.retry <- struct{}{}:
	default:
	}
	return nil
}

// Open 打开远端的一个目标，返回的连接上只有目标的数据。远端不在线时立即返回错误。
func (m *Manager) Open(ctx context.Context, id string, target, device, form string) (net.Conn, error) {
	l := m.link(id)
	if l == nil {
		return nil, msg.RemoteNotOnline()
	}
	return l.openTarget(ctx, link.Hello{Target: target, ID: device, Form: form})
}

// 远端的状态。
const (
	StateOff        = "off"
	StateConnecting = "connecting"
	StateOnline     = "online"
	StatePairing    = "pairing" // 等待远端批准，会一直重试
	StateRefused    = "refused" // 远端明确拒绝，停下等 Retry
	StateOffline    = "offline" // 连不上，会自动重试
)

// Path 是数据实际走的路径，未知时为空。
type Path struct {
	Addr  string `json:"addr,omitempty"`  // 直连的对端地址
	Relay string `json:"relay,omitempty"` // 经过的中继
}

// Status 是一台远端的显示内容，不含秘密。
type Status struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Channel  string          `json:"channel"`
	Address  string          `json:"address"`
	Key      string          `json:"key,omitempty"` // 本机在这个通道上的指纹，与对方待批准列表中的核对
	HasToken bool            `json:"hasToken"`
	Enabled  bool            `json:"enabled"`
	State    string          `json:"state"`
	Problem  *msg.Payload    `json:"problem,omitempty"`
	Since    time.Time       `json:"since,omitzero"` // 进入当前状态的时间
	RTTMs    float64         `json:"rttMs,omitempty"`
	Path     Path            `json:"path"`
	Info     *link.Info      `json:"info,omitempty"` // 离线后保留最后一次的内容
	Forwards []ForwardStatus `json:"forwards"`
	UpdateTo string          `json:"updateTo,omitempty"` // 可以升级到的版本
	Update   *UpdateStatus   `json:"update,omitempty"`   // 最近一次升级
}

// ForwardStatus 是一个本机端口的状态。
type ForwardStatus struct {
	Forward
	Listening bool         `json:"listening"`
	Clients   int          `json:"clients"`
	Problem   *msg.Payload `json:"problem,omitempty"`

	VirtualPort    string       `json:"virtualPort,omitempty"` // 系统分配的串口名；macOS 上为路径；USB 设备没有
	VirtualOpen    bool         `json:"virtualOpen,omitempty"` // USB 设备：已接到本机
	VirtualProblem *msg.Payload `json:"virtualProblem,omitempty"`
}

// Status 返回全部远端的状态，按保存的顺序。
func (m *Manager) Status() []Status {
	out := []Status{}
	latest := ""
	if m.o.Releases != nil {
		if l := m.o.Releases.Status().Latest; l != nil {
			latest = l.Version
		}
	}
	for _, r := range m.snapshot() {
		s := Status{ID: r.ID, Name: r.Name, HasToken: r.Token != "", Enabled: r.Enabled, State: StateOff, Forwards: []ForwardStatus{}}
		if a, err := link.ParseAddress(r.Address); err == nil {
			s.Channel, s.Address = a.Channel, a.Display()
			switch a.Channel {
			case link.ChannelTailcat:
				s.Key = m.PublicKey()
			case link.ChannelDirect:
				s.Key = m.certKey
			}
		}
		l := m.link(r.ID)
		if l != nil {
			l.fill(&s)
		}
		for _, f := range r.Forwards {
			fs := ForwardStatus{Forward: f}
			if l != nil {
				l.fillForward(&fs)
				l.fillVirtual(&fs)
			}
			s.Forwards = append(s.Forwards, fs)
		}
		if s.Name == "" && s.Info != nil {
			s.Name = s.Info.Name
		}
		s.Name = cmp.Or(s.Name, s.Address)
		if latest != "" && s.Info != nil && update.Newer(s.Info.Version, latest) {
			s.UpdateTo = latest
		}
		m.mu.Lock()
		if u, ok := m.updates[r.ID]; ok {
			s.Update = &u
		}
		m.mu.Unlock()
		out = append(out, s)
	}
	return out
}

// problemOf 把错误转成发给界面的内容；远端的拒绝按原因码显示。
func problemOf(err error) *msg.Payload {
	if err == nil {
		return nil
	}
	if e, ok := refusal(err); ok {
		return &msg.Payload{Msg: msg.Msg{Code: "link." + string(e.Code)}}
	}
	p := msg.PayloadOf(err)
	return &p
}
