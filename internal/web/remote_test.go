package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// 经通道来的请求不需要再登录，但别的网站借控制端的浏览器发来的写请求要拒绝。
func TestRemoteSource(t *testing.T) {
	s := testServer(t)
	send := func(method, path, origin string) int {
		r := httptest.NewRequest(method, "http://127.0.0.1:7901"+path, nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.Handler(SourceRemote).ServeHTTP(w, r)
		return w.Code
	}
	if c := send("GET", "/api/session", ""); c != http.StatusOK {
		t.Errorf("GET /api/session = %d", c)
	}
	if c := send("POST", "/api/language/follow", "https://evil.example"); c != http.StatusForbidden {
		t.Errorf("跨站写请求 = %d，应为 403", c)
	}
	if c := send("GET", "/ws/events", "https://evil.example"); c != http.StatusForbidden {
		t.Errorf("跨站 WebSocket = %d，应为 403", c)
	}
}
