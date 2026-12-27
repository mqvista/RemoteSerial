package web

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"testing"

	"rsagent/internal/forward"
)

func TestForwardsAPI(t *testing.T) {
	s := testServer(t)
	s.deps.Forwards = forward.NewManager(forward.Options{Own: func(a netip.AddrPort) bool {
		return a.Addr().IsLoopback() && int(a.Port()) == s.deps.Config.Snapshot().ConsolePort() // 真正的也要读配置，不能在持有配置的锁时调用
	}})
	defer s.deps.Forwards.StopAll()
	call := func(method, path, body string) (int, string, string, []forward.Status) {
		t.Helper()
		w := do(s, method, "/api/forwards"+path, "127.0.0.1:1", body, nil)
		var v struct {
			ID, Code string
			Forwards []forward.Status
		}
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return w.Code, v.Code, v.ID, v.Forwards
	}
	code, _, id, all := call("POST", "", `{"protocol":"tcp","target":" 192.0.2.5:502 "}`)
	if code != http.StatusOK || len(all) != 1 || id == "" || all[0].ID != id || all[0].Target != "192.0.2.5:502" || all[0].Name != "192.0.2.5:502" || all[0].Port != 2217 || !all[0].Enabled {
		t.Fatalf("%d %q %+v", code, id, all)
	}
	// 两种协议各有自己的端口
	if _, _, _, all = call("POST", "", `{"protocol":"udp","target":"192.0.2.5:514","name":"syslog"}`); len(all) != 2 || all[1].Port != 2217 {
		t.Fatalf("%+v", all)
	}
	if code, _, _, all = call("PATCH", "/"+id, `{"name":"plc","enabled":false}`); code != http.StatusOK || all[0].Name != "plc" || all[0].Enabled || all[0].Target != "192.0.2.5:502" {
		t.Fatalf("%d %+v", code, all)
	}
	for _, c := range []struct{ method, path, body, want string }{
		{"PATCH", "/" + id, `{"protocol":"udp"}`, "forward.protocolFixed"},
		{"PATCH", "/" + id, `{"target":"127.0.0.1:7890"}`, "forward.ownPort"},
		{"PATCH", "/none", `{"enabled":true}`, "forward.notFound"},
		{"DELETE", "/none", "", "forward.notFound"},
		{"POST", "", `{"protocol":"icmp","target":"192.0.2.5:1"}`, "forward.badProtocol"},
		{"POST", "", `{"protocol":"tcp","target":"192.0.2.5"}`, "network.badAddress"},
		{"POST", "", `{"protocol":"tcp","target":"192.0.2.5:1","port":2217}`, "config.portUsed"},
	} {
		if code, got, _, _ := call(c.method, c.path, c.body); code < 400 || code >= 500 || got != c.want {
			t.Errorf("%s %s %s: %d %q, want %q", c.method, c.path, c.body, code, got, c.want)
		}
	}
	if n := len(s.deps.Config.Snapshot().Forwards); n != 2 {
		t.Fatalf("%d saved", n)
	}
	// 新的一条不能沿用删掉的编号，控制端保存的本机端口会通到别处
	call("DELETE", "/"+id, "")
	if _, _, again, all := call("POST", "", `{"target":"192.0.2.9:80"}`); again == id || len(all) != 2 {
		t.Fatalf("%q %+v", again, all)
	}
	if w := do(s, "GET", "/api/forwards", lanAddr, "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("LAN without a session: %d", w.Code)
	}
}
