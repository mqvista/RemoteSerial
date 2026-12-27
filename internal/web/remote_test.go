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

// 使用者在浏览器里打开的任何网页都能访问 127.0.0.1，本机来源又不需要登录。
func TestLocalRefusesOtherSites(t *testing.T) {
	s := testServer(t)
	send := func(method, url string, hdr ...string) int {
		r := httptest.NewRequest(method, url, nil)
		r.RemoteAddr = "127.0.0.1:50000"
		for i := 0; i < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		s.Handler(SourceLocal).ServeHTTP(w, r)
		return w.Code
	}
	const logout = "http://127.0.0.1:7890/api/session/logout"
	for name, c := range map[string]struct {
		got, want int
	}{
		"自己的页面":           {send("POST", logout, "Origin", "http://127.0.0.1:7890", "Sec-Fetch-Site", "same-origin"), 200},
		"命令行":             {send("POST", logout), 200},
		"localhost":       {send("GET", "http://localhost:7890/api/session"), 200},
		"别的网站":            {send("POST", logout, "Origin", "https://evil.example", "Sec-Fetch-Site", "cross-site"), 403},
		"只带 Origin":       {send("POST", logout, "Origin", "https://evil.example"), 403},
		"同一台电脑的其他端口":      {send("POST", logout, "Origin", "http://127.0.0.1:3000", "Sec-Fetch-Site", "same-site"), 403},
		"WebSocket":       {send("GET", "http://127.0.0.1:7890/ws/events", "Origin", "https://evil.example"), 403},
		"域名解析到 127.0.0.1": {send("GET", "http://evil.example:7890/api/status", "Sec-Fetch-Site", "same-origin"), 403},
	} {
		if c.got != c.want {
			t.Errorf("%s: %d，应为 %d", name, c.got, c.want)
		}
	}
}
