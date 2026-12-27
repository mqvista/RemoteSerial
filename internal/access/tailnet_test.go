package access

import (
	"net"
	"testing"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/tsnode"
)

func tailnet(open bool) config.Channels {
	return config.Channels{Open: open, Tailscale: config.TailscaleChannel{Enabled: true}}
}

var laptop = &tsnode.Identity{ID: "n1", Node: "laptop.example.ts.net", Tags: []string{"tag:ops"}}

func (f *fixture) raw(t *testing.T, want link.Code) (net.Conn, net.Conn) {
	t.Helper()
	near, far := net.Pipe()
	t.Cleanup(func() { _ = near.Close(); _ = far.Close() })
	c, code := f.Raw(near, laptop, link.TargetSerial, "b1")
	if code != want {
		t.Fatalf("code %q, want %q", code, want)
	}
	return c, far
}

// 串口端口与管理界面同样要批准；改名不影响已有的批准。
func TestTailnetNeedsApproval(t *testing.T) {
	f := newFixture(t, t.TempDir())
	f.raw(t, link.CodeRejected) // 没有打开连入
	f.Apply(tailnet(false))
	f.raw(t, link.CodePairingRequired)
	if _, code := f.CheckTailnet(laptop); code != link.CodePairingRequired {
		t.Fatalf("admin page: %q", code)
	}
	p := f.Status().Pending
	if len(p) != 1 || p[0].Name != laptop.Node || p[0].Channel != link.ChannelTailscale || p[0].Key != "" {
		t.Fatalf("pending %+v", p)
	}
	if err := f.Decide(p[0].ID, DecideApprove); err != nil {
		t.Fatal(err)
	}
	c, _ := f.raw(t, "")
	renamed := *laptop
	renamed.Node = "renamed.example.ts.net"
	peer, code := f.CheckTailnet(&renamed)
	if code != "" {
		t.Fatalf("after renaming: %q", code)
	}
	web, _ := net.Pipe()
	if f.Track(web, peer) == nil {
		t.Fatal("the admin connection was refused")
	}
	if s := f.Status().Sessions; len(s) != 2 {
		t.Fatalf("sessions %+v", s)
	}
	if err := f.Revoke(f.Status().Grants[0].ID); err != nil {
		t.Fatal(err)
	}
	wantClosed(t, c)
	wantClosed(t, web)
	f.raw(t, link.CodePairingRequired)
}

// 转发端口与串口端口一样要授权；同一台设备的多条连接合成一行，断开时全部断开。
func TestTailnetForwardNeedsApproval(t *testing.T) {
	f := newFixture(t, t.TempDir())
	f.Apply(tailnet(false))
	raw := func() (net.Conn, link.Code) {
		near, far := net.Pipe()
		t.Cleanup(func() { _ = near.Close(); _ = far.Close() })
		return f.Raw(near, laptop, link.TargetForward, "f1")
	}
	if _, code := raw(); code != link.CodePairingRequired {
		t.Fatalf("code %q", code)
	}
	if err := f.Decide(f.Status().Pending[0].ID, DecideApprove); err != nil {
		t.Fatal(err)
	}
	c1, _ := raw()
	c2, _ := raw()
	f.raw(t, "")
	s := f.Status().Sessions
	count := map[string]int{}
	for _, x := range s {
		count[x.Target] = x.Count
	}
	if len(s) != 2 || count[link.TargetForward] != 2 || count[link.TargetSerial] != 0 {
		t.Fatalf("sessions %+v", s)
	}
	if err := f.Disconnect(s[0].ID); err != nil {
		t.Fatal(err)
	}
	wantClosed(t, c1)
	wantClosed(t, c2)
}

// 收紧设置、关闭通道，都立即断开不再被允许的连接。
func TestTailnetSettingsApplyAtOnce(t *testing.T) {
	var listening []bool
	f := newFixture(t, t.TempDir())
	f.o.OnTailnet = func(on bool) { listening = append(listening, on) }
	f.Apply(tailnet(true))
	c, _ := f.raw(t, "")
	f.Apply(tailnet(false))
	wantClosed(t, c)
	f.Apply(tailnet(true))
	c, _ = f.raw(t, "")
	f.Apply(config.Channels{})
	wantClosed(t, c)
	if len(listening) != 4 || !listening[2] || listening[3] {
		t.Errorf("listening %v", listening)
	}
}

// 单次授权在设备全部断开后失效，不写入名单文件；同一台设备经另一个通道连来，要另外授权。
func TestAuthorizeOnce(t *testing.T) {
	dir := t.TempDir()
	f := newFixture(t, dir)
	f.Apply(tailnet(false))
	now := time.Now()
	f.store.now = func() time.Time { return now }
	f.raw(t, link.CodePairingRequired)
	if err := f.Decide(f.Status().Pending[0].ID, DecideOnce); err != nil {
		t.Fatal(err)
	}
	c, _ := f.raw(t, "")
	c2, _ := f.raw(t, "")
	if g := f.Status().Grants; len(g) != 1 || !g[0].Once {
		t.Fatalf("grants %+v", g)
	}
	now = now.Add(time.Hour) // 连着的时候一直有效
	_ = c.Close()
	now = now.Add(time.Hour) // 还有另一条
	c, _ = f.raw(t, "")
	again, err := openStore(dir)
	if err != nil || len(again.entries) != 0 {
		t.Fatalf("written to disk: %+v %v", again.entries, err)
	}
	_ = c.Close()
	_ = c2.Close()
	c, _ = f.raw(t, "") // 刚断开就重连，仍算同一次
	_ = c.Close()
	now = now.Add(onceGrace + time.Second)
	if g := f.Status().Grants; len(g) != 0 {
		t.Fatalf("still listed: %+v", g)
	}
	f.raw(t, link.CodePairingRequired)
}

// 手动断开的单次授权立即结束。
func TestDisconnectEndsOnce(t *testing.T) {
	f := newFixture(t, t.TempDir())
	f.Apply(tailnet(false))
	f.raw(t, link.CodePairingRequired)
	if err := f.Decide(f.Status().Pending[0].ID, DecideOnce); err != nil {
		t.Fatal(err)
	}
	c, _ := f.raw(t, "")
	if err := f.Disconnect(f.Status().Sessions[0].ID); err != nil {
		t.Fatal(err)
	}
	wantClosed(t, c)
	if g := f.Status().Grants; len(g) != 0 {
		t.Fatalf("still authorized: %+v", g)
	}
}
