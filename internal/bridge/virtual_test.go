package bridge

import (
	"context"
	"io"
	"testing"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/rfc2217"
	"rsagent/internal/vserial"
)

// fakeVirtual 代替系统里的虚拟串口，交出接入桥接用的参数。
func fakeVirtual(t *testing.T) chan vserial.Options {
	t.Helper()
	if !vserial.Supported() {
		t.Skip("no virtual serial ports on this system")
	}
	started := make(chan vserial.Options, 4)
	old := runVirtual
	runVirtual = func(ctx context.Context, o vserial.Options, report func(string, error)) {
		report("COM42", nil)
		started <- o
		<-ctx.Done()
	}
	t.Cleanup(func() { runVirtual = old })
	return started
}

// 打开虚拟串口就成为网络串口的使用者：数据、参数与控制线都到对方，占用规则有效，监看照常。
func TestVirtualPortUsesNetworkSerial(t *testing.T) {
	started := fakeVirtual(t)
	s := newNetServer(t, false)
	m, b := netManager(t, config.NetScheme+s.addr, func(c *config.Bridge) { c.Virtual, c.ClientPolicy = true, "reject" })
	o := <-started
	waitFor(t, "the connection", func() bool { return b.Status().DeviceOpen })
	if st := m.Status()[0]; st.VirtualPort != "COM42" || st.VirtualProblem != nil {
		t.Fatalf("status %+v", st)
	}
	rd := b.Follow("")
	defer rd.Close()

	modem := make(chan rfc2217.ModemStatus, 8)
	r, err := o.Open(context.Background(), func(ms rfc2217.ModemStatus) { modem <- ms })
	if err != nil {
		t.Fatal(err)
	}
	if st := b.Status(); st.Client != "COM42" || st.ClientKind != kindLocal {
		t.Errorf("shown as %q, %q", st.Client, st.ClientKind)
	}
	if _, err := o.Open(context.Background(), nil); err == nil {
		t.Error("a second user got in although the port refuses them")
	}
	want := rfc2217.Mode{Baud: 921600, DataBits: 8, Parity: 'E', StopBits: 1}
	if err := r.SetMode(want); err != nil {
		t.Fatal(err)
	}
	if err := r.SetLines(false, true); err != nil {
		t.Fatal(err)
	}
	echo(t, r, r, "through\xffthe COM port")
	if s.GetMode() != want || s.DTR() || !s.RTS() {
		t.Errorf("the far side has %v, dtr %v, rts %v", s.GetMode(), s.DTR(), s.RTS())
	}
	select {
	case ms := <-modem:
		if !ms.DSR {
			t.Errorf("input lines %+v", ms)
		}
	case <-time.After(5 * time.Second):
		t.Error("the input lines were not reported")
	}
	if len(rd.Next(1<<20)) == 0 {
		t.Error("nothing to watch")
	}
	_ = r.Close()
	waitFor(t, "the user to leave", func() bool { return !b.hasClient() })
}

// 改设置时虚拟串口留着；停用、关掉开关时移除。
func TestVirtualPortFollowsSettings(t *testing.T) {
	started := fakeVirtual(t)
	s := newNetServer(t, false)
	m, b := netManager(t, config.NetScheme+s.addr, func(c *config.Bridge) { c.Virtual = true })
	o := <-started
	c := b.cfg
	c.Baud = 19200
	m.Apply([]config.Bridge{c})
	b, _ = m.Get("n1")
	waitFor(t, "the connection", func() bool { return b.Status().DeviceOpen })
	r, err := o.Open(context.Background(), nil) // 接到的是新的桥接
	if err != nil {
		t.Fatal(err)
	}
	echo(t, r, r, "still here")
	port := func() string { return m.Status()[0].VirtualPort }
	if len(started) != 0 || port() != "COM42" {
		t.Error("the virtual port was replaced")
	}
	_ = m.SetEnabled("n1", false)
	if port() != "" {
		t.Error("the virtual port stays after disabling")
	}
	if _, err := io.ReadAll(r); err != nil && err != io.EOF {
		t.Logf("the program sees %v", err)
	}
	_ = m.SetEnabled("n1", true)
	<-started
	c.Virtual = false
	m.Apply([]config.Bridge{c})
	if port() != "" {
		t.Error("the virtual port stays after turning it off")
	}
}
