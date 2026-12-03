package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/tsnode"
)

func TestIdentityAllowed(t *testing.T) {
	user := &tsnode.Identity{
		LoginName: "alice@example.com",
		Node:      "alice-mac.tail123.ts.net",
	}
	router := &tsnode.Identity{
		LoginName: "tagged-devices",
		Node:      "mq-router.tail859833.ts.net",
		Tags:      []string{"tag:mqvista", "tag:router"},
	}

	cases := []struct {
		name    string
		allowed []string
		id      *tsnode.Identity
		want    bool
	}{
		{"empty allows all", nil, router, true},
		{"login match case-insensitive", []string{"ALICE@example.com"}, user, true},
		{"login mismatch", []string{"bob@example.com"}, user, false},
		{"tag match", []string{"tag:mqvista"}, router, true},
		{"tag match case-insensitive", []string{"TAG:ROUTER"}, router, true},
		{"tag mismatch", []string{"tag:serial-agent"}, router, false},
		{"fqdn node match", []string{"mq-router.tail859833.ts.net"}, router, true},
		{"fqdn trailing dot match", []string{"mq-router.tail859833.ts.net."}, router, true},
		{"short node match", []string{"mq-router"}, router, true},
		{"node mismatch", []string{"other-router"}, router, false},
		{"legacy tagged-devices still works", []string{"tagged-devices"}, router, true},
		{"nil identity denied when allowlist non-empty", []string{"alice@example.com"}, nil, false},
	}
	for _, tc := range cases {
		if got := identityAllowed(tc.allowed, tc.id); got != tc.want {
			t.Errorf("%s: identityAllowed(%v, %+v) = %v, want %v", tc.name, tc.allowed, tc.id, got, tc.want)
		}
	}
}

func TestSettingsAntiLockout(t *testing.T) {
	cfg := config.Default()
	srv := New(Deps{
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config: cfg,
		Paths:  config.Paths{ConfigFile: filepath.Join(t.TempDir(), "config.json")},
	})

	caller := &tsnode.Identity{
		LoginName: "tagged-devices",
		Node:      "mq-router.tail859833.ts.net",
		Tags:      []string{"tag:mqvista"},
	}
	send := func(allowed []string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"allowedLogins": allowed})
		req := httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewReader(body))
		ctx := context.WithValue(req.Context(), sourceKey, SourceTailnet)
		ctx = context.WithValue(ctx, identityKey, caller)
		rec := httptest.NewRecorder()
		srv.handleSettingsPut(rec, req.WithContext(ctx))
		return rec
	}

	// 把自己排除在外：应被拒绝，配置保持不变
	if rec := send([]string{"someone-else@example.com"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("lockout update should return 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(cfg.Snapshot().Access.AllowedLogins) != 0 {
		t.Fatalf("config should remain unchanged after rejected update")
	}

	// 用 tag 或节点名包含自己：应成功保存
	if rec := send([]string{"tag:mqvista"}); rec.Code != http.StatusOK {
		t.Fatalf("tag allowlist should return 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := send([]string{"mq-router"}); rec.Code != http.StatusOK {
		t.Fatalf("short node allowlist should return 200, got %d: %s", rec.Code, rec.Body.String())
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
