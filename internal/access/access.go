// Package access 决定谁能连入这台电脑，并登记全部连接。它自己监听 Tailcat 与直连两个通道，认证后把连接
// 交给管理界面、设备清单或串口；tailnet 来的连接由管理端口与串口端口接下，再到这里认证与登记（tailnet.go）。
//
// 一条连接的经过：通道建立（WireGuard 或 TLS）→ 读 Hello → store.authorize 判断 → 登记为 session →
// 再查一次信任 → 回 Reply → 交给目标。先登记再复查，吊销与正在进行的握手才不会错过彼此：吊销先改
// 名单再断开已登记的连接，两者无论谁先，结果都是断开。
//
// 发给界面的只有状态代码与原始报错，文字由显示的一端生成（R-009）。
package access

import (
	"context"
	"log/slog"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tailscale/tailcat"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/msg"
)

// Device 是可以被远端使用的一个设备。
type Device interface {
	// Check 在答复对方之前调用，返回不能使用的原因。
	Check() link.Code
	// Serve 接管 c 并立即返回，用完时关闭 c。control 表示带波特率与控制线。
	Serve(c net.Conn, label string, control bool)
}

// Forward 是一条端口转发，或一个 USB 设备：答复对方之前先连上目标，之后原样转发。
type Forward interface {
	// Open 在答复对方之前连上目标；不能使用时返回原因。
	Open(ctx context.Context, form string) (net.Conn, link.Code)
	// Serve 在 c 与 target 之间转发并立即返回，用完时关闭两者。
	Serve(c, target net.Conn)
}

// Options 是 Host 的参数。
type Options struct {
	Dir       string // 密钥、证书与信任名单
	Log       *slog.Logger
	Web       func(ctx context.Context, ln net.Listener) // 在 ln 上提供管理界面，阻塞到 ctx 取消
	Serial    func(id string) (Device, bool)
	Forward   func(id string) (Forward, bool)
	USB       func(id string) (Forward, bool)
	Info      func() link.Info // 发给控制端的概况与设备清单
	OnActive  func(bool)       // Tailcat 与直连有没有开启
	OnTailnet func(bool)       // tailnet 侧要不要监听
	OnChange  func()
}

// 同时进行的握手数上限。通过认证的连接不占名额。
const (
	maxHandshakes        = 64
	maxHandshakesPerHost = 16
)

// Host 管理两个通道的监听与全部接入。
type Host struct {
	o        Options
	store    *store
	ctx      context.Context
	cancel   context.CancelFunc
	web      *connListener
	webWG    sync.WaitGroup
	channels atomic.Pointer[config.Channels]

	pickRegion regionPicker // 测试时替换

	opMu    sync.Mutex // 串行化 Apply、ResetTailcat、Close
	cfg     config.Channels
	tailcat *runner
	direct  *runner

	mu         sync.Mutex
	sessions   map[*session]struct{}
	handshakes map[string]int // 来源 → 正在进行的握手
	inProgress int
	tc         TailcatStatus
	tcServer   *tailcat.Server
	tcAddr     string
	di         DirectStatus
}

// New 读入信任名单。通道在 Apply 之后才开启。
func New(o Options) (*Host, error) {
	st, err := openStore(o.Dir)
	if err != nil {
		return nil, err
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.OnChange == nil {
		o.OnChange = func() {}
	}
	if o.OnActive == nil {
		o.OnActive = func(bool) {}
	}
	if o.OnTailnet == nil {
		o.OnTailnet = func(bool) {}
	}
	h := &Host{
		o: o, store: st, web: newConnListener(), pickRegion: pickRegion,
		sessions: map[*session]struct{}{}, handshakes: map[string]int{},
		tc: TailcatStatus{State: StateOff}, di: DirectStatus{State: StateOff},
	}
	h.channels.Store(&config.Channels{})
	h.ctx, h.cancel = context.WithCancel(context.Background())
	if o.Web != nil {
		h.webWG.Go(func() { o.Web(h.ctx, h.web) })
	}
	return h, nil
}

// runner 是一个通道的监听循环。
type runner struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (h *Host) start(run func(context.Context)) *runner {
	ctx, cancel := context.WithCancel(h.ctx)
	r := &runner{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(r.done)
		run(ctx)
	}()
	return r
}

// stop 停止监听并断开这个通道的全部连接，返回时都已结束。
func (h *Host) stop(r *runner, channel string) {
	if r == nil {
		return
	}
	r.cancel()
	<-r.done
	h.closeSessions(func(s *session) bool { return s.peer.Channel == channel })
}

// Apply 按配置开启或关闭通道，没有变化的通道不受影响。不再被允许的连接随即断开。
func (h *Host) Apply(cfg config.Channels) {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	if h.ctx.Err() != nil {
		return
	}
	old := h.cfg
	h.cfg = cfg
	h.channels.Store(&cfg)
	h.closeSessions(func(s *session) bool { return s.peer.open && !h.trusted(s.peer) })
	h.o.OnTailnet(cfg.Tailscale.Enabled)
	if !cfg.Tailscale.Enabled {
		h.closeSessions(func(s *session) bool { return s.peer.Channel == link.ChannelTailscale })
	}
	active := cfg.Tailcat.Enabled || cfg.Direct.Enabled
	if active {
		h.o.OnActive(true)
	}
	if t, was := cfg.Tailcat, old.Tailcat; t.Enabled != was.Enabled || (t.Enabled && t.DERPMapURL != was.DERPMapURL) {
		h.restartTailcat()
	}
	if cfg.Direct != old.Direct {
		h.stop(h.direct, link.ChannelDirect)
		h.direct = nil
		if cfg.Direct.Enabled {
			d := cfg.Direct
			h.setDirect(DirectStatus{State: StateStarting})
			h.direct = h.start(func(ctx context.Context) { h.runDirect(ctx, d) })
		}
	}
	if !active {
		h.o.OnActive(false)
	}
}

// restartTailcat 按 h.cfg 重新开启或关闭 Tailcat。调用方持有 opMu。
func (h *Host) restartTailcat() {
	h.stop(h.tailcat, link.ChannelTailcat)
	h.tailcat = nil
	if h.cfg.Tailcat.Enabled {
		url := h.cfg.Tailcat.DERPMapURL
		h.setTailcat(TailcatStatus{State: StateStarting}, nil, "")
		h.tailcat = h.start(func(ctx context.Context) { h.runTailcat(ctx, url) })
	}
}

// Close 关闭全部通道与连接。
func (h *Host) Close() {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.stop(h.tailcat, link.ChannelTailcat)
	h.stop(h.direct, link.ChannelDirect)
	h.tailcat, h.direct = nil, nil
	h.cancel()
	h.closeSessions(func(*session) bool { return true })
	_ = h.web.Close()
	h.webWG.Wait()
}

// Decide 处理一条待批准的请求：DecideApprove、DecideOnce、DecideReject 或 DecideBlock。
func (h *Host) Decide(id, decision string) error {
	peerKey, err := h.store.decide(id, decision)
	if err != nil {
		return err
	}
	if decision == DecideBlock {
		h.closeSessions(func(s *session) bool { return s.peer.peerKey == peerKey })
		h.forget(peerKey)
	}
	h.o.Log.Info("access request decided", "decision", decision, "key", link.ShortKey(peerKey))
	h.o.OnChange()
	return nil
}

// NewToken 新建令牌，明文只返回这一次。
func (h *Host) NewToken(name string) (id, token string, err error) {
	e, token, err := h.store.newToken(name)
	if err != nil {
		return "", "", err
	}
	h.o.Log.Info("access token created", "name", e.Name)
	h.o.OnChange()
	return e.ID, token, nil
}

// Revoke 吊销一条信任或令牌并立即断开用它的全部连接；对拉黑的条目则是解除拉黑。
func (h *Host) Revoke(id string) error {
	if err := h.store.remove(id); err != nil {
		return err
	}
	n := h.closeSessions(func(s *session) bool { return s.peer.ID == id || !h.trusted(s.peer) })
	h.o.Log.Info("access revoked", "id", id, "closed", n)
	h.o.OnChange()
	return nil
}

// Disconnect 断开一个控制端的全部连接，并在一分钟内拒绝它：控制端会自动重连，只断开没有意义。
func (h *Host) Disconnect(peerID string) error {
	h.store.hold(peerID)
	h.store.endOnce(peerID)
	if h.closeSessions(func(s *session) bool { return s.peer.ID == peerID }) == 0 {
		h.store.release(peerID)
		return msg.AccessNotConnected()
	}
	h.o.OnChange()
	return nil
}

// ResetTailcat 换掉 Tailcat 密钥，旧地址随即失效。信任名单不变。
func (h *Host) ResetTailcat() error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.stop(h.tailcat, link.ChannelTailcat)
	h.tailcat = nil
	err := h.saveIdentity(newIdentity())
	h.restartTailcat()
	return err
}

// TailcatAddress 返回给控制端用的地址。整串都是秘密，只在用户要复制时取。
func (h *Host) TailcatAddress() (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.tcAddr == "" {
		return "", msg.AccessChannelNotOnline()
	}
	return h.tcAddr, nil
}

// 通道状态。
const (
	StateOff      = "off"
	StateStarting = "starting"
	StateOnline   = "online"
	StateError    = "error" // 会自动重试
)

// TailcatStatus 是 Tailcat 通道的状态。
type TailcatStatus struct {
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"` // 原始报错
	Key    string `json:"key,omitempty"`    // 缩短的公钥，供核对
	Region string `json:"region,omitempty"`
}

// DirectStatus 是直连通道的状态。
type DirectStatus struct {
	State       string `json:"state"`
	Detail      string `json:"detail,omitempty"`
	Listen      string `json:"listen,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

// Session 是一条已通过认证的连接。
type Session struct {
	Peer
	Target string    `json:"target"`
	Device string    `json:"device,omitempty"`
	Remote string    `json:"remote,omitempty"` // 对端的实际地址；经中继时为空
	Relay  string    `json:"relay,omitempty"`
	Since  time.Time `json:"since"`
	Count  int       `json:"count,omitempty"` // 合成一行的连接数；只有端口转发会合并
}

// 授权的种类。
const (
	GrantKey   = "key"
	GrantToken = "token"
)

// Grant 是信任名单中一条的显示内容，不含令牌的哈希。
type Grant struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Channel  string    `json:"channel,omitempty"` // 令牌不限通道，为空
	Key      string    `json:"key,omitempty"`
	Blocked  bool      `json:"blocked,omitempty"`
	Once     bool      `json:"once,omitempty"` // 单次授权，断开后失效
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"lastSeen,omitzero"`
}

// Status 是界面需要的全部内容，不含任何秘密。
type Status struct {
	Tailcat  TailcatStatus `json:"tailcat"`
	Direct   DirectStatus  `json:"direct"`
	Pending  []Pending     `json:"pending"`
	Grants   []Grant       `json:"grants"`
	Sessions []Session     `json:"sessions"`
}

// Status 返回当前状态。
func (h *Host) Status() Status {
	entries, pending := h.store.snapshot()
	out := Status{Pending: pending, Grants: []Grant{}, Sessions: []Session{}}
	for _, e := range entries {
		g := Grant{ID: e.ID, Name: e.Name, Kind: GrantToken, Blocked: e.Blocked, Once: e.Once, Created: e.Created, LastSeen: e.LastSeen}
		if e.PeerKey != "" {
			g.Kind, g.Channel, g.Key = GrantKey, link.ChannelOfKey(e.PeerKey), link.KeyLabel(e.PeerKey)
		}
		out.Grants = append(out.Grants, g)
	}
	h.mu.Lock()
	out.Tailcat, out.Direct = h.tc, h.di
	srv := h.tcServer
	live := make([]*session, 0, len(h.sessions))
	for s := range h.sessions {
		live = append(live, s)
	}
	h.mu.Unlock()
	paths := tailcatPaths(srv)
	sort.Slice(live, func(i, j int) bool { return live[i].since.Before(live[j].since) })
	merged := map[[2]string]int{} // 设备与转发 → 在 out.Sessions 中的位置
	for _, s := range live {
		if s.target == link.TargetForward {
			k := [2]string{s.peer.ID, s.device}
			if i, ok := merged[k]; ok {
				out.Sessions[i].Count++
				continue
			}
			merged[k] = len(out.Sessions)
		}
		v := Session{Peer: s.peer, Target: s.target, Device: s.device, Since: s.since}
		if s.peer.Channel == link.ChannelTailcat {
			p := paths[s.peer.peerKey]
			v.Remote, v.Relay = p.addr, p.relay
		} else {
			v.Remote = s.RemoteAddr().String()
		}
		if s.target == link.TargetForward {
			v.Count = 1
		}
		out.Sessions = append(out.Sessions, v)
	}
	return out
}
