package remote

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"rsagent/internal/link"
	"rsagent/internal/msg"
)

// 测试时缩短。
var (
	retryMin     = time.Second
	retryMax     = time.Minute
	pairingRetry = 5 * time.Second // 等待批准时的间隔；被控端两分钟没见到就会从列表移除
)

const dialTimeout = 30 * time.Second

// peerLink 是一台启用的远端。
type peerLink struct {
	m      *Manager
	saved  Remote // 启动时的地址与令牌
	dialer dialer
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	retry  chan struct{}
	web    *http.Transport // 供 Proxy 使用，连接在请求之间保留

	mu       sync.Mutex
	state    string
	problem  *msg.Payload
	since    time.Time
	info     *link.Info
	rtt      time.Duration
	path     Path
	conns    map[*conn]struct{}
	forwards map[string]*forwarder
	virtuals map[string]*virtual
}

func (m *Manager) startLink(r Remote) *peerLink {
	l := &peerLink{
		m: m, saved: r, dialer: m.newDialer(r.Address),
		done: make(chan struct{}), retry: make(chan struct{}, 1),
		state: StateConnecting, since: time.Now(),
		conns: map[*conn]struct{}{}, forwards: map[string]*forwarder{}, virtuals: map[string]*virtual{},
	}
	l.ctx, l.cancel = context.WithCancel(m.ctx)
	l.web = l.transport()
	l.web.IdleConnTimeout = 30 * time.Second
	go func() {
		defer close(l.done)
		l.run()
	}()
	return l
}

// stop 断开连接，关闭本机端口与虚拟串口，返回时都已结束。
func (l *peerLink) stop() {
	l.cancel()
	l.setForwards(nil)
	l.setVirtuals(nil)
	<-l.done
}

// run 保持 watch 连接直到停止。
func (l *peerLink) run() {
	defer l.dialer.close()
	defer context.AfterFunc(l.ctx, l.dropConns)() // 停止时让 watch 立即返回
	log := l.m.o.Log.With("remote", l.saved.ID)
	wait := retryMin
	for l.ctx.Err() == nil {
		online, err := l.watch()
		if l.ctx.Err() != nil {
			return
		}
		l.dropConns()
		if online {
			wait = retryMin
		}
		state, pause := StateOffline, wait
		if e, ok := refusal(err); ok && e.Code == link.CodePairingRequired {
			state, pause = StatePairing, pairingRetry
		} else if final(err) {
			state, pause = StateRefused, 0
		} else {
			wait = min(2*wait, retryMax)
			if !ok {
				l.dialer.reset() // 隧道可能已经失效，重新建立
			}
		}
		log.Debug("remote disconnected", "state", state, "retry", pause, "err", err)
		if l.setState(state, problemOf(err)) {
			log.Info("remote state changed", "state", state, "err", err)
		}
		if !l.pause(pause) {
			return
		}
	}
}

// watch 连上远端并保持到断开；online 表示曾经连上。
func (l *peerLink) watch() (online bool, err error) {
	c, err := l.open(l.ctx, link.Hello{Target: link.TargetWatch})
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithCancel(l.ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	err = link.Watch(c, func(i link.Info) {
		l.mu.Lock()
		l.info = &i
		l.mu.Unlock()
		if !online {
			online = true
			l.m.o.Log.Info("remote online", "remote", l.saved.ID, "name", i.Name, "version", i.Version)
			l.setState(StateOnline, nil)
			wg.Go(func() { l.dialer.trackPath(ctx, c.Conn, l.setPath) })
		}
		l.m.o.OnChange()
	}, func(d time.Duration) {
		l.mu.Lock()
		l.rtt = d
		l.mu.Unlock()
		l.m.o.OnChange()
	})
	return online, msg.RemoteUnreachable().With(err)
}

// pause 等待 d，0 表示一直等到 Retry；返回 false 表示应当停止。
func (l *peerLink) pause(d time.Duration) bool {
	var after <-chan time.Time
	if d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		after = t.C
	}
	select {
	case <-l.ctx.Done():
		return false
	case <-l.retry:
		l.setState(StateConnecting, nil)
	case <-after:
	}
	return true
}

// setState 返回状态是否变了。
func (l *peerLink) setState(state string, problem *msg.Payload) bool {
	l.mu.Lock()
	changed := l.state != state
	if changed {
		l.state, l.since = state, time.Now()
	}
	l.problem = problem
	if state != StateOnline {
		l.rtt, l.path = 0, Path{}
	}
	l.mu.Unlock()
	l.m.o.OnChange()
	return changed
}

func (l *peerLink) setPath(p Path) {
	l.mu.Lock()
	changed := l.path != p
	l.path = p
	l.mu.Unlock()
	if changed {
		l.m.o.OnChange()
	}
}

func (l *peerLink) fill(s *Status) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s.State, s.Problem, s.Since, s.Info, s.Path = l.state, l.problem, l.since, l.info, l.path
	s.RTTMs = float64(l.rtt.Microseconds()) / 1000
}

// refusal 取出被控端的明确拒绝。
func refusal(err error) (*link.Error, bool) {
	var e *link.Error
	ok := errors.As(err, &e)
	return e, ok
}

// final 表示重试没有意义，要由使用者处理。
func final(err error) bool {
	if e, ok := refusal(err); ok {
		return e.Final()
	}
	return errors.Is(err, msg.RemoteFingerprintMismatch()) || errors.Is(err, msg.RemoteTailnetDenied())
}

// openTarget 供本机端口使用；不在线时立即返回，不让串口软件干等。
func (l *peerLink) openTarget(ctx context.Context, h link.Hello) (net.Conn, error) {
	l.mu.Lock()
	online := l.state == StateOnline
	l.mu.Unlock()
	if !online {
		return nil, msg.RemoteNotOnline()
	}
	c, err := l.open(ctx, h)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// open 建立一条已通过握手的连接。远端拒绝时返回 *link.Error，其余失败返回 msg 的消息。
func (l *peerLink) open(ctx context.Context, h link.Hello) (*conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	defer context.AfterFunc(l.ctx, cancel)()
	raw, err := l.dialer.dial(ctx)
	if err != nil {
		if _, ok := errors.AsType[msg.Msg](err); ok {
			return nil, err
		}
		return nil, msg.RemoteUnreachable().With(err)
	}
	h.Name, h.Token = l.m.o.Name, l.saved.Token
	abort := context.AfterFunc(ctx, func() { _ = raw.Close() })
	err = link.Open(raw, h)
	if !abort() && err == nil {
		err = context.Cause(ctx)
	}
	if err != nil {
		_ = raw.Close()
		if _, ok := refusal(err); ok {
			return nil, err
		}
		return nil, msg.RemoteUnreachable().With(err)
	}
	link.SetKeepAlive(raw)
	c := &conn{Conn: raw, l: l}
	l.mu.Lock()
	l.conns[c] = struct{}{}
	l.mu.Unlock()
	if l.ctx.Err() != nil {
		_ = c.Close()
		return nil, msg.RemoteNotOnline()
	}
	return c, nil
}

func (l *peerLink) dropConns() {
	l.mu.Lock()
	var all []*conn
	for c := range l.conns {
		all = append(all, c)
	}
	l.mu.Unlock()
	for _, c := range all {
		_ = c.Close()
	}
}

// conn 是登记在 peerLink 中的一条连接，关闭时自动注销。
type conn struct {
	net.Conn
	l    *peerLink
	once sync.Once
}

func (c *conn) Close() error {
	c.once.Do(func() {
		c.l.mu.Lock()
		delete(c.l.conns, c)
		c.l.mu.Unlock()
	})
	return c.Conn.Close()
}

// CloseWrite 让转发时能只结束一个方向。
func (c *conn) CloseWrite() error { return link.CloseWrite(c.Conn) }
