package bridge

import (
	"io"
	"log/slog"
	"net"
	"testing"

	"rsagent/internal/config"
)

func testManager(t *testing.T, dev *fakeDevice, edit func(*config.Bridge)) *Manager {
	t.Helper()
	old := OpenSerial
	OpenSerial = dev.openFn
	t.Cleanup(func() { OpenSerial = old })
	m := NewManager(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	c := config.Bridge{ID: "b1", Port: "/dev/x", Mode: "raw", Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1, ClientPolicy: "replace", TCPPort: 1, Enabled: true}
	if edit != nil {
		edit(&c)
	}
	m.Apply([]config.Bridge{c})
	t.Cleanup(m.StopAll)
	return m
}

func stateOf(m *Manager) State { return m.Status()[0].State }

// 桥接在任一通道可用时运行：节点离线不影响经其他通道来的客户端。
func TestBridgeSurvivesNodeOffline(t *testing.T) {
	dev := &fakeDevice{present: true}
	m := testManager(t, dev, nil)
	if s := stateOf(m); s != StateWaitingNetwork {
		t.Fatalf("state %s, want WaitingNetwork", s)
	}
	b, _ := m.Get("b1")
	c1, _ := net.Pipe()
	if err := b.ServeConn(c1, "peer", false); err == nil {
		t.Fatal("ServeConn accepted a connection while the bridge is not running")
	}

	m.SetHosted(true)
	waitFor(t, "port open", dev.isOpen)
	near, far := net.Pipe()
	defer far.Close()
	if err := b.ServeConn(near, "peer", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "client", b.hasClient)

	m.SetListener(func(network, _ string) (net.Listener, error) { return net.Listen(network, "127.0.0.1:0") })
	m.ClearListener()
	if !b.hasClient() || !dev.isOpen() {
		t.Fatal("node going offline dropped a client of another channel")
	}

	m.SetHosted(false)
	if s := stateOf(m); s != StateWaitingNetwork || dev.isOpen() {
		t.Fatalf("state %s, open %v after the last channel closed", s, dev.isOpen())
	}
}

// 节点离线时断开经 tailnet 来的客户端。
func TestNodeOfflineDropsTailnetClient(t *testing.T) {
	dev := &fakeDevice{present: true}
	m := testManager(t, dev, nil)
	m.SetHosted(true)
	addr := make(chan string, 1)
	m.SetListener(func(network, _ string) (net.Listener, error) {
		ln, err := net.Listen(network, "127.0.0.1:0")
		if err == nil {
			addr <- ln.Addr().String()
		}
		return ln, err
	})
	c := dial(t, <-addr)
	defer c.Close()
	b, _ := m.Get("b1")
	waitFor(t, "client", b.hasClient)
	m.ClearListener()
	if !closedByPeer(c) {
		t.Fatal("tailnet client kept after the node went offline")
	}
}

// 经其他通道来的连接：是否带控制由对方选择，与桥接对外的协议无关；数据流里不混入提示文字。
func TestServeConnFormAndReadiness(t *testing.T) {
	dev := &fakeDevice{present: true}
	m := testManager(t, dev, func(c *config.Bridge) { c.ClientPolicy = "reject" })
	b, _ := m.Get("b1")
	if err := b.Ready(); err != ErrStopped {
		t.Fatalf("Ready = %v, want ErrStopped", err)
	}
	m.SetHosted(true)
	waitFor(t, "port open", dev.isOpen)
	if err := b.Ready(); err != nil {
		t.Fatal(err)
	}

	near, far := net.Pipe()
	defer far.Close()
	go func() { _ = b.ServeConn(near, "peer", true) }()
	first := make([]byte, 1)
	if _, err := io.ReadFull(far, first); err != nil || first[0] != 0xff {
		t.Fatalf("got %x, %v; want the RFC2217 negotiation of a raw bridge", first, err)
	}
	go func() { _, _ = io.Copy(io.Discard, far) }()
	waitFor(t, "client", b.hasClient)

	if err := b.Ready(); err != ErrBusy {
		t.Fatalf("Ready = %v, want ErrBusy", err)
	}
	near2, far2 := net.Pipe()
	go func() { _ = b.ServeConn(near2, "late", false) }()
	if data, _ := io.ReadAll(far2); len(data) != 0 {
		t.Fatalf("text written into the data stream: %q", data)
	}
}
