package access

import (
	"errors"
	"testing"
	"time"

	"rsagent/internal/link"
	"rsagent/internal/msg"
)

const (
	keyA = "nodekey:aaaaaaaa11111111aaaaaaaa11111111aaaaaaaa11111111aaaaaaaa11111111"
	keyB = "nodekey:bbbbbbbb22222222bbbbbbbb22222222bbbbbbbb22222222bbbbbbbb22222222"
)

func testStore(t *testing.T) (*store, *time.Time) {
	t.Helper()
	s, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.now = func() time.Time { return now }
	return s, &now
}

func ask(t *testing.T, s *store, key string, want link.Code) Peer {
	t.Helper()
	p, code := s.authorize(request{channel: link.ChannelTailcat, peerKey: key, name: "laptop"})
	if code != want {
		t.Fatalf("code %q, want %q", code, want)
	}
	return p
}

func pendingID(t *testing.T, s *store) string {
	t.Helper()
	_, p := s.snapshot()
	if len(p) != 1 {
		t.Fatalf("%d pending, want 1", len(p))
	}
	return p[0].ID
}

func TestApprovalIsPerKeyAndPersistent(t *testing.T) {
	s, _ := testStore(t)
	ask(t, s, keyA, link.CodePairingRequired)
	ask(t, s, keyA, link.CodePairingRequired) // 重试不会重复列出
	if _, err := s.decide(pendingID(t, s), DecideApprove); err != nil {
		t.Fatal(err)
	}
	p := ask(t, s, keyA, "")
	ask(t, s, keyB, link.CodePairingRequired)

	again, err := openStore(s.dir())
	if err != nil {
		t.Fatal(err)
	}
	ask(t, again, keyA, "")
	if err := again.remove(p.ID); err != nil {
		t.Fatal(err)
	}
	ask(t, again, keyA, link.CodePairingRequired)
}

func TestRejectCoolsDownThenAsksAgain(t *testing.T) {
	s, now := testStore(t)
	ask(t, s, keyA, link.CodePairingRequired)
	if _, err := s.decide(pendingID(t, s), DecideReject); err != nil {
		t.Fatal(err)
	}
	ask(t, s, keyA, link.CodeRejected)
	*now = now.Add(rejectCooldown + time.Second)
	ask(t, s, keyA, link.CodePairingRequired)
}

// 拉黑优先于一切：即使持有有效令牌，或新设备已设为直接放行。
func TestBlockWins(t *testing.T) {
	s, _ := testStore(t)
	_, token, err := s.newToken("spare")
	if err != nil {
		t.Fatal(err)
	}
	ask(t, s, keyA, link.CodePairingRequired)
	if _, err := s.decide(pendingID(t, s), DecideBlock); err != nil {
		t.Fatal(err)
	}
	if _, code := s.authorize(request{channel: link.ChannelTailcat, peerKey: keyA, token: token, open: true}); code != link.CodeBlocked {
		t.Fatalf("code %q", code)
	}
	if !s.isBlocked(keyA) || s.isBlocked(keyB) {
		t.Fatal("isBlocked is wrong")
	}
}

// 认证与登记之间被吊销的，复查时必须拦下。
func TestTrustedAfterChanges(t *testing.T) {
	s, _ := testStore(t)
	e, token, _ := s.newToken("patrol")
	byToken, _ := s.authorize(request{channel: link.ChannelTailcat, peerKey: keyA, token: token})
	byAddress, _ := s.authorize(request{channel: link.ChannelTailcat, peerKey: keyB, open: true})
	if !s.trusted(byToken, false) || !s.trusted(byAddress, true) {
		t.Fatal("freshly authorized peers are not trusted")
	}
	if s.trusted(byAddress, false) {
		t.Error("still trusted after open access was turned off")
	}
	if err := s.remove(e.ID); err != nil {
		t.Fatal(err)
	}
	if s.trusted(byToken, false) {
		t.Error("still trusted after the token was revoked")
	}
}

func TestPendingExpiresAndIsBounded(t *testing.T) {
	s, now := testStore(t)
	for i := range maxPending {
		ask(t, s, keyA+string(rune('a'+i)), link.CodePairingRequired)
	}
	ask(t, s, keyB, link.CodeBusy)
	_, p := s.snapshot()
	*now = now.Add(pendingTTL + time.Second)
	if _, err := s.decide(p[0].ID, DecideApprove); !errors.Is(err, msg.AccessPendingExpired()) {
		t.Fatalf("got %v", err)
	}
	ask(t, s, keyB, link.CodePairingRequired)
}

func TestNamesAreCleaned(t *testing.T) {
	s, _ := testStore(t)
	if _, _, err := s.newToken(" " + string(rune(0)) + " "); !errors.Is(err, msg.AccessTokenNameRequired()) {
		t.Fatalf("got %v", err)
	}
	// 控制字符，以及能把后面的文字倒过来显示的方向控制符
	if got := cleanName("a" + string(rune(27)) + "[31mb" + string(rune(0x202e)) + "c"); got != "a[31mbc" {
		t.Errorf("cleanName = %q", got)
	}
}

// 收紧为需批准时，先批准自己的不会被挡在外面。
func TestTrustKeepsOpenPeer(t *testing.T) {
	s, _ := testStore(t)
	p, _ := s.authorize(request{channel: link.ChannelTailcat, peerKey: keyA, name: "laptop", open: true})
	for range 2 {
		if err := s.trust(p); err != nil {
			t.Fatal(err)
		}
	}
	if e, _ := s.snapshot(); len(e) != 1 || !s.trusted(p, false) {
		t.Fatalf("entries %+v", e)
	}
	ask(t, s, keyA, "")
}

// 一个来源换着证书来，不能占满待批准的名额。
func TestPendingLimitPerSource(t *testing.T) {
	s, _ := testStore(t)
	for i := range maxPendingFrom + 1 {
		_, code := s.authorize(request{channel: link.ChannelDirect, peerKey: "tls:" + string(rune('a'+i)), source: "192.0.2.1"})
		if want := map[bool]link.Code{true: link.CodePairingRequired, false: link.CodeBusy}[i < maxPendingFrom]; code != want {
			t.Errorf("request %d: %s", i, code)
		}
	}
	if _, code := s.authorize(request{channel: link.ChannelDirect, peerKey: "tls:z", source: "192.0.2.2"}); code != link.CodePairingRequired {
		t.Errorf("another source: %s", code)
	}
}

// 同一台电脑经三个通道连来，是三条授权，互不相干。
func TestEachChannelIsAuthorizedSeparately(t *testing.T) {
	s, _ := testStore(t)
	keys := map[string]string{link.ChannelTailscale: link.TailnetKey("n1"), link.ChannelTailcat: keyA, link.ChannelDirect: "tls:aaaa"}
	for channel, key := range keys {
		q := request{channel: channel, peerKey: key, name: "laptop"}
		if _, code := s.authorize(q); code != link.CodePairingRequired {
			t.Fatalf("%s: %q", channel, code)
		}
		if _, err := s.decide(pendingID(t, s), DecideApprove); err != nil {
			t.Fatal(err)
		}
		if _, code := s.authorize(q); code != "" {
			t.Fatalf("%s after approval: %q", channel, code)
		}
	}
	if e, _ := s.snapshot(); len(e) != 3 {
		t.Fatalf("%d entries", len(e))
	}
}
