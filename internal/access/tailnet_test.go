package access

import (
	"net"
	"testing"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/tsnode"
)

func TestListed(t *testing.T) {
	user := &tsnode.Identity{LoginName: "alice@example.com", Node: "alice-mac.tail123.ts.net"}
	router := &tsnode.Identity{LoginName: "tagged-devices", Node: "mq-router.tail859833.ts.net", Tags: []string{"tag:mqvista", "tag:router"}}
	for _, tc := range []struct {
		name    string
		allowed []string
		id      *tsnode.Identity
		want    bool
	}{
		{"empty list", nil, router, false},
		{"login match case-insensitive", []string{"ALICE@example.com"}, user, true},
		{"login mismatch", []string{"bob@example.com"}, user, false},
		{"tag match", []string{"tag:mqvista"}, router, true},
		{"tag match case-insensitive", []string{"TAG:ROUTER"}, router, true},
		{"tag mismatch", []string{"tag:serial-agent"}, router, false},
		{"fqdn node match", []string{"mq-router.tail859833.ts.net"}, router, true},
		{"fqdn trailing dot match", []string{"mq-router.tail859833.ts.net."}, router, true},
		{"short node match", []string{"mq-router"}, router, true},
		{"node mismatch", []string{"other-router"}, router, false},
		{"tagged-devices", []string{"tagged-devices"}, router, true},
		{"unknown identity", []string{"alice@example.com"}, nil, false},
		{"all devices", []string{"*"}, router, true},
		{"all devices, unknown identity", []string{"*"}, nil, false},
	} {
		if got := listed(tc.allowed, tc.id); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

func tailnet(open bool) config.Channels {
	return config.Channels{Open: open, Tailscale: config.TailscaleChannel{Enabled: true}}
}

var laptop = &tsnode.Identity{ID: "n1", Node: "laptop.example.ts.net", Tags: []string{"tag:ops"}}

func (f *fixture) raw(t *testing.T, want link.Code) (net.Conn, net.Conn) {
	t.Helper()
	near, far := net.Pipe()
	t.Cleanup(func() { _ = near.Close(); _ = far.Close() })
	c, code := f.Raw(near, laptop, "b1")
	if code != want {
		t.Fatalf("code %q, want %q", code, want)
	}
	return c, far
}

// 串口端口与管理界面同样要批准；改名不影响已有的批准。
func TestTailnetNeedsApproval(t *testing.T) {
	f := newFixture(t, t.TempDir())
	f.raw(t, link.CodeRejected) // 没有打开连入
	f.Apply(tailnet(false), nil)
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

// 收紧设置、清单移除、关闭通道，都立即断开不再被允许的连接。
func TestTailnetSettingsApplyAtOnce(t *testing.T) {
	var listening []bool
	f := newFixture(t, t.TempDir())
	f.o.OnTailnet = func(on bool) { listening = append(listening, on) }
	f.Apply(tailnet(true), nil)
	c, _ := f.raw(t, "")
	f.Apply(tailnet(false), []string{"tag:ops"})
	if n := len(f.Status().Sessions); n != 1 {
		t.Fatalf("a listed device was disconnected: %d sessions", n)
	}
	f.Apply(tailnet(false), nil)
	wantClosed(t, c)
	f.Apply(tailnet(true), nil)
	c, _ = f.raw(t, "")
	f.Apply(config.Channels{}, nil)
	wantClosed(t, c)
	if len(listening) != 5 || !listening[3] || listening[4] {
		t.Errorf("listening %v", listening)
	}
}
