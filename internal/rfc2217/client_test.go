package rfc2217

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakePort struct {
	mu       sync.Mutex
	mode     Mode
	dtr, rts bool
	breaks   int
	seen     []string // 控制线经过的状态，D、R 为开
}

func (p *fakePort) lock() func() { p.mu.Lock(); return p.mu.Unlock }
func (p *fakePort) lines() {
	s := ""
	if p.dtr {
		s += "D"
	}
	if p.rts {
		s += "R"
	}
	if n := len(p.seen); n == 0 || p.seen[n-1] != s {
		p.seen = append(p.seen, s)
	}
}
func (p *fakePort) GetMode() Mode                     { defer p.lock()(); return p.mode }
func (p *fakePort) SetMode(m Mode) error              { defer p.lock()(); p.mode = m; return nil }
func (p *fakePort) SetDTR(v bool) error               { defer p.lock()(); p.dtr = v; p.lines(); return nil }
func (p *fakePort) SetRTS(v bool) error               { defer p.lock()(); p.rts = v; p.lines(); return nil }
func (p *fakePort) DTR() bool                         { defer p.lock()(); return p.dtr }
func (p *fakePort) RTS() bool                         { defer p.lock()(); return p.rts }
func (p *fakePort) Break(time.Duration) error         { defer p.lock()(); p.breaks++; return nil }
func (p *fakePort) Purge(bool, bool) error            { return nil }
func (p *fakePort) ModemStatus() (ModemStatus, error) { return ModemStatus{DSR: true, DCD: true}, nil }

// 参数与控制线要在其后的数据之前生效，数据里的 0xFF 不能丢也不能多。
func TestClientDrivesServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := &fakePort{mode: Mode{Baud: 9600, DataBits: 8, Parity: 'N', StopBits: 1}, dtr: true, rts: true}
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		s := NewServer(c, port, slog.New(slog.DiscardHandler))
		_ = s.Start()
		_, _ = io.Copy(s, struct{ io.Reader }{s}) // 回显
	}()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	modem := make(chan ModemStatus, 8)
	c, err := NewClient(conn, func(m ModemStatus) { modem <- m })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	want := Mode{Baud: 16712447, DataBits: 7, Parity: 'E', StopBits: 2} // 0x00FF02FF，参数里也有 0xFF
	_ = c.SetMode(want)
	_ = c.SetLines(false, true)
	_ = c.Break(true)
	data := bytes.Repeat([]byte{0xFF, 0xFF, 0, 0xF0, 0xFA, 13, 10}, 500)
	go func() { _, _ = c.Write(data) }()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	got := make([]byte, len(data))
	if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("echo differs: %v", err)
	}
	if m := port.GetMode(); m != want || port.DTR() || !port.RTS() || port.breaks != 1 {
		t.Errorf("mode %v, dtr %v, rts %v, breaks %d", m, port.DTR(), port.RTS(), port.breaks)
	}
	select {
	case m := <-modem:
		if !m.DSR || !m.DCD || m.CTS || m.RI {
			t.Errorf("modem status %+v", m)
		}
	default:
		t.Error("the modem status was not reported")
	}
}

// 对方支持才往下走；只传原始数据的、已被占用的都要说得出原因，协商期间到的数据不能丢。
func TestNegotiate(t *testing.T) {
	try := func(peer func(net.Conn)) (*Client, error) {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		go func() {
			if c, err := ln.Accept(); err == nil {
				peer(c)
			}
		}()
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		c, err := NewClient(conn, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c, c.Negotiate(500 * time.Millisecond)
	}
	// 只以 DO 同意的（如 ser2net）
	c, err := try(func(c net.Conn) { _, _ = c.Write([]byte{'h', 'i', iac, do, optComPort, '!'}) })
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 3)
	if _, err := io.ReadFull(c, got); err != nil || string(got) != "hi!" {
		t.Errorf("data sent while negotiating: %q, %v", got, err)
	}
	// rsagent 自己的服务端
	if _, err := try(func(c net.Conn) {
		s := NewServer(c, &fakePort{}, slog.New(slog.DiscardHandler))
		_ = s.Start()
		_, _ = io.Copy(io.Discard, struct{ io.Reader }{s})
	}); err != nil {
		t.Error("our own server:", err)
	}
	if _, err := try(func(c net.Conn) { _, _ = c.Write([]byte("login: ")) }); err != ErrUnsupported {
		t.Errorf("a raw port: %v", err)
	}
	if _, err := try(func(c net.Conn) { _, _ = io.Copy(struct{ io.Writer }{c}, struct{ io.Reader }{c}) }); err != ErrUnsupported {
		t.Errorf("a raw port that echoes: %v", err)
	}
	if _, err := try(func(c net.Conn) {
		_, _ = io.ReadFull(c, make([]byte, 15)) // 读完对方送来的再断开，否则会变成重置
		_, _ = c.Write([]byte("rsagent: port busy\r\n"))
		_ = c.Close()
	}); err == nil || err.Error() != "rsagent: port busy" {
		t.Errorf("a busy port: %v", err)
	}
}

// 远端采用了别的参数时要知道；连着改时，对旧要求的回应不算。
func TestRejectedParameter(t *testing.T) {
	near, far := net.Pipe()
	defer near.Close()
	defer far.Close()
	go func() { _, _ = io.Copy(io.Discard, far) }()
	var told []uint32
	c := &Client{conn: near, OnRejected: func(_ string, want, got uint32) { told = append(told, want, got) }}
	answer := func(baud byte) {
		if err := c.handleSub([]byte{optComPort, cmdSetBaudrate + respOffset, 0, 0, 0, baud}); err != nil {
			t.Fatal(err)
		}
	}
	m := Mode{Baud: 100, DataBits: 8, Parity: 'N', StopBits: 1}
	_ = c.SetMode(m)
	m.Baud = 200
	_ = c.SetMode(m)
	answer(100)
	answer(200)
	if len(told) != 0 {
		t.Fatalf("accepted parameters reported as rejected: %v", told)
	}
	_ = c.SetMode(m)
	answer(96)
	if len(told) != 2 || told[0] != 200 || told[1] != 96 {
		t.Fatalf("got %v, want [200 96]", told)
	}
}

// 两根线只能先后改变，中间经过的状态不能让开发板误会：只开 RTS 是复位，只开 DTR 是要进下载模式，都关是取消。
func TestSetLinesOrder(t *testing.T) {
	near, far := net.Pipe()
	defer near.Close()
	port := &fakePort{dtr: true, rts: true}
	s := NewServer(far, port, slog.New(slog.DiscardHandler))
	go func() { _, _ = io.Copy(io.Discard, near) }()
	go func() { _ = s.Start(); _, _ = io.Copy(io.Discard, struct{ io.Reader }{s}) }()
	c := &Client{conn: near}
	for _, step := range []struct {
		name     string
		dtr, rts bool
		want     string
	}{
		{"opening a port", false, false, "D "},
		{"asking for download mode", true, false, "D"},
		{"resetting into download mode", false, true, "DR R"},
		{"releasing", false, false, ""},
		{"opening for a terminal", true, true, "D DR"},
		{"only RTS", false, true, "DR R"},
		{"swapping back", true, false, "DR D"},
	} {
		port.mu.Lock()
		port.seen = nil
		port.mu.Unlock()
		if err := c.SetLines(step.dtr, step.rts); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(5 * time.Second); port.DTR() != step.dtr || port.RTS() != step.rts; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: the lines did not change", step.name)
			}
		}
		time.Sleep(20 * time.Millisecond) // 等另一根线的命令也到
		port.mu.Lock()
		got := strings.Join(port.seen, " ")
		port.mu.Unlock()
		if got != step.want {
			t.Errorf("%s: passed through %q, want %q", step.name, got, step.want)
		}
	}
}
