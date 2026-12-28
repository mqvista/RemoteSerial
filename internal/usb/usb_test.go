package usb

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/link"
)

func TestFindDevice(t *testing.T) {
	all := []Device{
		{VID: "303a", PID: "1001", Serial: "A", Bus: "1-1"},
		{VID: "0483", PID: "3748", Bus: "1-2"},
		{VID: "0483", PID: "3748", Bus: "1-3"},
		{VID: "0001", PID: "0002", Serial: "same", Bus: "2-1"},
		{VID: "0001", PID: "0002", Serial: "same", Bus: "2-2"},
	}
	for _, c := range []struct {
		cfg  config.USB
		want string
	}{
		{config.USB{VID: "303a", PID: "1001", Serial: "A", Bus: "9-9"}, "1-1"}, // 换了插口
		{config.USB{VID: "0483", PID: "3748", Bus: "1-3"}, "1-3"},
		{config.USB{VID: "0483", PID: "3748", Bus: "1-4"}, ""}, // 没有序列号，不能认成别的插口上同型号的
		{config.USB{VID: "303a", PID: "1001", Bus: "1-1"}, ""},
		{config.USB{VID: "0001", PID: "0002", Serial: "same", Bus: "2-2"}, "2-2"},
	} {
		if d, _ := find(all, c.cfg); d.Bus != c.want {
			t.Errorf("%+v: got %q, want %q", c.cfg, d.Bus, c.want)
		}
	}
}

// 插口会用在 sysfs 的路径与提权的命令行里。
func TestValidBus(t *testing.T) {
	for s, want := range map[string]bool{
		"1-1": true, "3-1.4.2": true, "10-12": true,
		"": false, "usb1": false, "1-1:1.0": false, "../1-1": false, "1-1/..": false, "1-1 --all": false, "1-1\n": false, "1-0.": false,
	} {
		if ValidBus(s) != want {
			t.Errorf("%q: got %v", s, !want)
		}
	}
}

func TestParseState(t *testing.T) {
	got, err := parseState([]byte(`{"Devices": [
  {"BusId": "2-3", "ClientIPAddress": null, "Description": "USB JTAG/serial debug unit, COM5", "InstanceId": "USB\\VID_303A&PID_1001\\7C:DF:A1:00:00:01", "IsForced": false, "PersistedGuid": null, "StubInstanceId": null},
  {"BusId": "2-4", "ClientIPAddress": null, "Description": "ST-Link", "InstanceId": "USB\\VID_0483&PID_3748\\6&2A1B&0&4", "IsForced": false, "PersistedGuid": "5f1c1d5e-0000-0000-0000-000000000000", "StubInstanceId": null},
  {"BusId": null, "ClientIPAddress": null, "Description": "unplugged", "InstanceId": "USB\\VID_0001&PID_0002\\X", "IsForced": false, "PersistedGuid": "5f1c1d5e-0000-0000-0000-000000000001", "StubInstanceId": null}
]}`))
	want := []Device{
		{VID: "303a", PID: "1001", Serial: "7C:DF:A1:00:00:01", Bus: "2-3", Name: "USB JTAG/serial debug unit, COM5"},
		{VID: "0483", PID: "3748", Bus: "2-4", Name: "ST-Link", Bound: true},
	}
	if err != nil || len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestParsePorts(t *testing.T) {
	const status = "hub port sta spd dev      sockfd local_busid\n" +
		"hs  0000 006 003 00010002 000009 3-1\nhs  0001 004 000 00000000 000000 0-0\nss  0008 004 000 00000000 000000 0-0\n"
	if p, ok := parsePorts(status, false); !ok || p != 1 {
		t.Errorf("high speed: %d %v", p, ok)
	}
	if p, ok := parsePorts(status, true); !ok || p != 8 {
		t.Errorf("super speed: %d %v", p, ok)
	}
	if _, ok := parsePorts("hs  0000 006 003 00010002 000009 3-1\n", false); ok {
		t.Error("a port in use was offered")
	}
}

func testRecord(bus string) Record {
	var r Record
	copy(r[busOffset:], bus)
	r[291], r[295], r[299] = 1, 7, 3
	return r
}

// 接入的请求与应答：两边对得上，设备号原样送到。
func TestImportHandshake(t *testing.T) {
	rec := testRecord("1-1.4")
	a, b := net.Pipe()
	defer a.Close()
	done := make(chan error, 1)
	go func() { done <- answerImport(b, &rec) }()
	got, err := requestImport(a, "1-1.4")
	if err != nil || got != rec || <-done != nil || got.devID() != 1<<16|7 || got.speed() != 3 {
		t.Fatalf("%v, device %x, speed %d", err, got.devID(), got.speed())
	}

	a, b = net.Pipe()
	go func() { done <- answerImport(b, &rec); b.Close() }()
	if _, err := requestImport(a, "1-1"); err == nil || <-done == nil {
		t.Fatal("another device was handed out")
	}

	a, b = net.Pipe()
	go func() {
		_, _ = io.ReadFull(b, make([]byte, 40))
		_, _ = b.Write([]byte{1, 0x11, 0, 3, 0, 0, 0, 2})
	}()
	if _, err := requestImport(a, "1-1"); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy device: %v", err)
	}
}

// fakeHost 用一条管道代替设备。
type fakeHost struct {
	mu      sync.Mutex
	devices []Device
	err     error
	device  chan net.Conn // 设备的一侧
	held    atomic.Int32
}

func (h *fakeHost) List(context.Context) ([]Device, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Device{}, h.devices...), nil
}

func (h *fakeHost) Open(_ context.Context, d Device) (net.Conn, error) {
	if h.err != nil {
		return nil, h.err
	}
	a, b := net.Pipe()
	h.held.Add(1)
	h.device <- b
	rec := testRecord(d.Bus)
	return &prefixed{Conn: a, head: rec[:], end: sync.OnceFunc(func() { h.held.Add(-1) })}, nil
}

func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// 一个设备只给一个人用；用完、停止共享、删除后都要还给系统，否则这台电脑自己再也用不了它。
func TestShareTakesAndReturnsDevice(t *testing.T) {
	h := &fakeHost{devices: []Device{{VID: "303a", PID: "1001", Serial: "A", Bus: "1-1"}}, device: make(chan net.Conn, 9)}
	m := NewManager(Options{Host: h})
	defer m.StopAll()
	cfg := config.USB{ID: "u", Name: "board", VID: "303a", PID: "1001", Serial: "A", Bus: "1-1", Enabled: true}
	gone := config.USB{ID: "x", VID: "0001", PID: "0002", Bus: "1-9", Enabled: true}
	m.Apply([]config.USB{cfg, gone})
	state := func() string { return m.Status()[0].State }
	until(t, "the device", func() bool { return state() == StateReady })
	if list, _ := m.Devices(t.Context()); len(list) != 0 {
		t.Fatalf("a shared device is offered again: %+v", list)
	}
	s, _ := m.Get("u")
	open := func() (user net.Conn) {
		t.Helper()
		c, code := s.Open(t.Context(), link.FormUSBIP)
		if code != "" {
			t.Fatalf("code %s", code)
		}
		user, remote := net.Pipe()
		s.Serve(remote, c)
		rec := make([]byte, recordSize)
		if _, err := io.ReadFull(user, rec); err != nil || string(rec[busOffset:busOffset+3]) != "1-1" {
			t.Fatalf("record: %v", err)
		}
		return user
	}
	returned := func() {
		t.Helper()
		until(t, "the return", func() bool { return h.held.Load() == 0 && state() != StateUsed })
	}

	user := open()
	dev := <-h.device
	go func() { _, _ = user.Write([]byte("urb")) }()
	buf := make([]byte, 3)
	if _, err := io.ReadFull(dev, buf); err != nil || string(buf) != "urb" {
		t.Fatalf("%q %v", buf, err)
	}
	if _, code := s.Open(t.Context(), link.FormUSBIP); code != link.CodeBusy {
		t.Fatalf("second user: %q", code)
	}
	if info := m.Info(); info[0].Code != link.CodeBusy || info[1].Code != link.CodeDeviceAbsent {
		t.Fatalf("info %+v", info)
	}
	_ = user.Close()
	returned()

	// 只改名称不断开，停止共享才断开
	user = open()
	cfg.Name = "renamed"
	m.Apply([]config.USB{cfg, gone})
	if state() != StateUsed {
		t.Fatal("renaming interrupted the user")
	}
	cfg.Enabled = false
	m.Apply([]config.USB{cfg, gone})
	if _, err := user.Read(buf); err == nil {
		t.Fatal("still connected after sharing stopped")
	}
	returned()
	if _, code := s.Open(t.Context(), link.FormUSBIP); code != link.CodeDeviceStopped {
		t.Fatalf("stopped device: %q", code)
	}

	cfg.Enabled = true
	m.Apply([]config.USB{cfg})
	user = open()
	m.Apply(nil)
	if _, err := user.Read(buf); err == nil {
		t.Fatal("still connected after the device was removed")
	}
	until(t, "the return", func() bool { return h.held.Load() == 0 })
	if _, code := s.Open(t.Context(), link.FormUSBIP); code != link.CodeDeviceStopped {
		t.Fatalf("removed device: %q", code)
	}
}

func TestShareReportsFailure(t *testing.T) {
	h := &fakeHost{devices: []Device{{VID: "303a", PID: "1001", Bus: "1-1"}}, err: errors.New("driver refused"), device: make(chan net.Conn, 1)}
	m := NewManager(Options{Host: h})
	defer m.StopAll()
	m.Apply([]config.USB{{ID: "u", VID: "303a", PID: "1001", Bus: "1-1", Enabled: true}})
	s, _ := m.Get("u")
	if _, code := s.Open(t.Context(), link.FormUSBIP); code != link.CodeDeviceFailed {
		t.Fatalf("code %q", code)
	}
	if st := m.Status()[0]; st.Problem == nil || st.Problem.Detail != "driver refused" || st.State == StateUsed {
		t.Fatalf("%+v", st)
	}
	if _, code := s.Open(t.Context(), link.FormTCP); code != link.CodeUnsupported {
		t.Fatalf("wrong form: %q", code)
	}
}
