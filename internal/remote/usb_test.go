package remote

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"rsagent/internal/access"
	"rsagent/internal/config"
	"rsagent/internal/link"
)

type usbDevice struct{ opened chan net.Conn }

func (d usbDevice) Open(context.Context, string) (net.Conn, link.Code) {
	a, b := net.Pipe()
	d.opened <- b
	return a, ""
}
func (usbDevice) Serve(c, target net.Conn) { go link.Splice(c, target) }

// 远端的设备拔了再插、连接断开后都自动接上；关掉后不再占用。
func TestUSBDeviceIsReattached(t *testing.T) {
	poll, retry, imp, can := usbPoll, usbRetry, importUSB, canUseUSB
	t.Cleanup(func() { usbPoll, usbRetry, importUSB, canUseUSB = poll, retry, imp, can })
	usbPoll, usbRetry, canUseUSB = 20*time.Millisecond, 20*time.Millisecond, func() bool { return true }
	importUSB = func(ctx context.Context, c net.Conn, attached func()) error { // 代替系统
		defer c.Close()
		defer context.AfterFunc(ctx, func() { _ = c.Close() })()
		attached()
		_, _ = io.Copy(io.Discard, c)
		return nil
	}
	var mu sync.Mutex
	code := link.CodeDeviceAbsent
	dev := usbDevice{make(chan net.Conn, 9)}
	h, err := access.New(access.Options{
		Dir: t.TempDir(),
		Info: func() link.Info {
			mu.Lock()
			defer mu.Unlock()
			return link.Info{Name: "site", Devices: []link.Device{}, USB: []link.USB{{ID: "u", Name: "board", Device: "303a:1001", Code: code}}}
		},
		USB: func(id string) (access.Forward, bool) { return dev, id == "u" },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Apply(config.Channels{Direct: config.DirectChannel{Enabled: true, Bind: "127.0.0.1", Port: freePortOf(t)}})
	for h.Status().Direct.State != access.StateOnline {
		time.Sleep(10 * time.Millisecond)
	}
	_, token, err := h.NewToken("laptop")
	if err != nil {
		t.Fatal(err)
	}
	m := newManager(t, t.TempDir(), nil)
	ds := h.Status().Direct
	id, err := m.Add("", "direct://"+ds.Listen+"?fp="+ds.Fingerprint, token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetForward(id, Forward{Target: link.TargetUSB, Device: "u", Name: "board", Virtual: true}); err != nil {
		t.Fatal(err)
	}
	shows := func(open bool, problem string) func(Status) bool {
		return func(s Status) bool {
			f := s.Forwards[0]
			return f.VirtualOpen == open && (problem == "") == (f.VirtualProblem == nil) && (problem == "" || f.VirtualProblem.Code == problem)
		}
	}
	waitUntil(t, m, "the reason", shows(false, "link.DEVICE_ABSENT"))
	if len(dev.opened) != 0 {
		t.Fatal("tried to open a device that is not there")
	}
	mu.Lock()
	code = ""
	mu.Unlock()
	for range 2 { // 第二次是断开之后
		waitUntil(t, m, "the device", shows(true, ""))
		_ = (<-dev.opened).Close()
	}
	c := <-dev.opened
	if _, err := m.SetForward(id, Forward{Target: link.TargetUSB, Device: "u", Name: "board"}); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("the device is still in use after it was switched off: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if len(dev.opened) != 0 {
		t.Fatal("attached again after it was switched off")
	}
}

func freePortOf(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}
