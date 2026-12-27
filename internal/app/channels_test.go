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
	"testing"
	"time"

	"rsagent/internal/access"
	"rsagent/internal/bridge"
	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/web"
)

// 从直连端口进来，经认证到达真正的管理界面与桥接。
func TestDirectChannelReachesAdminAndBridges(t *testing.T) {
	paths := config.ResolvePaths(t.TempDir())
	log := slog.New(slog.DiscardHandler)
	bridges := bridge.NewManager(log, nil, nil)
	defer bridges.StopAll()
	bridges.Apply([]config.Bridge{{ID: "b1", Port: "none", Mode: "raw", Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1, ClientPolicy: "replace", TCPPort: 1}})
	srv := web.New(web.Deps{Log: log, Config: config.Default(), Paths: paths, Bridges: bridges})
	h, err := newAccess(paths, log, srv, bridges, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()
	h.Apply(config.Channels{Direct: config.DirectChannel{Enabled: true, Bind: "127.0.0.1", Port: port}})
	for i := 0; h.Status().Direct.State != access.StateOnline; i++ {
		if i > 500 {
			t.Fatalf("direct channel: %+v", h.Status().Direct)
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, token, err := h.NewToken("test")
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
	req, _ := http.NewRequest("GET", "http://127.0.0.1/api/session", nil)
	if err := req.Write(c); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	var info web.SessionInfo
	if err := json.Unmarshal(body, &info); err != nil || info.Source != web.SourceRemote || !info.Authenticated {
		t.Fatalf("%s, %v", body, err)
	}
}
