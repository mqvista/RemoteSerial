// Package tsnode 封装 Tailscale 节点：登录、状态机、持久化、监听与身份查询。
//
// 有两种后端：内嵌 tsnet 节点（embedded，默认），或系统自带的 tailscaled（system，见 system.go）。
//
// 状态持久化由 tsnet 自己完成，存放在 StateDir/tailscaled.state。再次启动时
// tsnet 发现已有状态就忽略 AuthKey，所以"记住登录"不需要额外代码。
// auth key 只在首次入网时经过内存，不写入任何文件。
package tsnode

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"tailscale.com/client/local"
	_ "tailscale.com/feature/oauthkey" // 让 tskey-client-… 形式的 OAuth client secret 可当 auth key 用
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"

	"rsagent/internal/i18n"
	"rsagent/internal/msg"
	"rsagent/internal/systs"
)

// State 是对界面暴露的节点状态。
type State string

const (
	StateNotConfigured    State = "NotConfigured"    // 没有持久化状态，也没在运行
	StateStarting         State = "Starting"         // 正在连接控制服务器
	StateNeedsLogin       State = "NeedsLogin"       // 控制服务器要求登录，auth key 无效或缺失
	StateNeedsMachineAuth State = "NeedsMachineAuth" // 等待管理员在后台批准
	StateRunning          State = "Running"
	StateStopped          State = "Stopped" // 已有状态但节点未运行
	StateError            State = "Error"
	StateNotInstalled     State = "NotInstalled" // system 后端：系统未安装 tailscale
	StateNotRunning       State = "NotRunning"   // system 后端：已安装但 tailscaled 未运行
)

// Config 是节点参数，来自配置文件。
type Config struct {
	StateDir        string
	Hostname        string
	ControlURL      string
	UDPPort         uint16
	AdvertiseRoutes []string
	Tags            []string // 申请的 tag，每次启动都通过 AdvertiseTags 带上
	Backend         string   // embedded | system
	Socket          string   // system 后端的 LocalAPI socket
}

// Snapshot 是某一时刻的节点状态，可直接序列化给界面。
type Snapshot struct {
	State         State        `json:"state"`
	Hostname      string       `json:"hostname"`
	ControlURL    string       `json:"controlURL"`
	HasState      bool         `json:"hasState"`
	IP            string       `json:"ip,omitempty"`
	IPv6          string       `json:"ipv6,omitempty"`
	DNSName       string       `json:"dnsName,omitempty"`
	Tailnet       string       `json:"tailnet,omitempty"`
	LoginName     string       `json:"loginName,omitempty"`
	Tags          []string     `json:"tags,omitempty"`
	KeyExpiry     *time.Time   `json:"keyExpiry,omitempty"`
	AdvertiseTags []string     `json:"advertiseTags,omitempty"` // 配置中申请的 tag
	HomeRelay     string       `json:"homeRelay,omitempty"`     // 当前首选 DERP 区域代码
	AuthURL       string       `json:"authURL,omitempty"`       // 控制服务器要求交互式认证时给出的链接
	Problem       *msg.Payload `json:"problem,omitempty"`       // 最近一次错误，或需要用户做的事
	Message       string       `json:"message,omitempty"`       // 与 Problem 相同，现成的文字，供 LuCI 使用
	Since         time.Time    `json:"since"`                   // 进入当前状态的时间
	Backend       string       `json:"backend"`                 // embedded | system
	System        *systs.Info  `json:"system,omitempty"`        // system 后端：系统 tailscale 的检测结果
}

// Peer 是 tailnet 中一个对端的摘要，用于诊断直连还是中转。
type Peer struct {
	Name          string    `json:"name"`
	HostName      string    `json:"hostName"`
	IP            string    `json:"ip"`
	OS            string    `json:"os"`
	Online        bool      `json:"online"`
	Direct        bool      `json:"direct"`
	CurAddr       string    `json:"curAddr,omitempty"`
	Relay         string    `json:"relay,omitempty"`
	LastHandshake time.Time `json:"lastHandshake"`
	RxBytes       int64     `json:"rxBytes"`
	TxBytes       int64     `json:"txBytes"`
}

// Identity 是通过 WhoIs 查到的请求方身份。
type Identity struct {
	ID          string   `json:"id,omitempty"` // 节点编号，改名不变
	LoginName   string   `json:"loginName"`
	DisplayName string   `json:"displayName"`
	Node        string   `json:"node"`
	Tags        []string `json:"tags,omitempty"`
}

// Hooks 是节点生命周期回调，app 在这里创建和回收 tailnet 侧的监听。
type Hooks struct {
	OnStarted func(n *Node)  // tsnet.Server 已 Start，可以 Listen
	OnStopped func()         // tsnet.Server 已 Close，监听已失效
	OnChange  func(Snapshot) // 任何状态变化
}

// Node 是一个内嵌 tsnet 节点。零值不可用，用 New 创建。
type Node struct {
	cfg   Config
	log   *slog.Logger
	hooks Hooks

	applyMu       sync.Mutex // 状态变化与定时重读逐个处理，先于 mu 取得
	mu            sync.Mutex
	srv           *tsnet.Server
	lc            *local.Client
	snap          Snapshot
	problem       error // 最近一次错误或需要用户做的事
	routePrefixes []netip.Prefix
	// interactive 表示正在用浏览器登录（没有 auth key），等待用户打开认证链接或扫码
	interactive bool
	cancel      context.CancelFunc

	// system 后端
	sys        systs.Info
	sysCancel  context.CancelFunc
	sysDone    chan struct{}
	sysPoke    chan struct{}
	attached   bool // 已调用 OnStarted
	attachedIP string
	sysLns     map[*trackedListener]struct{}
}

// New 创建节点对象，不启动。
func New(cfg Config, log *slog.Logger, hooks Hooks) *Node {
	n := &Node{
		cfg:           cfg,
		log:           log,
		hooks:         hooks,
		routePrefixes: parseValidPrefixes(cfg.AdvertiseRoutes),
		sysPoke:       make(chan struct{}, 1),
	}
	if cfg.Backend != BackendSystem {
		n.cfg.Backend = BackendEmbedded
	}
	n.snap = Snapshot{
		Backend:       n.cfg.Backend,
		State:         StateNotConfigured,
		Hostname:      cfg.Hostname,
		ControlURL:    cfg.ControlURL,
		AdvertiseTags: append([]string(nil), cfg.Tags...),
		HasState:      n.HasState(),
		Since:         time.Now(),
	}
	if n.snap.HasState {
		n.snap.State = StateStopped
	}
	if n.System() {
		// 节点名由系统 tailscaled 决定（通常是路由器的主机名），连上后从状态里读取
		n.snap.Hostname = ""
	}
	return n
}

// Config 返回当前配置副本。
func (n *Node) Config() Config {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg
}

// UpdateConfig 更新主机名和控制服务器地址，仅在节点未运行时允许。
func (n *Node) UpdateConfig(hostname, controlURL string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.srv != nil && !n.System() {
		return msg.TailscaleStopFirst()
	}
	if hostname != "" {
		n.cfg.Hostname = hostname
		n.snap.Hostname = hostname
	}
	n.cfg.ControlURL = controlURL
	n.snap.ControlURL = controlURL
	return nil
}

// SetTags 更新配置中的 tag，仅在节点未运行时允许；运行中改 tag 需要重新登录。
func (n *Node) SetTags(tags []string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.srv != nil && !n.System() {
		return msg.TailscaleStopFirst()
	}
	n.cfg.Tags = append([]string(nil), tags...)
	n.snap.AdvertiseTags = append([]string(nil), tags...)
	return nil
}

// SetAdvertiseRoutesConfig 更新配置中的子网路由，运行中则立即生效。
func (n *Node) SetAdvertiseRoutesConfig(ctx context.Context, routes []string) error {
	n.mu.Lock()
	old := n.cfg.AdvertiseRoutes
	n.cfg.AdvertiseRoutes = append([]string(nil), routes...)
	n.routePrefixes = parseValidPrefixes(routes)
	lc := n.lc
	n.mu.Unlock()
	if lc == nil {
		return nil
	}
	if n.System() {
		return mergeRoutes(ctx, lc, old, routes)
	}
	return applyRoutes(ctx, lc, routes)
}

// HasState 判断是否有持久化的节点状态。system 后端的状态由 tailscaled 自己保存，视为总是有。
func (n *Node) HasState() bool {
	if n.System() {
		return true
	}
	_, err := os.Stat(filepath.Join(n.cfg.StateDir, "tailscaled.state"))
	return err == nil
}

// Snapshot 返回当前状态副本。
func (n *Node) Snapshot() Snapshot {
	n.mu.Lock()
	defer n.mu.Unlock()
	s := n.snap
	s.Message, s.Problem = i18n.Say(n.problem), msg.ProblemOf(n.problem)
	s.HasState = n.HasState()
	if n.System() {
		info := n.sys
		s.System = &info
	}
	return s
}

// Running 判断节点是否处于 Running。
func (n *Node) Running() bool {
	return n.Snapshot().State == StateRunning
}

// Start 启动节点。首次入网需要 authKey；已有状态时传空即可。
//
// tags 是入网时申请的 tag（如 tag:serial-agent）。authKey 是 OAuth client secret
// （tskey-client-…）时必须给 tags，tsnet 会用它向 API 换取一次性 auth key；普通
// auth key 可不给，由 key 自带的 tag 决定。tags 为空时沿用配置里保存的 tag：
// tsnet 每次启动都用 AdvertiseTags 覆盖 prefs，不带上的话控制服务器会认为节点
// 要摘掉 tag 并要求重新认证。
//
// 节点已在运行但处于 NeedsLogin、NeedsMachineAuth 或 Error，且给了 authKey 时，
// 先停止再用 key 重新登录，保留节点身份。
func (n *Node) Start(ctx context.Context, authKey string, tags []string) error {
	if n.System() {
		return n.sysStart(ctx, authKey, tags)
	}
	return n.start(ctx, authKey, tags, false)
}

// start 启动内嵌节点。interactive 为真时没有 auth key 也启动，由 tsnet 发起浏览器登录。
func (n *Node) start(ctx context.Context, authKey string, tags []string, interactive bool) error {
	n.mu.Lock()
	if n.srv != nil {
		st := n.snap.State
		n.mu.Unlock()
		if authKey == "" || (st != StateNeedsLogin && st != StateNeedsMachineAuth && st != StateError) {
			return msg.TailscaleAlreadyRunning()
		}
		n.log.Info("the node needs a login; stopping it before logging in with the new key", "state", st)
		_ = n.Stop()
		n.mu.Lock()
	}
	if authKey == "" && !interactive && !n.HasState() {
		n.mu.Unlock()
		return msg.TailscaleKeyRequired()
	}
	if len(tags) > 0 {
		n.cfg.Tags = append([]string(nil), tags...)
		n.snap.AdvertiseTags = append([]string(nil), tags...)
	} else {
		tags = n.cfg.Tags
	}
	if strings.HasPrefix(authKey, "tskey-client-") && len(tags) == 0 {
		n.mu.Unlock()
		return msg.TailscaleTagRequired()
	}
	if strings.HasPrefix(authKey, "tskey-client-") && !strings.Contains(authKey, "?") {
		// 不加 ephemeral=false 时 OAuth 换出的 key 默认建临时节点，断线即被删除。
		authKey += "?ephemeral=false&preauthorized=true"
	}
	if err := os.MkdirAll(n.cfg.StateDir, 0o700); err != nil {
		n.mu.Unlock()
		return fmt.Errorf("create state directory: %w", err)
	}

	srv := &tsnet.Server{
		Dir:        n.cfg.StateDir,
		Hostname:   n.cfg.Hostname,
		AuthKey:    authKey,
		ControlURL: n.cfg.ControlURL,
		Port:       n.cfg.UDPPort,
		Ephemeral:  false,
		Logf:       n.tsLogf(slog.LevelDebug),
		UserLogf:   n.tsLogf(slog.LevelInfo),
	}
	if len(tags) > 0 {
		srv.AdvertiseTags = append([]string(nil), tags...)
	}
	n.srv = srv
	n.interactive = interactive
	n.setStateLocked(StateStarting, nil)
	n.mu.Unlock()
	n.emit()

	if err := srv.Start(); err != nil {
		n.failStart(srv, msg.TailscaleStartFailed().With(err))
		return err
	}
	n.enableSubnetForwarding(srv)
	lc, err := srv.LocalClient()
	if err != nil {
		n.failStart(srv, msg.TailscaleStartFailed().With(err))
		return err
	}

	wctx, cancel := context.WithCancel(context.Background())
	n.mu.Lock()
	n.lc = lc
	n.cancel = cancel
	n.mu.Unlock()

	if n.hooks.OnStarted != nil {
		n.hooks.OnStarted(n)
	}
	go n.watch(wctx, lc)
	go n.up(wctx, srv, lc)
	return nil
}

func (n *Node) failStart(srv *tsnet.Server, err error) {
	_ = srv.Close()
	n.mu.Lock()
	n.srv = nil
	n.lc = nil
	n.setStateLocked(StateError, err)
	n.mu.Unlock()
	n.emit()
	n.log.Error("node failed to start", "err", err)
}

// Stop 停止节点但保留持久化状态，下次 Start 不需要 auth key。
func (n *Node) Stop() error {
	if n.System() {
		return n.sysStop()
	}
	n.mu.Lock()
	srv := n.srv
	cancel := n.cancel
	n.srv = nil
	n.lc = nil
	n.cancel = nil
	n.interactive = false
	n.mu.Unlock()
	if srv == nil {
		return nil
	}
	if cancel != nil {
		cancel()
	}
	err := srv.Close()
	if n.hooks.OnStopped != nil {
		n.hooks.OnStopped()
	}
	n.mu.Lock()
	n.snap.AuthURL = ""
	if n.HasState() {
		n.setStateLocked(StateStopped, nil)
	} else {
		n.setStateLocked(StateNotConfigured, nil)
	}
	n.mu.Unlock()
	n.emit()
	n.log.Info("node stopped")
	return err
}

// Logout 退出登录并删除持久化状态，回到 NotConfigured。
func (n *Node) Logout(ctx context.Context) error {
	if n.System() {
		return msg.TailscaleLogoutElsewhere()
	}
	n.mu.Lock()
	lc := n.lc
	n.mu.Unlock()
	if lc != nil {
		lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		if err := lc.Logout(lctx); err != nil {
			n.log.Warn("failed to log out from the control server; resetting locally anyway", "err", err)
		}
		cancel()
	}
	_ = n.Stop()
	if err := os.RemoveAll(n.cfg.StateDir); err != nil {
		return fmt.Errorf("delete state directory: %w", err)
	}
	n.mu.Lock()
	n.setStateLocked(StateNotConfigured, nil)
	n.snap.IP, n.snap.IPv6, n.snap.DNSName, n.snap.Tailnet, n.snap.LoginName = "", "", "", "", ""
	n.snap.Tags, n.snap.KeyExpiry = nil, nil
	n.mu.Unlock()
	n.emit()
	n.log.Info("logged out and cleared node state")
	return nil
}

// Listen 在 tailnet 地址上监听。节点未启动时返回错误。
func (n *Node) Listen(network, addr string) (net.Listener, error) {
	if n.System() {
		return n.sysListen(network, addr)
	}
	n.mu.Lock()
	srv := n.srv
	n.mu.Unlock()
	if srv == nil {
		return nil, msg.TailscaleNotReady()
	}
	return srv.Listen(network, addr)
}

// ListenPacket 在这个节点的 tailnet IPv4 地址上收 UDP。节点还没有地址时返回错误。
func (n *Node) ListenPacket(port int) (net.PacketConn, error) {
	n.mu.Lock()
	srv, ip := n.srv, n.attachedIP
	if !n.attached {
		ip = ""
	}
	n.mu.Unlock()
	if n.System() {
		if ip == "" {
			return nil, msg.TailscaleNotReady()
		}
		return net.ListenPacket("udp", net.JoinHostPort(ip, strconv.Itoa(port)))
	}
	if srv == nil {
		return nil, msg.TailscaleNotReady()
	}
	v4, _ := srv.TailscaleIPs()
	if !v4.IsValid() {
		return nil, msg.TailscaleNotReady()
	}
	return srv.ListenPacket("udp", netip.AddrPortFrom(v4, uint16(port)).String())
}

// WhoIs 查询某个 tailnet 来源地址对应的用户和设备。
func (n *Node) WhoIs(ctx context.Context, remoteAddr string) (*Identity, error) {
	n.mu.Lock()
	lc := n.lc
	n.mu.Unlock()
	if lc == nil {
		return nil, msg.TailscaleNotReady()
	}
	wctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	who, err := lc.WhoIs(wctx, remoteAddr)
	if err != nil {
		return nil, err
	}
	id := &Identity{}
	if who.UserProfile != nil {
		id.LoginName = who.UserProfile.LoginName
		id.DisplayName = who.UserProfile.DisplayName
	}
	if who.Node != nil {
		id.ID = string(who.Node.StableID)
		id.Node = strings.TrimSuffix(who.Node.Name, ".")
		if who.Node.Tags != nil {
			id.Tags = append([]string(nil), who.Node.Tags...)
		}
	}
	return id, nil
}

// Peers 返回对端列表，用于诊断直连与中转。
func (n *Node) Peers(ctx context.Context) ([]Peer, error) {
	n.mu.Lock()
	lc := n.lc
	n.mu.Unlock()
	if lc == nil {
		return nil, msg.TailscaleNotReady()
	}
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := lc.Status(sctx)
	if err != nil {
		return nil, err
	}
	out := make([]Peer, 0, len(st.Peer))
	for _, p := range st.Peer {
		peer := Peer{
			Name:          strings.TrimSuffix(p.DNSName, "."),
			HostName:      p.HostName,
			OS:            p.OS,
			Online:        p.Online,
			Direct:        p.CurAddr != "",
			CurAddr:       p.CurAddr,
			Relay:         p.Relay,
			LastHandshake: p.LastHandshake,
			RxBytes:       p.RxBytes,
			TxBytes:       p.TxBytes,
		}
		for _, ip := range p.TailscaleIPs {
			if ip.Is4() {
				peer.IP = ip.String()
				break
			}
		}
		out = append(out, peer)
	}
	return out, nil
}

// ---- 内部 ----

func (n *Node) tsLogf(level slog.Level) func(string, ...any) {
	return func(format string, args ...any) {
		if !n.log.Enabled(context.Background(), level) {
			return
		}
		n.log.Log(context.Background(), level, strings.TrimSpace(fmt.Sprintf(format, args...)), "src", "tsnet")
	}
}

func (n *Node) setStateLocked(s State, problem error) {
	if n.snap.State != s {
		n.snap.Since = time.Now()
	}
	n.snap.State = s
	n.problem = problem
}

func (n *Node) emit() {
	if n.hooks.OnChange != nil {
		n.hooks.OnChange(n.Snapshot())
	}
}

// watch 订阅 IPN 总线，把后端状态映射到 Snapshot；断开后重新订阅。用于内嵌节点。
func (n *Node) watch(ctx context.Context, lc *local.Client) {
	for ctx.Err() == nil {
		if err := n.watchBus(ctx, lc); err != nil && ctx.Err() == nil {
			n.log.Debug("failed to subscribe to the IPN bus, retrying", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}

// watchOnce 订阅一次，连接断开就返回。用于 system 后端：断开通常意味着 tailscaled 重启或被卸载，
// 交给 sysLoop 重新检测。
func (n *Node) watchOnce(ctx context.Context, lc *local.Client) {
	if err := n.watchBus(ctx, lc); err != nil && ctx.Err() == nil {
		n.log.Debug("failed to subscribe to the IPN bus, retrying", "err", err)
	}
}

// watchBus 订阅 IPN 总线直到出错。订阅本身失败时返回错误，订阅后断开返回 nil。
func (n *Node) watchBus(ctx context.Context, lc *local.Client) error {
	w, err := lc.WatchIPNBus(ctx, ipn.NotifyInitialState)
	if err != nil {
		return err
	}
	defer w.Close()
	defer n.followSelf(ctx, lc)()
	for {
		nt, err := w.Next()
		if err != nil {
			return nil
		}
		if nt.ErrMessage != nil && *nt.ErrMessage != "" {
			n.mu.Lock()
			n.problem = errors.New(*nt.ErrMessage)
			n.mu.Unlock()
			n.log.Warn("the tailscale backend reported an error", "msg", *nt.ErrMessage)
			n.emit()
		}
		if nt.BrowseToURL != nil && *nt.BrowseToURL != "" {
			// 控制服务器要求交互式认证：密钥过期、被撤销、tag 变化，或用户发起了浏览器登录。
			problem := msg.TailscaleLoginAgain()
			n.mu.Lock()
			if n.System() || n.interactive {
				problem = msg.TailscaleOpenLink()
			}
			n.snap.AuthURL = *nt.BrowseToURL
			n.setStateLocked(StateNeedsLogin, problem)
			n.mu.Unlock()
			n.log.Warn("control server requires re-authentication", "authURL", *nt.BrowseToURL)
			n.emit()
			continue
		}
		if nt.State != nil {
			n.applyState(ctx, lc, *nt.State)
		}
	}
}

// selfInterval 是重读自身信息的间隔；测试时缩短。
var selfInterval = 10 * time.Second

// followSelf 定时重读自身信息。归属、tag、名称、密钥有效期在管理后台改了之后，节点的状态并不变化。
// 返回的函数停止它，并等它结束。
func (n *Node) followSelf(ctx context.Context, lc *local.Client) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(selfInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if n.recheckSelf(ctx, lc) {
				n.emit()
			}
		}
	}()
	return func() { cancel(); <-done }
}

// recheckSelf 重读一次自身信息，返回有没有变化。
func (n *Node) recheckSelf(ctx context.Context, lc *local.Client) bool {
	n.applyMu.Lock()
	defer n.applyMu.Unlock()
	if !n.Running() || !n.refreshSelf(ctx, lc) {
		return false
	}
	if n.System() {
		n.sysAttach() // 地址变了时换到新地址上监听
	}
	return true
}

func (n *Node) applyState(ctx context.Context, lc *local.Client, st ipn.State) {
	n.applyMu.Lock()
	defer n.applyMu.Unlock()
	var s State
	var problem error
	switch st {
	case ipn.Running:
		s = StateRunning
	case ipn.NeedsLogin:
		s = StateNeedsLogin
		problem = msg.TailscaleKeyInvalid()
		if n.System() {
			problem = msg.TailscaleNeedsLogin()
		}
	case ipn.NeedsMachineAuth:
		s = StateNeedsMachineAuth
		problem = msg.TailscaleApproveInAdmin()
	case ipn.Stopped:
		s = StateStopped
	case ipn.InUseOtherUser:
		s = StateError
		problem = msg.TailscaleOtherUser()
	default:
		s = StateStarting
	}

	n.mu.Lock()
	prev := n.snap.State
	// Starting 期间后端会短暂经过 NeedsLogin，auth key 正常时很快离开。
	// 只在真正停留时才切换状态，避免界面闪烁：这里延迟判断交给 up() 的超时。
	// system 后端没有 up() 的超时兜底，后端说需要登录就是真的需要。
	if s == StateNeedsLogin && prev == StateStarting && n.problem == nil && !n.System() {
		n.mu.Unlock()
		return
	}
	if s == StateNeedsLogin && n.snap.AuthURL != "" {
		// 已经由 BrowseToURL 设置了更准确的提示，保留
		n.mu.Unlock()
		return
	}
	if s == StateRunning {
		n.snap.AuthURL = ""
		n.interactive = false
	}
	n.setStateLocked(s, problem)
	n.mu.Unlock()

	if s == StateRunning {
		n.refreshSelf(ctx, lc)
		if routes := n.Config().AdvertiseRoutes; len(routes) > 0 {
			var err error
			if n.System() {
				err = mergeRoutes(ctx, lc, nil, routes)
			} else {
				err = applyRoutes(ctx, lc, routes)
			}
			if err != nil {
				n.log.Warn("failed to advertise subnet routes", "err", err)
			}
		}
	}
	if n.System() {
		if s == StateRunning {
			n.sysAttach()
		} else {
			n.sysDetach()
		}
	}
	if prev != s {
		n.log.Info("node state changed", "from", prev, "to", s)
	}
	n.emit()
}

// up 调用 tsnet.Up 等待上线，用于把后端错误和超时翻译成界面提示。
func (n *Node) up(ctx context.Context, srv *tsnet.Server, lc *local.Client) {
	timeout := 90 * time.Second
	n.mu.Lock()
	if n.interactive {
		timeout = 15 * time.Minute // 等用户打开链接或扫码
	}
	n.mu.Unlock()
	uctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_, err := srv.Up(uctx)
	if err == nil || ctx.Err() != nil {
		return
	}
	n.mu.Lock()
	if n.snap.State == StateRunning {
		n.mu.Unlock()
		return
	}
	problem := err
	if errors.Is(err, context.DeadlineExceeded) {
		switch n.snap.State {
		case StateNeedsMachineAuth:
			problem = msg.TailscaleApproveInAdmin()
		default:
			problem = msg.TailscaleTimeout()
			if n.interactive {
				problem = msg.TailscaleLinkExpired()
			}
			n.snap.State = StateNeedsLogin
		}
	}
	n.problem = problem
	n.mu.Unlock()
	n.log.Warn("node did not finish coming online", "err", err)
	n.emit()

	// 再查一次后端真实状态，避免错过通知。
	if st, err := lc.StatusWithoutPeers(context.Background()); err == nil && st.BackendState == ipn.Running.String() {
		n.applyState(ctx, lc, ipn.Running)
	}
}

// refreshSelf 从后端读取自身信息，返回有没有变化。
func (n *Node) refreshSelf(ctx context.Context, lc *local.Client) bool {
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := lc.StatusWithoutPeers(sctx)
	if err != nil {
		if ctx.Err() == nil {
			n.log.Warn("failed to read node status", "err", err)
		}
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if ctx.Err() != nil { // 已停止或退出登录，不能再写回旧的信息
		return false
	}
	old := n.snap
	n.snap.IP, n.snap.IPv6 = "", ""
	for _, ip := range st.TailscaleIPs {
		if ip.Is4() && n.snap.IP == "" {
			n.snap.IP = ip.String()
		} else if ip.Is6() && n.snap.IPv6 == "" {
			n.snap.IPv6 = ip.String()
		}
	}
	if st.Self != nil {
		if n.System() {
			n.snap.Hostname = st.Self.HostName
		}
		n.snap.DNSName = strings.TrimSuffix(st.Self.DNSName, ".")
		n.snap.KeyExpiry = st.Self.KeyExpiry
		n.snap.HomeRelay = st.Self.Relay
		n.snap.Tags = nil
		if st.Self.Tags != nil {
			n.snap.Tags = st.Self.Tags.AsSlice()
		}
		// 带 tag 的节点归属于"tagged-devices"伪用户，其 LoginName 就是节点名，没有意义，留空。
		n.snap.LoginName = ""
		if up, ok := st.User[st.Self.UserID]; ok && len(n.snap.Tags) == 0 {
			n.snap.LoginName = up.LoginName
		}
	}
	if st.CurrentTailnet != nil {
		n.snap.Tailnet = st.CurrentTailnet.Name
	}
	return !reflect.DeepEqual(old, n.snap)
}

func applyRoutes(ctx context.Context, lc *local.Client, routes []string) error {
	prefixes := make([]netip.Prefix, 0, len(routes))
	for _, r := range routes {
		p, err := netip.ParsePrefix(strings.TrimSpace(r))
		if err != nil {
			return msg.TailscaleBadRoute(r)
		}
		prefixes = append(prefixes, p.Masked())
	}
	ectx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := lc.EditPrefs(ectx, &ipn.MaskedPrefs{
		Prefs:              ipn.Prefs{AdvertiseRoutes: prefixes},
		AdvertiseRoutesSet: true,
	})
	return err
}

// RouteStatus 返回已宣告与已批准的子网路由。
type RouteStatus struct {
	Advertised []string `json:"advertised"`
	Approved   []string `json:"approved"`
}

// Routes 查询子网路由的宣告与批准情况。
func (n *Node) Routes(ctx context.Context) (RouteStatus, error) {
	n.mu.Lock()
	lc := n.lc
	cfgRoutes := append([]string{}, n.cfg.AdvertiseRoutes...)
	n.mu.Unlock()
	rs := RouteStatus{Advertised: cfgRoutes, Approved: []string{}}
	if lc == nil {
		return rs, nil
	}
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := lc.StatusWithoutPeers(sctx)
	if err != nil {
		return rs, err
	}
	rs.Approved = approvedRoutes(st)
	return rs, nil
}

func approvedRoutes(st *ipnstate.Status) []string {
	out := []string{}
	if st == nil || st.Self == nil || st.Self.PrimaryRoutes == nil {
		return out
	}
	for _, p := range st.Self.PrimaryRoutes.AsSlice() {
		out = append(out, p.String())
	}
	return out
}
