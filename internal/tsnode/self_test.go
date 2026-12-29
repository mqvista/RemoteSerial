package tsnode

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
)

// 归属在管理后台改了之后，节点状态不变，界面也要跟着更新；读取自身信息不能清掉正在显示的问题。
func TestOwnerChangeWithoutStateChange(t *testing.T) {
	old := selfInterval
	selfInterval = 20 * time.Millisecond
	t.Cleanup(func() { selfInterval = old })

	var owner atomic.Value
	owner.Store("first@example.com")
	mux := http.NewServeMux()
	mux.HandleFunc("/localapi/v0/status", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(ipnstate.Status{
			BackendState: ipn.Running.String(),
			Self:         &ipnstate.PeerStatus{UserID: 7, DNSName: "site.example.ts.net."},
			User:         map[tailcfg.UserID]tailcfg.UserProfile{7: {ID: 7, LoginName: owner.Load().(string)}},
		})
	})
	mux.HandleFunc("/localapi/v0/watch-ipn-bus", func(w http.ResponseWriter, r *http.Request) {
		st := ipn.Running
		_ = json.NewEncoder(w).Encode(ipn.Notify{State: &st})
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	lc := &local.Client{Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}}

	var emitted atomic.Int32
	n := New(Config{StateDir: t.TempDir()}, slog.New(slog.DiscardHandler), Hooks{OnChange: func(Snapshot) { emitted.Add(1) }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); n.watch(ctx, lc) }()
	shows := func(want string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); n.Snapshot().LoginName != want; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("owner %q, want %q", n.Snapshot().LoginName, want)
			}
		}
	}
	shows("first@example.com")
	n.mu.Lock()
	n.problem = context.DeadlineExceeded
	n.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	quiet := emitted.Load()
	time.Sleep(100 * time.Millisecond)
	if emitted.Load() != quiet {
		t.Fatal("reported a change although nothing changed")
	}
	owner.Store("second@example.com")
	shows("second@example.com")
	if n.Snapshot().Problem == nil {
		t.Fatal("reading the node's own details hid the problem")
	}
	cancel()
	srv.CloseClientConnections()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still running after the node stopped")
	}
}
