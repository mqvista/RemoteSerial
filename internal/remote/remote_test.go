package remote

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"tailscale.com/tstest/integration"
	"tailscale.com/types/logger"

	"rsagent/internal/access"
	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/msg"
	"rsagent/internal/tsnode"
)

func newManager(t *testing.T, dir string, dial func(context.Context, string, string) (net.Conn, error)) *Manager {
	t.Helper()
	m, err := New(Options{Dir: dir, Name: "laptop", DialTailnet: dial})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func waitUntil(t *testing.T, m *Manager, what string, cond func(Status) bool) {
	t.Helper()
	for end := time.Now().Add(40 * time.Second); !cond(m.Status()[0]); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			s := m.Status()[0]
			t.Fatalf("timed out waiting for %s: state %s, problem %+v", what, s.State, s.Problem)
		}
	}
}

func inState(state, code string) func(Status) bool {
	return func(s Status) bool {
		return s.State == state && (code == "" || s.Problem != nil && s.Problem.Code == code)
	}
}

func newHost(t *testing.T) *access.Host {
	t.Helper()
	h, err := access.New(access.Options{
		Dir:    t.TempDir(),
		Info:   func() link.Info { return link.Info{Name: "site", Devices: []link.Device{}} },
		Serial: func(string) (access.Device, bool) { return nil, false },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

// 证书不符时停下，令牌绝不能发给它。
func TestWrongCertificateNeverSeesToken(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	srv.StartTLS() // 只借用它的证书
	cert := srv.TLS.Certificates[0]
	srv.Close()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan int, 10)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			n, _ := c.Read(make([]byte, 100))
			got <- n
			_ = c.Close()
		}
	}()
	m := newManager(t, t.TempDir(), nil)
	if _, err := m.Add("", "direct://"+ln.Addr().String()+"?fp="+strings.Repeat("ab", 32), "rst_secret"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, m, "the refusal", inState(StateRefused, msg.RemoteFingerprintMismatch().Code))
	if n := <-got; n != 0 {
		t.Fatalf("%d bytes reached the impostor", n)
	}
}

// 陌生的控制端经 Tailcat 接入：等待批准，批准后自动连上，不需要使用者再操作。
func TestTailcatConnectsAfterApproval(t *testing.T) {
	old := pairingRetry
	pairingRetry = 200 * time.Millisecond
	t.Cleanup(func() { pairingRetry = old }) // 在 Manager 关闭之后
	dm := integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")
	maps := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(dm) }))
	defer maps.Close()
	h := newHost(t)
	h.Apply(config.Channels{Tailcat: config.TailcatChannel{Enabled: true, DERPMapURL: maps.URL}}, nil)
	var addr string
	for end := time.Now().Add(40 * time.Second); addr == ""; time.Sleep(20 * time.Millisecond) {
		addr, _ = h.TailcatAddress()
		if time.Now().After(end) {
			t.Fatalf("tailcat channel: %+v", h.Status().Tailcat)
		}
	}
	m := newManager(t, t.TempDir(), nil)
	if _, err := m.Add("", addr, ""); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, m, "the pairing state", inState(StatePairing, "link."+string(link.CodePairingRequired)))
	p := h.Status().Pending
	if len(p) != 1 || p[0].Key != m.PublicKey() || p[0].Name != "laptop" {
		t.Fatalf("pending %+v, want key %s", p, m.PublicKey())
	}
	if err := h.Decide(p[0].ID, access.DecideApprove); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, m, "the connection", func(s Status) bool { return s.State == StateOnline && s.Name == "site" && s.Path != (Path{}) })
}

// 经 Tailscale：升级后身份来自节点名；对方拒绝时停下，对方版本太旧时继续重试。
func TestTailnetChannel(t *testing.T) {
	h := newHost(t)
	h.Apply(config.Channels{Open: true, Tailscale: config.TailscaleChannel{Enabled: true}}, nil)
	var status atomic.Int32
	status.Store(http.StatusForbidden)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := int(status.Load()); code != 0 {
			http.Error(w, "", code)
			return
		}
		if c, err := link.AcceptUpgrade(w); err == nil {
			h.ServeTailnet(c, &tsnode.Identity{ID: "n1", Node: "laptop.example.ts.net"})
		}
	}))
	defer srv.Close()
	dialed := make(chan string, 100)
	m := newManager(t, t.TempDir(), func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed <- addr
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	})
	id, err := m.Add("", "ts://plant-3", "")
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, m, "the refusal", inState(StateRefused, msg.RemoteTailnetDenied().Code))
	if a := <-dialed; a != "plant-3:80" {
		t.Errorf("dialed %s", a)
	}
	status.Store(http.StatusNotFound)
	_ = m.Retry(id)
	waitUntil(t, m, "the unsupported state", inState(StateOffline, msg.RemoteUnsupported().Code))
	status.Store(0)
	_ = m.Retry(id)
	waitUntil(t, m, "the connection", inState(StateOnline, ""))
	if s := h.Status().Sessions; len(s) != 1 || s[0].Channel != link.ChannelTailscale || s[0].Name != "laptop.example.ts.net" {
		t.Fatalf("sessions %+v", s)
	}
	if err := h.Disconnect("ts:n1"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, m, "the disconnection", inState(StateRefused, "link."+string(link.CodeRejected)))
}

func TestEditing(t *testing.T) {
	dir := t.TempDir()
	m := newManager(t, dir, nil)
	fp := "?fp=" + strings.Repeat("ab", 32)
	a, err := m.Add("a", "direct://127.0.0.1:1"+fp, "rst_secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Add("again", "direct://127.0.0.1:1"+fp, ""); !errors.Is(err, msg.RemoteExists()) {
		t.Errorf("duplicate: %v", err)
	}
	b, err := m.Add("b", "direct://127.0.0.1:2"+fp, "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "remotes.dat"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" && bytes.Contains(data, []byte("rst_secret")) {
		t.Error("the token is saved in plain text")
	}

	// 两个设备不能用同一个本机端口；自动分配的端口避开已分配的
	f := Forward{Target: link.TargetSerial, Device: "b1", Form: link.FormRaw, Enabled: true}
	p1, err := m.SetForward(a, f)
	if err != nil || p1 == 0 {
		t.Fatal(p1, err)
	}
	p2, err := m.SetForward(b, f)
	if err != nil || p2 == p1 {
		t.Fatal(p2, err)
	}
	f.Port = p1
	if _, err := m.SetForward(b, f); !errors.Is(err, msg.RemotePortTaken(p1)) {
		t.Errorf("shared port: %v", err)
	}
	if m.Status()[1].Forwards[0].Port != p2 {
		t.Error("a refused change was kept")
	}
	if _, err := m.SetForward(a, Forward{Target: "usb", Device: "1"}); !errors.Is(err, msg.RemoteBadForward()) {
		t.Errorf("unknown target: %v", err)
	}

	// 只改名称时保留地址与令牌；换地址时不把旧令牌带过去
	if err := m.Update(a, new("renamed"), "", ""); err != nil {
		t.Fatal(err)
	}
	if s := m.Status()[0]; s.Name != "renamed" || !s.HasToken {
		t.Errorf("%+v", s)
	}
	if err := m.Update(a, nil, "direct://127.0.0.1:3"+fp, ""); err != nil {
		t.Fatal(err)
	}
	if m.Status()[0].HasToken {
		t.Error("the old token moved to a new address")
	}
	if err := m.Remove(a); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(a); !errors.Is(err, msg.RemoteNotFound()) {
		t.Errorf("got %v", err)
	}
}
