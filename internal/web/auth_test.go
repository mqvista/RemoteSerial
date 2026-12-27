package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rsagent/internal/access"
	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/tsnode"
)

// 收紧允许清单的人不会把自己挡在外面：不在新清单中时，先单独批准这台设备。
func TestSettingsAntiLockout(t *testing.T) {
	cfg := config.Default()
	srv := New(Deps{
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config: cfg,
		Paths:  config.Paths{ConfigFile: filepath.Join(t.TempDir(), "config.json")},
	})

	cfg.Channels.Tailscale.Enabled = true
	cfg.Access.AllowedLogins = []string{config.AllTailnet}
	h, err := access.New(access.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Apply(cfg.Channels, cfg.Access.AllowedLogins)
	srv.SetAccess(h)
	me := &tsnode.Identity{ID: "n1", LoginName: "tagged-devices", Node: "mq-router.tail859833.ts.net", Tags: []string{"tag:mqvista"}}
	peer, code := h.CheckTailnet(me)
	if code != "" {
		t.Fatal(code)
	}
	send := func(allowed []string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"allowedLogins": allowed})
		req := httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewReader(body))
		ctx := context.WithValue(req.Context(), sourceKey, SourceTailnet)
		ctx = context.WithValue(ctx, peerKey, peer)
		rec := httptest.NewRecorder()
		srv.handleSettingsPut(rec, req.WithContext(ctx))
		return rec
	}

	for _, tc := range []struct {
		allowed []string
		grants  int
	}{
		{[]string{"tag:mqvista"}, 0},
		{[]string{"mq-router"}, 0},
		{[]string{"someone-else@example.com"}, 1},
		{nil, 1},
	} {
		if rec := send(tc.allowed); rec.Code != http.StatusOK {
			t.Fatalf("%v: %d %s", tc.allowed, rec.Code, rec.Body.String())
		}
		if n := len(h.Status().Grants); n != tc.grants {
			t.Fatalf("%v: %d grants, want %d", tc.allowed, n, tc.grants)
		}
		if _, code := h.CheckTailnet(me); code != "" {
			t.Fatalf("%v: locked out: %s", tc.allowed, code)
		}
	}
	if _, code := h.CheckTailnet(&tsnode.Identity{ID: "n2", Node: "other"}); code == "" {
		t.Fatal("others are still let in")
	}
}

// 没有批准的浏览器看到等待的页面，程序得到错误代码；批准后同一台设备直接进得来，连接也登记了。
func TestTailnetVisitorWaitsForApproval(t *testing.T) {
	srv := testServer(t)
	h, err := access.New(access.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Apply(config.Channels{Tailscale: config.TailscaleChannel{Enabled: true}}, nil)
	srv.SetAccess(h)
	near, far := net.Pipe()
	defer far.Close()
	conn := &trackedConn{Conn: near}
	visit := func(accept string) (*httptest.ResponseRecorder, bool) {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Accept", accept)
		w := httptest.NewRecorder()
		_, ok := srv.admitTailnet(w, r.WithContext(context.WithValue(r.Context(), connKey, conn)), &tsnode.Identity{ID: "n1", Node: "phone"})
		return w, ok
	}
	if w, ok := visit("text/html"); ok || w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "refresh") {
		t.Fatalf("browser: %v %d %s", ok, w.Code, w.Body)
	}
	if w, ok := visit("application/json"); ok || !strings.Contains(w.Body.String(), "link.PAIRING_REQUIRED") {
		t.Fatalf("program: %v %s", ok, w.Body)
	}
	if err := h.Decide(h.Status().Pending[0].ID, access.DecideApprove); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if w, ok := visit("text/html"); !ok {
			t.Fatalf("after approval: %d %s", w.Code, w.Body)
		}
	}
	s := h.Status().Sessions
	if len(s) != 1 || s[0].Target != link.TargetWeb || s[0].Name != "phone" {
		t.Fatalf("sessions %+v", s)
	}
	if err := h.Disconnect(s[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := far.Read(make([]byte, 1)); err == nil {
		t.Error("the connection is still open")
	}
	if len(h.Status().Sessions) != 0 {
		t.Error("the connection is still listed")
	}
}

func TestHandleNetworkProbeValidation(t *testing.T) {
	srv := New(Deps{
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config: config.Default(),
	})

	for _, bad := range []string{"", "192.168.0.1", ":80", "192.168.0.1:0", "192.168.0.1:70000", "192.168.0.1:abc"} {
		body, _ := json.Marshal(map[string]any{"target": bad})
		req := httptest.NewRequest(http.MethodPost, "/api/network/probe", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		srv.handleNetworkProbe(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("probe(%q): got HTTP %d, want 400", bad, rec.Code)
		}
	}
}

func TestSessionsGCFailsMap(t *testing.T) {
	s := newSessions()
	old := time.Now().Add(-2 * time.Minute)
	s.fails["10.0.0.1"] = []time.Time{old}
	s.fails["10.0.0.2"] = []time.Time{time.Now()}

	s.gc(time.Now())
	if _, exists := s.fails["10.0.0.1"]; exists {
		t.Fatal("expired IP entry was not deleted from fails map")
	}
	if len(s.fails["10.0.0.2"]) != 1 {
		t.Fatalf("active IP entry should remain, got %v", s.fails["10.0.0.2"])
	}
}
