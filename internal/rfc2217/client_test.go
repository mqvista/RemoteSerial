package rfc2217

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"
)

type fakePort struct {
	mu       sync.Mutex
	mode     Mode
	dtr, rts bool
	breaks   int
	resets   int // 「DTR 关、RTS 开」出现的次数，开发板把它当作复位
}

func (p *fakePort) lock() func() { p.mu.Lock(); return p.mu.Unlock }
func (p *fakePort) lines() {
	if !p.dtr && p.rts {
		p.resets++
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

// 打开串口时把两根线都关掉，不能让开发板重启；反过来打开两根线也一样。
func TestSetLinesDoesNotReset(t *testing.T) {
	near, far := net.Pipe()
	defer near.Close()
	port := &fakePort{dtr: true, rts: true}
	s := NewServer(far, port, slog.New(slog.DiscardHandler))
	go func() { _, _ = io.Copy(io.Discard, near) }()
	go func() { _ = s.Start(); _, _ = io.Copy(io.Discard, struct{ io.Reader }{s}) }()
	c := &Client{conn: near}
	for _, on := range []bool{false, true, false} {
		if err := c.SetLines(on, on); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(5 * time.Second); port.DTR() != on || port.RTS() != on; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("lines did not become %v", on)
			}
		}
	}
	defer port.lock()()
	if port.resets != 0 {
		t.Errorf("the lines passed through the reset state %d times", port.resets)
	}
}
