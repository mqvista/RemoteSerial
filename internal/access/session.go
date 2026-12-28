package access

import (
	"context"
	"maps"
	"net"
	"slices"
	"sync"
	"time"

	"rsagent/internal/link"
)

// session 是登记在 Host 中的一条连接，关闭时自动注销。
type session struct {
	net.Conn
	h      *Host
	peer   Peer
	target string
	device string
	since  time.Time
	once   sync.Once
}

// PeerOf 返回经通道而来的连接对面是谁。交给管理界面的连接都由此认出对方。
func PeerOf(c net.Conn) (Peer, bool) {
	s, ok := c.(*session)
	if !ok {
		return Peer{}, false
	}
	return s.peer, true
}

func (s *session) Close() error {
	err := s.Conn.Close()
	s.forget()
	return err
}

func (s *session) forget() {
	s.once.Do(func() {
		s.h.mu.Lock()
		delete(s.h.sessions, s)
		last := !slices.ContainsFunc(slices.Collect(maps.Keys(s.h.sessions)), func(o *session) bool { return o.peer.ID == s.peer.ID })
		if last && s.h.store.idle(s.peer.ID) {
			time.AfterFunc(onceGrace+time.Second, s.h.o.OnChange) // 单次授权到期后从名单中消失
		}
		s.h.mu.Unlock()
		s.h.o.OnChange()
	})
}

// NetConn 与 CloseWrite 让保活与半关闭到得了里面的连接。
func (s *session) NetConn() net.Conn { return s.Conn }
func (s *session) CloseWrite() error { return link.CloseWrite(s.Conn) }

// 串口桥接要按需设置这几项，不能被外层挡住。

func (s *session) SetNoDelay(on bool) error {
	if c, ok := s.Conn.(interface{ SetNoDelay(bool) error }); ok {
		return c.SetNoDelay(on)
	}
	return nil
}

func (s *session) SetKeepAlive(on bool) error {
	if c, ok := s.Conn.(interface{ SetKeepAlive(bool) error }); ok {
		return c.SetKeepAlive(on)
	}
	return nil
}

func (s *session) SetKeepAlivePeriod(d time.Duration) error {
	if c, ok := s.Conn.(interface{ SetKeepAlivePeriod(time.Duration) error }); ok {
		return c.SetKeepAlivePeriod(d)
	}
	return nil
}

// closeSessions 断开符合条件的连接，返回条数。
func (h *Host) closeSessions(match func(*session) bool) int {
	h.mu.Lock()
	var hit []*session
	for s := range h.sessions {
		if match(s) {
			hit = append(hit, s)
		}
	}
	h.mu.Unlock()
	for _, s := range hit {
		_ = s.Close()
	}
	return len(hit)
}

// enter 为一次握手占一个名额，防止不认证的连接耗尽资源。
func (h *Host) enter(source string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.inProgress >= maxHandshakes || h.handshakes[source] >= maxHandshakesPerHost {
		return false
	}
	h.inProgress++
	h.handshakes[source]++
	return true
}

func (h *Host) leave(source string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.inProgress--
	if h.handshakes[source]--; h.handshakes[source] <= 0 {
		delete(h.handshakes, source)
	}
}

// handle 认证一条连接并交给目标。source 用于限制同一来源的握手数；secure 完成通道自身的握手
// （直连为 TLS）并返回对方的身份，为 nil 时用 peerKey。ctx 取消时中止。返回时连接已关闭或已由目标接管。
func (h *Host) handle(ctx context.Context, c net.Conn, channel, peerKey, source string, secure func(context.Context) (string, error)) {
	if !h.enter(source) {
		_ = c.Close()
		return
	}
	leave := sync.OnceFunc(func() { h.leave(source) })
	defer leave()
	defer context.AfterFunc(ctx, func() { _ = c.Close() })()
	_ = c.SetDeadline(time.Now().Add(link.HandshakeTimeout))
	if secure != nil {
		var err error
		if peerKey, err = secure(ctx); err != nil {
			h.o.Log.Debug("channel handshake failed", "channel", channel, "remote", source, "err", err)
			_ = c.Close()
			return
		}
	}
	var hello link.Hello
	if err := link.ReadFrame(c, &hello); err != nil {
		h.o.Log.Debug("not a valid hello", "channel", channel, "remote", source, "err", err)
		_ = c.Close()
		return
	}
	peer, code := h.store.authorize(request{
		channel: channel, peerKey: peerKey, token: hello.Token, name: hello.Name, source: source,
		open: h.channels.Load().Open,
	})
	if code != "" {
		if code != link.CodePairingRequired && code != link.CodeRejected {
			h.o.Log.Warn("connection refused", "channel", channel, "remote", source, "code", code)
		}
		refuse(c, code)
		h.o.OnChange()
		return
	}
	leave() // 已通过认证。连接转发的目标可能要几秒，不能让它占满同一台设备的名额
	h.admit(c, peer, hello)
}

// add 登记一条已通过认证的连接。
func (h *Host) add(c net.Conn, peer Peer, target, device string) *session {
	link.SetKeepAlive(c)
	s := &session{Conn: c, h: h, peer: peer, target: target, device: device, since: time.Now()}
	h.mu.Lock()
	h.sessions[s] = struct{}{}
	h.store.busy(peer.ID)
	h.mu.Unlock()
	return s
}

// register 登记后复查信任；已不被信任时关闭连接，返回 nil。
func (h *Host) register(c net.Conn, peer Peer, target, device string) *session {
	s := h.add(c, peer, target, device)
	if h.ctx.Err() != nil || !h.trusted(peer) {
		_ = s.Close()
		return nil
	}
	h.o.OnChange()
	return s
}

// admit 登记一条已通过认证的连接，复查信任后交给目标。
func (h *Host) admit(c net.Conn, peer Peer, hello link.Hello) {
	s := h.add(c, peer, hello.Target, hello.ID)
	if h.ctx.Err() != nil || !h.trusted(peer) {
		refuse(s, link.CodeRejected)
		return
	}
	if code := h.deliver(s, hello); code != "" {
		refuse(s, code)
		return
	}
	h.o.OnChange()
}

func refuse(c net.Conn, code link.Code) {
	_ = link.WriteFrame(c, link.Reply{Code: code})
	_ = c.Close()
}

// accept 告诉对方已通过，此后连接上只有目标的数据。
func accept(c net.Conn) bool {
	if link.WriteFrame(c, link.Reply{}) != nil || c.SetDeadline(time.Time{}) != nil {
		_ = c.Close()
		return false
	}
	return true
}

// deliver 把连接交给目标；返回非空表示不能交付，连接仍由调用方处理。
func (h *Host) deliver(s *session, hello link.Hello) link.Code {
	switch hello.Target {
	case link.TargetWeb:
		if h.o.Web == nil {
			return link.CodeUnsupported
		}
		if accept(s) && !h.web.push(s) {
			_ = s.Close()
		}
		return ""
	case link.TargetWatch:
		if h.o.Info == nil {
			return link.CodeUnsupported
		}
		if accept(s) {
			go link.ServeWatch(s, h.o.Info)
		}
		return ""
	case link.TargetForward:
		return h.deliverForward(s, hello, h.o.Forward)
	case link.TargetUSB:
		return h.deliverForward(s, hello, h.o.USB)
	case link.TargetSerial:
		if hello.Form != link.FormControl && hello.Form != link.FormRaw {
			return link.CodeUnsupported
		}
		if h.o.Serial == nil {
			return link.CodeDeviceNotFound
		}
		dev, ok := h.o.Serial(hello.ID)
		if !ok {
			return link.CodeDeviceNotFound
		}
		if code := dev.Check(); code != "" {
			return code
		}
		if accept(s) {
			h.o.Log.Info("remote client connected", "channel", s.peer.Channel, "peer", s.peer.Name, "serial", hello.ID)
			dev.Serve(s, s.peer.Name, hello.Form == link.FormControl)
		}
		return ""
	}
	return link.CodeUnsupported
}

func (h *Host) deliverForward(s *session, hello link.Hello, get func(string) (Forward, bool)) link.Code {
	if get == nil {
		return link.CodeDeviceNotFound
	}
	f, ok := get(hello.ID)
	if !ok {
		return link.CodeDeviceNotFound
	}
	target, code := f.Open(h.ctx, hello.Form)
	if code != "" {
		return code
	}
	if !accept(s) {
		_ = target.Close()
		return ""
	}
	h.o.Log.Info("remote client connected", "channel", s.peer.Channel, "peer", s.peer.Name, hello.Target, hello.ID)
	var c net.Conn = s
	if hello.Form == link.FormUDP {
		c = link.Packets(s)
	}
	f.Serve(c, target)
	return ""
}

// connListener 把已通过认证的连接当作监听器交给 HTTP 服务。
type connListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func newConnListener() *connListener {
	return &connListener{conns: make(chan net.Conn), done: make(chan struct{})}
}

func (l *connListener) push(c net.Conn) bool {
	select {
	case l.conns <- c:
		return true
	case <-l.done:
		return false
	}
}

func (l *connListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *connListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *connListener) Addr() net.Addr { return remoteAddr{} }

type remoteAddr struct{}

func (remoteAddr) Network() string { return "rsagent" }
func (remoteAddr) String() string  { return "remote" }
