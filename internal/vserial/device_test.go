package vserial

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"rsagent/internal/rfc2217"
)

// fakeRemote 记录送到远端的一切，并回显数据。
type fakeRemote struct {
	io.Reader
	w *io.PipeWriter

	mu   sync.Mutex
	log  []string
	data []byte
}

func newFakeRemote() *fakeRemote {
	r, w := io.Pipe()
	return &fakeRemote{Reader: r, w: w}
}
func (f *fakeRemote) note(s string) error {
	f.mu.Lock()
	f.log = append(f.log, s)
	f.mu.Unlock()
	return nil
}
func (f *fakeRemote) notes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}
func (f *fakeRemote) Close() error { return f.w.CloseWithError(io.EOF) }
func (f *fakeRemote) Write(p []byte) (int, error) {
	_ = f.note("data " + string(p))
	return f.w.Write(p)
}
func (f *fakeRemote) SetMode(m rfc2217.Mode) error { return f.note(m.String()) }
func (f *fakeRemote) SetLines(dtr, rts bool) error {
	s := "lines"
	if dtr {
		s += " DTR"
	}
	if rts {
		s += " RTS"
	}
	return f.note(s)
}
func (f *fakeRemote) Break(on bool) error {
	if on {
		return f.note("break")
	}
	return f.note("break end")
}

// host 扮演系统的 USB/IP 使用端。
type host struct {
	t   *testing.T
	c   net.Conn
	seq uint32
}

type answer struct {
	cmd, seq uint32
	status   int32
	data     []byte
}

func attachTo(t *testing.T, d *device) *host {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _ = d.serve(c) }()
		}
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	req := make([]byte, 40)
	copy(req, []byte{1, 0x11, 0x80, 3})
	copy(req[8:], busID)
	if _, err := c.Write(req); err != nil {
		t.Fatal(err)
	}
	head := make([]byte, 8+312)
	if _, err := io.ReadFull(c, head); err != nil || head[7] != 0 {
		t.Fatalf("import: %v %v", err, head[:8])
	}
	return &host{t: t, c: c}
}

func (h *host) submit(ep byte, in bool, size int, setup [8]byte, data []byte) uint32 {
	h.t.Helper()
	h.seq++
	b := make([]byte, 48)
	be.PutUint32(b, cmdSubmit)
	be.PutUint32(b[4:], h.seq)
	be.PutUint32(b[8:], devID)
	if in {
		be.PutUint32(b[12:], 1)
	}
	be.PutUint32(b[16:], uint32(ep))
	be.PutUint32(b[24:], uint32(size))
	copy(b[40:], setup[:])
	if _, err := h.c.Write(append(b, data...)); err != nil {
		h.t.Fatal(err)
	}
	return h.seq
}
func (h *host) read(size int) uint32  { return h.submit(2, true, size, [8]byte{}, nil) }
func (h *host) write(s string) uint32 { return h.submit(2, false, len(s), [8]byte{}, []byte(s)) }
func (h *host) set(req byte, v uint16, data []byte) {
	h.t.Helper()
	setup := [8]byte{0x21, req}
	binary.LittleEndian.PutUint16(setup[2:], v)
	binary.LittleEndian.PutUint16(setup[6:], uint16(len(data)))
	h.submit(0, false, len(data), setup, data)
	if a := h.next(); a.status != 0 {
		h.t.Fatalf("control request %#x failed: %d", req, a.status)
	}
}
func (h *host) cancel(target uint32) {
	h.seq++
	b := make([]byte, 48)
	be.PutUint32(b, cmdUnlink)
	be.PutUint32(b[4:], h.seq)
	be.PutUint32(b[20:], target)
	if _, err := h.c.Write(b); err != nil {
		h.t.Fatal(err)
	}
}

// next 读一条答复；读取的数据只可能来自端点 2。
func (h *host) next() answer {
	h.t.Helper()
	b := make([]byte, 48)
	if _, err := io.ReadFull(h.c, b); err != nil {
		h.t.Fatal(err)
	}
	a := answer{cmd: be.Uint32(b), seq: be.Uint32(b[4:]), status: int32(be.Uint32(b[20:]))}
	return a
}
func (h *host) nextData(seq uint32) string {
	h.t.Helper()
	b := make([]byte, 48)
	if _, err := io.ReadFull(h.c, b); err != nil {
		h.t.Fatal(err)
	}
	if be.Uint32(b) != retSubmit || be.Uint32(b[4:]) != seq {
		h.t.Fatalf("unexpected answer %d to %d, want %d", be.Uint32(b), be.Uint32(b[4:]), seq)
	}
	data := make([]byte, be.Uint32(b[24:]))
	if _, err := io.ReadFull(h.c, data); err != nil {
		h.t.Fatal(err)
	}
	return string(data)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out: " + what)
		}
	}
}

func lineCoding(baud uint32, stop, parity, bits byte) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, baud), stop, parity, bits)
}

// 没有程序打开 COM 口时不占用远端；打开后参数、控制线、数据按次序送达；关闭后放开。
func TestRemoteIsUsedOnlyWhileThePortIsOpen(t *testing.T) {
	opened := make(chan *fakeRemote, 4)
	var mu sync.Mutex
	inUse := false
	d := newDevice(Options{
		Open: func(context.Context, func(rfc2217.ModemStatus)) (Remote, error) {
			r := newFakeRemote()
			opened <- r
			return r, nil
		},
		OnUse: func(open bool, _ error) { mu.Lock(); inUse = open; mu.Unlock() },
	})
	h := attachTo(t, d)
	h.set(0x20, 0, lineCoding(9600, 0, 0, 8)) // 系统接入设备时设的参数
	select {
	case <-opened:
		t.Fatal("the remote port was opened before any program used the COM port")
	case <-time.After(100 * time.Millisecond):
	}
	first := h.read(4096)
	r := <-opened
	eventually(t, "first settings", func() bool { return len(r.notes()) >= 2 })
	h.set(0x20, 0, lineCoding(19200, 2, 2, 7))
	h.set(0x22, 1, nil)
	h.write("abc")
	h.set(0x23, 0xffff, nil)
	eventually(t, "break", func() bool { n := r.notes(); return len(n) > 0 && n[len(n)-1] == "break" })
	want := []string{"9600 8N1", "lines", "19200 7E2", "lines DTR", "data abc", "break"}
	if got := r.notes(); len(got) != len(want) || !equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	// 写入的答复与回显的先后不定
	for range 2 {
		if a := h.next(); a.seq == first {
			got := make([]byte, 3)
			if _, err := io.ReadFull(h.c, got); err != nil || string(got) != "abc" {
				t.Fatalf("echo %q, %v", got, err)
			}
		}
	}
	h.cancel(h.read(4096))
	if a := h.next(); a.cmd != retUnlink || a.status != errReset {
		t.Fatalf("cancelling a pending read: %+v", a)
	}
	eventually(t, "release", func() bool { mu.Lock(); defer mu.Unlock(); return !inUse })
	if _, err := r.w.Write([]byte("x")); err == nil {
		t.Error("the remote port is still open")
	}
}

func equal(a, b []string) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// 已经交出的读取又被取消，数据没有到程序手里：要重发，且排在后来的数据之前。
func TestCancelledDataIsSentAgain(t *testing.T) {
	defer func(v bool) { resendCancelled = v }(resendCancelled)
	for _, resend := range []bool{true, false} {
		resendCancelled = resend
		r := newFakeRemote()
		d := newDevice(Options{Open: func(context.Context, func(rfc2217.ModemStatus)) (Remote, error) { return r, nil }})
		h := attachTo(t, d)
		seq := h.read(4096)
		_, _ = r.w.Write([]byte("first "))
		if got := h.nextData(seq); got != "first " {
			t.Fatalf("got %q", got)
		}
		h.cancel(seq)
		if a := h.next(); a.cmd != retUnlink || a.status != 0 {
			t.Fatalf("cancelling a finished read: %+v", a)
		}
		_, _ = r.w.Write([]byte("second"))
		eventually(t, "second", func() bool { d.mu.Lock(); defer d.mu.Unlock(); return bytes.HasSuffix(d.in, []byte("second")) })
		want := "second"
		if resend {
			want = "first second"
		}
		if got := h.nextData(h.read(4096)); got != want {
			t.Errorf("resend %v: got %q, want %q", resend, got, want)
		}
	}
}

// 远端断开时 COM 口保留，恢复后用当前的参数重新打开；这期间写入不会卡住程序。
func TestReconnectsWithTheCurrentSettings(t *testing.T) {
	var mu sync.Mutex
	var last *fakeRemote
	calls := 0
	d := newDevice(Options{Open: func(context.Context, func(rfc2217.ModemStatus)) (Remote, error) {
		mu.Lock()
		defer mu.Unlock()
		if calls++; calls == 2 {
			return nil, errors.New("offline")
		}
		last = newFakeRemote()
		return last, nil
	}})
	h := attachTo(t, d)
	h.read(4096)
	eventually(t, "first open", func() bool { mu.Lock(); defer mu.Unlock(); return last != nil })
	mu.Lock()
	r := last
	last = nil
	mu.Unlock()
	h.set(0x20, 0, lineCoding(57600, 0, 0, 8))
	h.set(0x22, 3, nil)
	eventually(t, "settings", func() bool { return len(r.notes()) >= 3 })
	_ = r.Close()
	eventually(t, "second attempt", func() bool { mu.Lock(); defer mu.Unlock(); return calls >= 2 })
	seq := h.write("lost")
	if a := h.next(); a.seq != seq || a.status != 0 {
		t.Fatalf("writing while offline: %+v", a)
	}
	eventually(t, "reconnect", func() bool { mu.Lock(); defer mu.Unlock(); return last != nil && len(last.notes()) >= 2 })
	mu.Lock()
	defer mu.Unlock()
	if got := last.notes(); got[0] != "57600 8N1" || got[1] != "lines DTR RTS" {
		t.Errorf("settings after reconnecting: %q", got)
	}
}

// 两个方向同时大量传送，内容与次序都不变。
func TestBulkTransfer(t *testing.T) {
	r := newFakeRemote()
	d := newDevice(Options{Open: func(context.Context, func(rfc2217.ModemStatus)) (Remote, error) { return r, nil }})
	h := attachTo(t, d)
	data := make([]byte, 4<<20)
	for i := range data {
		data[i] = byte(i * 7 >> 3)
	}
	reading := h.read(4096)
	pending := make(chan struct{}, 4) // 系统一次只挂出几个写入
	go func() {
		for off := 0; off < len(data); off += 5000 {
			chunk := data[off:min(off+5000, len(data))]
			b := make([]byte, 48, 48+len(chunk))
			be.PutUint32(b, cmdSubmit)
			be.PutUint32(b[4:], 1<<20)
			be.PutUint32(b[16:], 2)
			be.PutUint32(b[24:], uint32(len(chunk)))
			pending <- struct{}{}
			if _, err := h.c.Write(append(b, chunk...)); err != nil {
				return
			}
		}
	}()
	var got []byte
	head := make([]byte, 48)
	for len(got) < len(data) {
		if _, err := io.ReadFull(h.c, head); err != nil {
			t.Fatal(err)
		}
		if be.Uint32(head[4:]) != reading {
			<-pending
			continue
		}
		part := make([]byte, be.Uint32(head[24:]))
		if _, err := io.ReadFull(h.c, part); err != nil {
			t.Fatal(err)
		}
		got = append(got, part...)
		reading = h.read(4096)
	}
	if !bytes.Equal(got, data) {
		t.Error("the data changed on the way")
	}
}

// 接入前先查询设备清单的使用端（usbip-macos）：答复清单，且不影响之后的接入。
func TestDeviceList(t *testing.T) {
	d := newDevice(Options{Serial: "RS1"})
	a, b := net.Pipe()
	defer a.Close()
	done := make(chan error, 1)
	go func() { done <- d.serve(b) }()
	_ = a.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := a.Write([]byte{1, 0x11, 0x80, 5, 0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(a)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte{1, 0x11, 0, 5, 0, 0, 0, 0, 0, 0, 0, 1}, deviceRecord()...)
	if !bytes.Equal(got, append(want, 2, 2, 1, 0, 10, 0, 0, 0)) {
		t.Errorf("device list: %x", got)
	}
	if err := <-done; !errors.Is(err, errListed) {
		t.Error(err)
	}
	attachTo(t, d)
}
