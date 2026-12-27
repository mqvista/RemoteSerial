package access

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
	"tailscale.com/tstest/integration"
	"tailscale.com/types/key"
	"tailscale.com/types/logger"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/msg"
)

// 用本机的中继跑真实的 Tailcat 隧道，不需要外网。
func (f *fixture) startTailcat(t *testing.T, region *tailcfg.DERPRegion) string {
	t.Helper()
	f.pickRegion = func(context.Context, string, tailcfg.DERPRegionID) (*tailcfg.DERPRegion, error) { return region, nil }
	f.Apply(config.Channels{Tailcat: config.TailcatChannel{Enabled: true}}, nil)
	waitUntil(t, "tailcat channel", func() bool { return f.Status().Tailcat.State == StateOnline })
	addr, err := f.TailcatAddress()
	if err != nil {
		t.Fatal(err)
	}
	return addr
}

func dialTailcat(t *testing.T, tc *tailcat.Client, h link.Hello) (net.Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c, err := tc.DialTCPPort(ctx, link.DefaultPort)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, link.Open(c, h)
}

func TestTailcatApproveUseRevokeBlock(t *testing.T) {
	region := integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1").Regions[1]
	dir := t.TempDir()
	f := newFixture(t, dir)
	addr := f.startTailcat(t, region)
	tc := &tailcat.Client{Server: tailcat.Addr(addr), Key: key.NewNode(), Logf: logger.Discard}
	defer tc.Close()

	// 陌生的控制端：拒绝并列入待批准
	_, err := dialTailcat(t, tc, serialHello)
	wantCode(t, err, link.CodePairingRequired)
	if f.dev.served.Load() != 0 {
		t.Fatal("an unapproved peer reached the serial port")
	}
	st := f.Status()
	if len(st.Pending) != 1 || st.Pending[0].Key != link.ShortKey(tc.PublicKey().String()) || st.Pending[0].Name != "laptop" {
		t.Fatalf("pending: %+v", st.Pending)
	}

	// 批准后可以用串口与管理界面
	if err := f.Decide(st.Pending[0].ID, DecideApprove); err != nil {
		t.Fatal(err)
	}
	c, err := dialTailcat(t, tc, serialHello)
	if err != nil {
		t.Fatal(err)
	}
	wantEcho(t, c)
	w, err := dialTailcat(t, tc, link.Hello{Target: link.TargetWeb})
	if err != nil {
		t.Fatal(err)
	}
	wantAdmin(t, w)

	// 吊销立即断开，再来又要批准
	if err := f.Revoke(f.Status().Grants[0].ID); err != nil {
		t.Fatal(err)
	}
	wantClosed(t, c)
	_, err = dialTailcat(t, tc, serialHello)
	wantCode(t, err, link.CodePairingRequired)

	// 拉黑后不能再用
	if err := f.Decide(f.Status().Pending[0].ID, DecideBlock); err != nil {
		t.Fatal(err)
	}
	_, err = dialTailcat(t, tc, serialHello)
	if err == nil {
		t.Fatal("a blocked peer got in")
	}
	if e := (*link.Error)(nil); errors.As(err, &e) && e.Code != link.CodeBlocked {
		t.Fatalf("code %s", e.Code)
	}

	// 重启后地址不变，重置后旧地址失效
	f.Close()
	g := newFixture(t, dir)
	if got := g.startTailcat(t, region); got != addr {
		t.Error("address changed after a restart")
	}
	if err := g.ResetTailcat(); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "tailcat channel", func() bool { return g.Status().Tailcat.State == StateOnline })
	if got, _ := g.TailcatAddress(); got == addr {
		t.Error("address unchanged after a reset")
	}
}

// 没有网络时报告错误并保持重试，能随时关闭。
func TestTailcatStartFailure(t *testing.T) {
	f := newFixture(t, t.TempDir())
	f.pickRegion = func(context.Context, string, tailcfg.DERPRegionID) (*tailcfg.DERPRegion, error) {
		return nil, errors.New("no network")
	}
	f.Apply(config.Channels{Tailcat: config.TailcatChannel{Enabled: true}}, nil)
	waitUntil(t, "error state", func() bool { return f.Status().Tailcat.State == StateError })
	if d := f.Status().Tailcat.Detail; d != "no network" {
		t.Errorf("detail %q", d)
	}
	if _, err := f.TailcatAddress(); !errors.Is(err, msg.AccessChannelNotOnline()) {
		t.Errorf("got %v", err)
	}
	begin := time.Now()
	f.Apply(config.Channels{}, nil)
	if time.Since(begin) > time.Second || f.Status().Tailcat.State != StateOff {
		t.Error("could not be turned off while retrying")
	}
}
