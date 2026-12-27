// Package forward 是端口转发（R-014）：把 tailnet 侧的一个端口，或其他通道交来的连接，转到这台电脑能访问的地址。
//
// 每来一条连接就向目标开一条，两条同生共死。目标这一侧的连接（targetConn）代表一次使用：占一个名额，停用、
// 删除或改动这条转发时由它关闭，另一侧随之结束。UDP 按来源地址算连接，见 link.ServePackets。
package forward

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"syscall"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/msg"
)

const (
	maxConns     = 128             // 一条转发同时的连接数
	dialTimeout  = 5 * time.Second // 比握手的时限短，控制端才等得到原因
	listenRetry  = 5 * time.Second
	refusedPause = 2 * time.Second // UDP 来源被拒绝后，这段时间内不再为它重新认证
)

// 状态。
const (
	StateOff       = "off"       // 停用
	StateNoChannel = "noChannel" // 没有通道可以连入
	StateReady     = "ready"
	StateError     = "error" // 不能监听网络端口，会自动重试
)

// Status 是一条转发的状态。
type Status struct {
	config.Forward
	State   string       `json:"state"`
	Clients int          `json:"clients"`
	Problem *msg.Payload `json:"problem,omitempty"` // 不能监听，或最近一次连不上目标
}

// Network 是 tailnet 侧的监听，由节点提供。
type Network interface {
	Listen(network, addr string) (net.Listener, error)
	ListenPacket(port int) (net.PacketConn, error)
}

// AdmitFunc 认证一条直接连到 tailnet 侧端口的连接，返回此后要用的连接。ok 为假时连接已关闭。
type AdmitFunc func(ctx context.Context, c net.Conn, id string) (conn net.Conn, label string, ok bool)

// Options 是 Manager 的参数。
type Options struct {
	Log      *slog.Logger
	Admit    AdmitFunc
	Own      func(netip.AddrPort) bool // 是不是本程序的管理端口，这里不能转发过去
	OnChange func()
}

// Forward 是一条转发。
type Forward struct {
	o   *Options
	log *slog.Logger

	mu        sync.Mutex
	cfg       config.Forward
	ctx       context.Context // 启用时有效，停用后为 nil
	cancel    context.CancelFunc
	tnCancel  context.CancelFunc // 停止 tailnet 侧的监听
	wg        sync.WaitGroup
	clients   int
	listenErr error
	targetErr error
}

func (f *Forward) config() config.Forward {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

func (f *Forward) start() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ctx == nil {
		f.ctx, f.cancel = context.WithCancel(context.Background())
	}
}

// stop 断开全部连接，返回时都已结束。
func (f *Forward) stop() {
	f.mu.Lock()
	cancel := f.cancel
	f.ctx, f.cancel, f.tnCancel = nil, nil, nil
	f.mu.Unlock()
	if cancel != nil {
		cancel()
		f.wg.Wait()
	}
}

// setNetwork 让 tailnet 侧的监听与节点状态一致。n 为 nil 时停止监听并断开经它来的连接，其他通道的不受影响。
func (f *Forward) setNetwork(n Network) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case f.ctx == nil:
	case n == nil && f.tnCancel != nil:
		f.tnCancel()
		f.tnCancel, f.listenErr = nil, nil
	case n != nil && f.tnCancel == nil:
		ctx, cancel := context.WithCancel(f.ctx)
		f.tnCancel = cancel
		protocol, port := f.cfg.Protocol, f.cfg.Port
		f.wg.Go(func() { f.listen(ctx, n, protocol, port) })
	}
}

// listen 监听到 ctx 取消，失败后定时重试。
func (f *Forward) listen(ctx context.Context, n Network, protocol string, port int) {
	serve := f.serveTCP
	if protocol == link.FormUDP {
		serve = f.serveUDP
	}
	for ctx.Err() == nil {
		wait := listenRetry
		if err := serve(ctx, n, port); errors.Is(err, msg.TailscaleNotReady()) {
			wait = time.Second // 节点刚启动，还没有得到地址
		} else if err != nil && ctx.Err() == nil {
			f.log.Warn("cannot listen", "protocol", protocol, "port", port, "err", err)
			f.setListenErr(ctx, msg.ConfigListenFailed(port).With(err))
		}
		pause(ctx, wait)
	}
}

func (f *Forward) setListenErr(ctx context.Context, err error) {
	f.mu.Lock()
	if ctx.Err() == nil {
		f.listenErr = err
	}
	f.mu.Unlock()
	f.o.OnChange()
}

func (f *Forward) serveTCP(ctx context.Context, n Network, port int) error {
	ln, err := n.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return err
	}
	defer ln.Close()
	defer context.AfterFunc(ctx, func() { _ = ln.Close() })()
	f.setListenErr(ctx, nil)
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		f.wg.Go(func() { f.serveTailnet(ctx, c) })
	}
}

func (f *Forward) serveUDP(ctx context.Context, n Network, port int) error {
	pc, err := n.ListenPacket(port)
	if err != nil {
		return err
	}
	defer pc.Close()
	defer context.AfterFunc(ctx, func() { _ = pc.Close() })()
	f.setListenErr(ctx, nil)
	return link.ServePackets(pc, func(c net.Conn) {
		if !f.serveTailnet(ctx, c) {
			pause(ctx, refusedPause)
		}
	})
}

// serveTailnet 认证并转发一条直接连来的连接，阻塞到它结束；没有接通时返回假。
func (f *Forward) serveTailnet(ctx context.Context, c net.Conn) bool {
	defer context.AfterFunc(ctx, func() { _ = c.Close() })()
	label := c.RemoteAddr().String()
	if f.o.Admit != nil {
		var ok bool
		if c, label, ok = f.o.Admit(ctx, c, f.config().ID); !ok {
			return false
		}
	}
	defer c.Close()
	target, code := f.Open(ctx, f.config().Protocol)
	if code != "" {
		f.log.Warn("connection refused", "peer", label, "code", code)
		return false
	}
	f.log.Info("client connected", "peer", label)
	f.relay(c, target)
	return true
}

// Open 连上目标。返回的连接交给 Serve，或由调用方关闭；不能使用时返回原因。
func (f *Forward) Open(ctx context.Context, protocol string) (net.Conn, link.Code) {
	f.mu.Lock()
	var code link.Code
	switch {
	case protocol != f.cfg.Protocol:
		code = link.CodeUnsupported
	case f.ctx == nil:
		code = link.CodeDeviceStopped
	case f.clients >= maxConns:
		code = link.CodeBusy
	}
	if code != "" {
		f.mu.Unlock()
		return nil, code
	}
	f.clients++
	f.wg.Add(1)
	run, addr := f.ctx, f.cfg.Target
	f.mu.Unlock()

	t := &targetConn{f: f}
	dctx, cancel := context.WithTimeout(run, dialTimeout)
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	c, err := (&net.Dialer{KeepAliveConfig: link.KeepAlive, Control: f.check}).DialContext(dctx, protocol, addr)
	if err != nil {
		f.log.Warn("cannot reach the target", "target", addr, "err", err)
		f.setTargetErr(run, unreachable(addr, err))
		_ = t.Close()
		return nil, link.CodeUnreachable
	}
	if protocol == link.FormUDP {
		c = link.Datagrams(c)
	}
	t.Conn = c
	f.setTargetErr(run, nil)
	t.mu.Lock()
	t.unhook = context.AfterFunc(run, func() { _ = t.Close() })
	t.mu.Unlock()
	return t, ""
}

func (f *Forward) setTargetErr(run context.Context, err error) {
	f.mu.Lock()
	if run.Err() == nil {
		f.targetErr = err
	}
	f.mu.Unlock()
	f.o.OnChange()
}

func unreachable(target string, err error) error {
	if own := msg.ForwardOwnPort(); msg.PayloadOf(err).Code == own.Code {
		return own
	}
	return msg.ForwardUnreachable(target).With(err)
}

// check 在解析出地址之后、连接之前拦下通往本程序管理端口的：那里把从本机来的请求都当作本机使用者。
func (f *Forward) check(network, address string, _ syscall.RawConn) error {
	if a, err := netip.ParseAddrPort(address); err == nil && network[:3] == "tcp" && f.o.Own != nil && f.o.Own(a) {
		return msg.ForwardOwnPort()
	}
	return nil
}

// Serve 在 c 与 Open 得到的 target 之间转发，立即返回；用完时关闭两者。
func (f *Forward) Serve(c, target net.Conn) { go f.relay(c, target) }

func (f *Forward) relay(c, target net.Conn) {
	if f.config().Protocol == link.FormUDP {
		link.RelayPackets(c, target)
	} else {
		link.Splice(c, target)
	}
}

// targetConn 是连到目标的一条连接，占一个名额，关闭时归还。
type targetConn struct {
	net.Conn // 没有连上时为 nil
	f        *Forward
	once     sync.Once
	mu       sync.Mutex
	unhook   func() bool
}

func (t *targetConn) CloseWrite() error { return link.CloseWrite(t.Conn) }

func (t *targetConn) Close() error {
	t.once.Do(func() {
		if t.Conn != nil {
			_ = t.Conn.Close()
		}
		t.mu.Lock()
		if t.unhook != nil {
			t.unhook()
		}
		t.mu.Unlock()
		t.f.mu.Lock()
		t.f.clients--
		t.f.mu.Unlock()
		t.f.wg.Done()
		t.f.o.OnChange()
	})
	return nil
}

func pause(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
