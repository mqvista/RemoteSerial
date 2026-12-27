package forward

import (
	"context"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/msg"
)

// localNet 用本机地址代替 tailnet 侧的监听。
type localNet struct{ addr chan string }

func (n localNet) Listen(network, _ string) (net.Listener, error) {
	ln, err := net.Listen(network, "127.0.0.1:0")
	if err == nil {
		n.addr <- ln.Addr().String()
	}
	return ln, err
}

func (n localNet) ListenPacket(int) (net.PacketConn, error) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err == nil {
		n.addr <- pc.LocalAddr().String()
	}
	return pc, err
}

func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// echoTCP 是目标：原样送回，并报告每条连接的结束。
func echoTCP(t *testing.T) (addr string, ended chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	ended = make(chan struct{}, 10)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.Copy(c, c)
				_ = c.Close()
				ended <- struct{}{}
			}()
		}
	}()
	return ln.Addr().String(), ended
}

func echoed(t *testing.T, c net.Conn) {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	defer c.SetDeadline(time.Time{})
	buf := make([]byte, 4)
	if _, err := io.WriteString(c, "ping"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("got %q, %v", buf, err)
	}
}

func closed(t *testing.T, c net.Conn) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, err := c.Read(make([]byte, 1))
	if ne, ok := err.(net.Error); err == nil || ok && ne.Timeout() {
		t.Fatalf("still connected (%v)", err)
	}
}

func dial(t *testing.T, network, addr string) net.Conn {
	t.Helper()
	c, err := net.Dial(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func received(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal("the target connection was not closed")
	}
}

// 每条连接各开一条到目标的，任一边结束时另一边随之结束；改名不断开，改目标、停用、删除立即断开。
func TestForwardTCP(t *testing.T) {
	target, ended := echoTCP(t)
	other, _ := echoTCP(t)
	n := localNet{make(chan string, 1)}
	m := NewManager(Options{})
	defer m.StopAll()
	f := config.Forward{ID: "f1", Name: "plc", Protocol: "tcp", Target: target, Port: 1, Enabled: true}
	m.Apply([]config.Forward{f})
	if s := m.Status()[0]; s.State != StateNoChannel {
		t.Fatalf("state %s without a channel", s.State)
	}
	m.SetNetwork(n)
	addr := <-n.addr
	c1, c2 := dial(t, "tcp", addr), dial(t, "tcp", addr)
	echoed(t, c1)
	echoed(t, c2)
	if s := m.Status()[0]; s.State != StateReady || s.Clients != 2 {
		t.Fatalf("status %+v", s)
	}
	_ = c1.Close()
	received(t, ended)
	until(t, "the first client to leave", func() bool { return m.Status()[0].Clients == 1 })

	f.Name = "renamed"
	m.Apply([]config.Forward{f})
	echoed(t, c2)
	if m.Status()[0].Name != "renamed" {
		t.Error("the new name is not shown")
	}

	f.Target = other
	m.Apply([]config.Forward{f})
	closed(t, c2)
	received(t, ended)
	c := dial(t, "tcp", <-n.addr)
	echoed(t, c)

	m.SetNetwork(nil)
	closed(t, c)
	m.SetNetwork(n)
	c = dial(t, "tcp", <-n.addr)
	echoed(t, c)
	f.Enabled = false
	m.Apply([]config.Forward{f})
	closed(t, c)
	fw, _ := m.Get("f1")
	if _, code := fw.Open(context.Background(), "tcp"); code != link.CodeDeviceStopped {
		t.Errorf("a stopped forward answered %q", code)
	}
	if s := m.Status()[0]; s.State != StateOff || s.Clients != 0 {
		t.Errorf("status %+v", s)
	}
}

func TestForwardUDP(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	go func() {
		buf := make([]byte, 100)
		for {
			k, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = pc.WriteTo(buf[:k], from)
		}
	}()
	n := localNet{make(chan string, 1)}
	m := NewManager(Options{})
	defer m.StopAll()
	m.SetNetwork(n)
	m.Apply([]config.Forward{{ID: "f1", Protocol: "udp", Target: pc.LocalAddr().String(), Port: 1, Enabled: true}})
	addr := <-n.addr
	echoed(t, dial(t, "udp", addr))
	echoed(t, dial(t, "udp", addr))
	if s := m.Status()[0]; s.Clients != 2 {
		t.Errorf("clients %d, want 2", s.Clients)
	}
	m.Apply(nil) // 不能卡在还没有结束的来源上
}

// 没有通过认证的连接到不了目标。
func TestForwardNeedsAdmission(t *testing.T) {
	target, _ := echoTCP(t)
	n := localNet{make(chan string, 1)}
	m := NewManager(Options{Admit: func(_ context.Context, c net.Conn, id string) (net.Conn, string, bool) {
		if id != "f1" {
			t.Errorf("asked about %q", id)
		}
		_ = c.Close()
		return nil, "", false
	}})
	defer m.StopAll()
	m.SetNetwork(n)
	m.Apply([]config.Forward{{ID: "f1", Protocol: "tcp", Target: target, Port: 1, Enabled: true}})
	closed(t, dial(t, "tcp", <-n.addr))
	if s := m.Status()[0]; s.Clients != 0 {
		t.Errorf("clients %d", s.Clients)
	}
}

// 管理端口把从本机来的请求都当作本机使用者，所以不能转发过去，写成主机名也不行。
func TestForwardRefusesOwnAdminPage(t *testing.T) {
	target, _ := echoTCP(t)
	own := netip.MustParseAddrPort(target)
	m := NewManager(Options{Own: func(a netip.AddrPort) bool { return a.Port() == own.Port() && a.Addr().IsLoopback() }})
	defer m.StopAll()
	_, port, _ := net.SplitHostPort(target)
	for _, host := range []string{"127.0.0.1", "localhost"} {
		m.Apply([]config.Forward{{ID: "f1", Protocol: "tcp", Target: net.JoinHostPort(host, port), Port: 1, Enabled: true}})
		f, _ := m.Get("f1")
		if _, code := f.Open(context.Background(), "tcp"); code != link.CodeUnreachable {
			t.Errorf("%s: code %q", host, code)
		}
		if p := m.Status()[0].Problem; p == nil || p.Code != msg.ForwardOwnPort().Code {
			t.Errorf("%s: problem %+v", host, p)
		}
	}
}

func TestForwardLimits(t *testing.T) {
	target, _ := echoTCP(t)
	m := NewManager(Options{})
	defer m.StopAll()
	m.Apply([]config.Forward{{ID: "f1", Protocol: "tcp", Target: target, Port: 1, Enabled: true}})
	f, _ := m.Get("f1")
	if _, code := f.Open(context.Background(), "udp"); code != link.CodeUnsupported {
		t.Errorf("wrong protocol: %q", code)
	}
	var last net.Conn
	for range maxConns {
		c, code := f.Open(context.Background(), "tcp")
		if code != "" {
			t.Fatal(code)
		}
		last = c
	}
	if _, code := f.Open(context.Background(), "tcp"); code != link.CodeBusy {
		t.Errorf("over the limit: %q", code)
	}
	_ = last.Close()
	c, code := f.Open(context.Background(), "tcp")
	if code != "" {
		t.Fatalf("a closed connection still counts: %q", code)
	}
	_ = c.Close()
}
