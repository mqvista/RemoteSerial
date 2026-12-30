package bridge

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/msg"
	"rsagent/internal/rfc2217"
)

// netServer 模拟一台网络串口服务器，把收到的数据原样送回。
type netServer struct {
	addr string
	raw  bool

	mu       sync.Mutex
	mode     rfc2217.Mode
	dtr, rts bool
	conns    []net.Conn
}

func newNetServer(t *testing.T, raw bool) *netServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &netServer{addr: ln.Addr().String(), raw: raw, mode: rfc2217.Mode{Baud: 1200, DataBits: 7, Parity: 'E', StopBits: 2}}
	t.Cleanup(func() { _ = ln.Close(); s.drop() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, c)
			s.mu.Unlock()
			go func() {
				var rw io.ReadWriter = c
				if !raw {
					srv := rfc2217.NewServer(c, s, slog.New(slog.DiscardHandler))
					_ = srv.Start()
					rw = srv
				}
				_, _ = io.Copy(struct{ io.Writer }{rw}, struct{ io.Reader }{rw})
				_ = c.Close()
			}()
		}
	}()
	return s
}

func (s *netServer) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_ = c.Close()
	}
}

func (s *netServer) count() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.conns) }

func (s *netServer) GetMode() rfc2217.Mode { s.mu.Lock(); defer s.mu.Unlock(); return s.mode }
func (s *netServer) SetMode(m rfc2217.Mode) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mode = m
	return nil
}
func (s *netServer) SetDTR(v bool) error       { s.mu.Lock(); defer s.mu.Unlock(); s.dtr = v; return nil }
func (s *netServer) SetRTS(v bool) error       { s.mu.Lock(); defer s.mu.Unlock(); s.rts = v; return nil }
func (s *netServer) DTR() bool                 { s.mu.Lock(); defer s.mu.Unlock(); return s.dtr }
func (s *netServer) RTS() bool                 { s.mu.Lock(); defer s.mu.Unlock(); return s.rts }
func (s *netServer) Break(time.Duration) error { return nil }
func (s *netServer) Purge(bool, bool) error    { return nil }
func (s *netServer) ModemStatus() (rfc2217.ModemStatus, error) {
	return rfc2217.ModemStatus{DSR: true}, nil
}

func netManager(t *testing.T, port string, edit func(*config.Bridge)) (*Manager, *Bridge) {
	t.Helper()
	m := NewManager(slog.New(slog.DiscardHandler), nil, nil)
	c := config.Bridge{ID: "n1", Port: port, Mode: "raw", Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1, ClientPolicy: "replace", TCPPort: 1, Enabled: true}
	if edit != nil {
		edit(&c)
	}
	m.Apply([]config.Bridge{c})
	t.Cleanup(m.StopAll)
	b, _ := m.Get("n1")
	return m, b
}

func echo(t *testing.T, w io.Writer, r io.Reader, data string) {
	t.Helper()
	if _, err := io.WriteString(w, data); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(data))
	if _, err := io.ReadFull(r, got); err != nil || string(got) != data {
		t.Fatalf("got %q, %v; want %q", got, err, data)
	}
}

// 没有任何通道时也运行；配置的参数送到对方，使用者改的跟着变，离开后恢复；断线后自动重连。
func TestNetworkSerial(t *testing.T) {
	s := newNetServer(t, false)
	m, b := netManager(t, config.NetScheme+s.addr, nil)
	waitFor(t, "the connection", func() bool { return b.Status().DeviceOpen })
	home := rfc2217.Mode{Baud: 9600, DataBits: 8, Parity: 'N', StopBits: 1}
	waitFor(t, "the configured parameters", func() bool { return s.GetMode() == home && s.DTR() && s.RTS() })
	waitFor(t, "the input lines", func() bool { ms, err := b.ModemStatus(); return err == nil && ms.DSR })

	near, far := net.Pipe()
	_ = far.SetDeadline(time.Now().Add(10 * time.Second))
	if err := b.ServeConn(near, "peer", false); err != nil {
		t.Fatal(err)
	}
	echo(t, far, far, "a\xff\xffb\x11\x13")
	want := rfc2217.Mode{Baud: 1500000, DataBits: 7, Parity: 'O', StopBits: 2}
	if err := b.SetMode(want); err != nil {
		t.Fatal(err)
	}
	_ = b.SetDTR(false)
	waitFor(t, "the changed parameters", func() bool { return s.GetMode() == want && !s.DTR() })

	// 使用者保持连接，恢复后接着用，参数也是它改过的
	s.drop()
	waitFor(t, "the lost connection", func() bool { return errors.Is(b.Unavailable(), ErrUnplugged) })
	s.mu.Lock()
	s.mode, s.dtr = rfc2217.Mode{Baud: 1200}, true
	s.mu.Unlock()
	waitFor(t, "the new connection", func() bool { return b.Status().DeviceOpen && s.GetMode() == want && !s.DTR() })
	echo(t, far, far, "again")
	_ = far.Close()
	waitFor(t, "the configured parameters again", func() bool { return s.GetMode() == home && s.DTR() })

	if err := m.SetEnabled("n1", false); err != nil || b.Status().DeviceOpen {
		t.Errorf("still connected after disabling: %v", err)
	}
}

// 原始 TCP：数据原样传送，不混入 telnet 命令；参数不知道，不显示。
func TestRawNetworkSerial(t *testing.T) {
	s := newNetServer(t, true)
	_, b := netManager(t, config.RawScheme+s.addr, nil)
	waitFor(t, "the connection", func() bool { return b.Status().DeviceOpen })
	near, far := net.Pipe()
	defer far.Close()
	_ = far.SetDeadline(time.Now().Add(10 * time.Second))
	if err := b.ServeConn(near, "peer", false); err != nil {
		t.Fatal(err)
	}
	_ = b.SetMode(rfc2217.Mode{Baud: 1200, DataBits: 8, Parity: 'N', StopBits: 1})
	_ = b.SetDTR(false)
	echo(t, far, far, "x\xff\xfb\x00y")
	if a := b.Status().Active; a != "" {
		t.Errorf("shows parameters %q", a)
	}
}

// 连不上、对方不支持时说明原因，并继续重试。
func TestNetworkSerialProblems(t *testing.T) {
	old := netAgreeTimeout
	netAgreeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { netAgreeTimeout = old })
	code := func(b *Bridge) string {
		if p := b.Status().Problem; p != nil {
			return p.Code
		}
		return ""
	}
	s := newNetServer(t, true)
	_, b := netManager(t, config.NetScheme+s.addr, nil)
	waitFor(t, "the reason", func() bool { return code(b) == msg.SerialNotRfc2217("").Code })

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := ln.Addr().String()
	_ = ln.Close()
	_, b = netManager(t, config.NetScheme+gone, nil)
	waitFor(t, "the reason", func() bool { return code(b) == msg.SerialUnreachable("").Code })
}

// 等待对方时停用要立即结束，不必等到时限。
func TestNetworkSerialStopsWhileDialing(t *testing.T) {
	m := NewManager(slog.New(slog.DiscardHandler), nil, nil)
	dialing := make(chan struct{}, 1)
	m.SetDialer(func(ctx context.Context, _, _ string) (net.Conn, error) {
		dialing <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	m.Apply([]config.Bridge{{ID: "n1", Port: config.NetScheme + "192.0.2.1:2217", Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1, Enabled: true}})
	<-dialing
	start := time.Now()
	m.StopAll()
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("stopping took %v", d)
	}
}

// 使用时才打开的：使用者在连上之前就离开了，不能把连接一直占着。
func TestNetworkSerialClientLeavesWhileOpening(t *testing.T) {
	s := newNetServer(t, false)
	m := NewManager(slog.New(slog.DiscardHandler), nil, nil)
	t.Cleanup(m.StopAll)
	dialing, proceed := make(chan struct{}, 1), make(chan struct{})
	m.SetDialer(func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialing <- struct{}{}
		<-proceed
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	})
	m.Apply([]config.Bridge{{ID: "n1", Port: config.NetScheme + s.addr, Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1, OpenOnConnect: true, Enabled: true}})
	b, _ := m.Get("n1")
	near, far := net.Pipe()
	if err := b.ServeConn(near, "peer", false); err != nil {
		t.Fatal(err)
	}
	<-dialing
	_ = far.Close()
	waitFor(t, "the client to leave", func() bool { return !b.hasClient() })
	close(proceed)
	waitFor(t, "the port to be tried", func() bool { return s.count() == 1 })
	waitFor(t, "the port to be released", func() bool { st := b.Status(); return !st.DeviceOpen && st.State == StateListening })
}
