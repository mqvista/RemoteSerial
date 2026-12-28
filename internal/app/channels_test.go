package app

import (
	"bufio"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"rsagent/internal/access"
	"rsagent/internal/bridge"
	"rsagent/internal/config"
	"rsagent/internal/forward"
	"rsagent/internal/link"
	"rsagent/internal/usb"
	"rsagent/internal/web"
)

// 从直连端口进来，经认证到达真正的管理界面与桥接。
func TestDirectChannelReachesAdminAndBridges(t *testing.T) {
	paths := config.ResolvePaths(t.TempDir())
	log := slog.New(slog.DiscardHandler)
	bridges := bridge.NewManager(log, nil, nil)
	defer bridges.StopAll()
	bridges.Apply([]config.Bridge{{ID: "b1", Port: "none", Mode: "raw", Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1, ClientPolicy: "replace", TCPPort: 1}})
	cfg := config.Default()
	srv := web.New(web.Deps{Log: log, Config: cfg, Paths: paths, Bridges: bridges})
	h, err := newAccess(paths, log, srv, bridges, forward.NewManager(forward.Options{}), usb.NewManager(usb.Options{}), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	srv.SetAccess(h)
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()
	cfg.Channels.Direct = config.DirectChannel{Enabled: true, Bind: "127.0.0.1", Port: port}
	h.Apply(cfg.Channels)
	for i := 0; h.Status().Direct.State != access.StateOnline; i++ {
		if i > 500 {
			t.Fatalf("direct channel: %+v", h.Status().Direct)
		}
		time.Sleep(10 * time.Millisecond)
	}
	grant, token, err := h.NewToken("test")
	if err != nil {
		t.Fatal(err)
	}
	open := func(hello link.Hello) (net.Conn, error) {
		c, err := tls.Dial("tcp", h.Status().Direct.Listen, &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c, link.Open(c, hello)
	}

	var refused *link.Error
	if _, err := open(link.Hello{Target: link.TargetWeb}); !errors.As(err, &refused) || refused.Code != link.CodeTokenRequired {
		t.Fatalf("without a token: %v", err)
	}
	if _, err := open(link.Hello{Token: token, Target: link.TargetSerial, ID: "b1", Form: link.FormRaw}); !errors.As(err, &refused) || refused.Code != link.CodeDeviceStopped {
		t.Fatalf("disabled bridge: %v", err)
	}
	c, err := open(link.Hello{Token: token, Target: link.TargetWeb})
	if err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(c)
	call := func(method, path, body string) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		if err := req.Write(c); err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	_, body := call("GET", "/api/session", "")
	var info web.SessionInfo
	if err := json.Unmarshal(body, &info); err != nil || info.Source != web.SourceRemote || !info.Authenticated {
		t.Fatalf("%s, %v", body, err)
	}

	// 不能切断自己正在使用的通道与授权
	for _, x := range [][3]string{
		{"PUT", "/api/access/channels", `{"direct":{"enabled":false}}`},
		{"PUT", "/api/access/channels", `{"direct":{"port":1}}`},
		{"DELETE", "/api/access/grants/" + grant, ""},
		{"POST", "/api/access/peers/" + grant + "/disconnect", ""},
	} {
		if code, b := call(x[0], x[1], x[2]); code != http.StatusForbidden || !strings.Contains(string(b), `"code":"access.cutsSelf"`) {
			t.Errorf("%v: %d %s", x, code, b)
		}
	}
	if n := len(h.Status().Sessions); n != 1 {
		t.Errorf("%d sessions left", n)
	}
	// 其余管理操作照常
	if code, b := call("POST", "/api/access/tokens", `{"name":"second"}`); code != http.StatusOK || !strings.Contains(string(b), `"token":"rst_`) {
		t.Errorf("new token: %d %s", code, b)
	}
	if code, b := call("GET", "/api/access", ""); code != http.StatusOK || strings.Contains(string(b), token) {
		t.Errorf("status: %d %s", code, b)
	}
}
