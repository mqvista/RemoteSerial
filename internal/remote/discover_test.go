package remote

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/tsnode"
)

// 只列出答复本协议的设备；询问不留下待批准的记录。
func TestDiscover(t *testing.T) {
	h := newHost(t)
	h.Apply(config.Channels{Tailscale: config.TailscaleChannel{Enabled: true}})
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if c, err := link.AcceptUpgrade(w); err == nil {
			h.ServeTailnet(c, &tsnode.Identity{ID: "n1", Node: "asker"})
		}
	}))
	defer agent.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hello") }))
	defer other.Close()
	var mu sync.Mutex
	servers := map[string]string{"100.64.0.1:7890": agent.Listener.Addr().String(), "100.64.0.2:80": other.Listener.Addr().String()}
	m, err := New(Options{Dir: t.TempDir(), DialTailnet: func(ctx context.Context, network, addr string) (net.Conn, error) {
		mu.Lock()
		to, ok := servers[addr]
		mu.Unlock()
		if !ok {
			return nil, io.ErrUnexpectedEOF
		}
		return (&net.Dialer{}).DialContext(ctx, network, to)
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ips := []string{"100.64.0.1", "100.64.0.2", "100.64.0.3"}
	found, searching := m.Discover(ips, false)
	if len(found) != 0 || !searching {
		t.Fatalf("before the answers: %v %v", found, searching)
	}
	for end := time.Now().Add(5 * time.Second); searching && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		found, searching = m.Discover(ips, false)
	}
	if searching || len(found) != 1 || found["100.64.0.1"] != 7890 {
		t.Fatalf("found %v, searching %v", found, searching)
	}
	// 之后才启动的，重新搜索就能看到，不必等旧结果过期
	mu.Lock()
	servers["100.64.0.3:80"] = agent.Listener.Addr().String()
	mu.Unlock()
	if found, searching = m.Discover(ips, false); searching || len(found) != 1 {
		t.Fatalf("asked again too early: %v %v", found, searching)
	}
	if found, searching = m.Discover(ips, true); !searching || len(found) != 1 {
		t.Fatalf("searching again: %v %v", found, searching)
	}
	for end := time.Now().Add(5 * time.Second); searching && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		found, searching = m.Discover(ips, false)
	}
	if searching || len(found) != 2 {
		t.Fatalf("after searching again: %v %v", found, searching)
	}
	if p := h.Status().Pending; len(p) != 0 {
		t.Fatalf("asking left a request: %+v", p)
	}
	id, err := m.Add("", "ts://Site.example.ts.net:7890", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.SavedTailnet("site.example.ts.net", "site", "100.64.0.1"); got != id {
		t.Fatalf("saved %q, want %q", got, id)
	}
	if got := m.SavedTailnet("other"); got != "" {
		t.Fatalf("saved %q", got)
	}
}
