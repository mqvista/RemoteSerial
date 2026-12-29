package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"rsagent/internal/bridge"
	"rsagent/internal/config"
	"rsagent/internal/remote"
	"rsagent/internal/web"
)

// newConsole 是控制端的管理界面。
func newConsole(t *testing.T, p *pair) *httptest.Server {
	t.Helper()
	s := web.New(web.Deps{Log: slog.New(slog.DiscardHandler), Config: config.Default(), Paths: config.ResolvePaths(t.TempDir())})
	s.SetRemotes(p.ctl)
	srv := httptest.NewServer(s.Handler(web.SourceLocal))
	t.Cleanup(srv.Close)
	return srv
}

// 在控制端的界面上监看远端的串口：能收能发；远端断线后从断点接着来；别的网站进不来。
func TestMonitorRemoteSerial(t *testing.T) {
	p := newPair(t)
	console := newConsole(t, p)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(console.URL, "http") + "/ws/remotes/" + p.id + "/term/b1"

	var at string
	type start struct {
		Type, Log string
		Pos       int64
		Resumed   bool
	}
	open := func(mode string) (*websocket.Conn, start) {
		t.Helper()
		var c *websocket.Conn
		until(t, "the monitor", func() bool {
			var err error
			c, _, err = websocket.Dial(ctx, url+"?mode="+mode+"&from="+at, nil)
			return err == nil
		})
		t.Cleanup(func() { _ = c.CloseNow() })
		var s start
		if _, data, err := c.Read(ctx); err != nil || json.Unmarshal(data, &s) != nil || s.Type != "start" {
			t.Fatalf("first message %s, %v", data, err)
		}
		return c, s
	}
	// 读到两个方向各有 want 为止，返回读过的字节数
	read := func(c *websocket.Conn, want string) (n int64) {
		t.Helper()
		var rx, tx []byte
		for !bytes.Contains(rx, []byte(want)) || !bytes.Contains(tx, []byte(want)) {
			typ, data, err := c.Read(ctx)
			if err != nil {
				t.Fatalf("rx %q, tx %q: %v", rx, tx, err)
			}
			for typ == websocket.MessageBinary && len(data) > 0 {
				size := binary.BigEndian.Uint32(data[9:13])
				body := data[13 : 13+size]
				switch bridge.Dir(data[0]) {
				case bridge.DirRX:
					rx = append(rx, body...)
				case bridge.DirTXWeb:
					tx = append(tx, body...)
				default:
					t.Fatalf("unexpected record %d", data[0])
				}
				n += int64(size)
				data = data[13+size:]
			}
		}
		return n
	}

	c, s := open("rw")
	if err := c.Write(ctx, websocket.MessageBinary, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	at = fmt.Sprintf("%s:%d", s.Log, s.Pos+read(c, "ping")) // 假串口原样发回

	p.host.Apply(config.Channels{})
	for {
		if _, _, err := c.Read(ctx); err != nil {
			break
		}
	}
	if ctx.Err() != nil {
		t.Fatal("the monitor outlived the connection to the remote")
	}
	b, _ := p.bridges.Get("b1")
	if err := b.WriteDevice([]byte("meanwhile")); err != nil {
		t.Fatal(err)
	}
	p.host.Apply(p.direct)
	c, s = open("ro")
	if !s.Resumed {
		t.Fatal("did not resume after the remote came back")
	}
	read(c, "meanwhile")

	// 只读时不能发送
	if err := c.Write(ctx, websocket.MessageBinary, []byte("nope")); err != nil {
		t.Fatal(err)
	}
	if err := b.WriteDevice([]byte("end")); err != nil {
		t.Fatal(err)
	}
	if n := read(c, "end"); n != 6 {
		t.Fatalf("%d bytes instead of 6: a read-only monitor wrote to the serial port", n)
	}

	_, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"https://evil.example"}}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("another website got in: %v", err)
	}
}

// 只有列出的接口能经控制端到达远端；浏览器给本机的凭据不外传；远端不在时说明原因。
func TestRemoteAPILimits(t *testing.T) {
	p := newPair(t)
	console := newConsole(t, p)
	do := func(method, path string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, console.URL+path, nil)
		req.Header.Set("Cookie", "session=secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	if code, body := do("GET", "/api/remotes/"+p.id+"/bridges"); code != http.StatusOK || !strings.Contains(body, `"name":"plc"`) {
		t.Fatalf("%d %s", code, body)
	}
	for _, path := range []string{"/settings", "/bridges/..%2Fsettings", "/access", "/logs"} {
		if code, body := do("GET", "/api/remotes/"+p.id+path); code == http.StatusOK && !strings.Contains(body, "<html") {
			t.Errorf("%s reached the remote: %s", path, body)
		}
	}
	if code, _ := do("GET", "/ws/remotes/"+p.id+"/term/..%2F..%2Fapi%2Fsettings"); code == http.StatusOK {
		t.Error("a serial port name became a path")
	}
	p.host.Apply(config.Channels{})
	until(t, "the offline state", func() bool { return p.status().State == remote.StateOffline })
	if code, body := do("GET", "/api/remotes/"+p.id+"/bridges"); code == http.StatusOK || !strings.Contains(body, "remote.notOnline") {
		t.Fatalf("%d %s", code, body)
	}
	if code, _ := do("GET", "/api/remotes/nope/bridges"); code == http.StatusOK {
		t.Error("an unknown remote was accepted")
	}
}
