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
	"reflect"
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

// 在控制端改远端串口的设置：只改提供的字段，别的串口照常使用。
func TestChangeRemoteSerial(t *testing.T) {
	other := config.Bridge{ID: "b2", Name: "meter", Port: "COM8", Mode: "rfc2217", Baud: 19200, DataBits: 7, Parity: "E", StopBits: 1, ClientPolicy: "reject", IdleTimeoutSec: 60, TCPPort: 2218}
	p := newPair(t, other)
	console := newConsole(t, p)
	send := func(method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, console.URL+"/api/remotes/"+p.id+"/bridges"+path, strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	before := p.config.Snapshot().Bridges
	b2, _ := p.bridges.Get("b2")
	if code, body := send("PATCH", "/b1", `{"baud":115200,"clientPolicy":"reject"}`); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	want := before[0]
	want.Baud, want.ClientPolicy = 115200, "reject"
	after := p.config.Snapshot().Bridges
	if !reflect.DeepEqual(after, []config.Bridge{want, before[1]}) {
		t.Fatalf("saved %+v", after)
	}
	if b, _ := p.bridges.Get("b2"); b != b2 {
		t.Error("another serial port was restarted")
	}
	until(t, "the new baud rate on the control side", func() bool { return strings.HasPrefix(p.status().Info.Devices[0].Params, "115200") })

	for body, why := range map[string]string{
		`{"baud":-1}`:                 "an invalid baud rate",
		`{"clientPolicy":"whatever"}`: "an unknown rule",
		`{"port":"COM1"}`:             "a field that cannot be changed here",
		`{"tcpPort":80,"baud":9600}`:  "a field that cannot be changed here",
	} {
		if code, _ := send("PATCH", "/b1", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", why, code)
		}
	}
	if code, _ := send("PATCH", "/nope", `{"baud":9600}`); code != http.StatusNotFound {
		t.Errorf("unknown serial port: %d", code)
	}
	if got := p.config.Snapshot().Bridges; !reflect.DeepEqual(got, after) {
		t.Fatalf("a refused change was saved: %+v", got)
	}

	if code, body := send("POST", "/b1/stop", ""); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	until(t, "the port to stop", func() bool { return p.status().Info.Devices[0].Code == "DEVICE_STOPPED" })
	if code, body := send("POST", "/b1/start", ""); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	until(t, "the port to start", func() bool { return p.status().Info.Devices[0].Code == "" })
	if code, _ := send("PUT", "", `{"bridges":[]}`); code == http.StatusOK || len(p.config.Snapshot().Bridges) != 2 {
		t.Errorf("replacing every serial port got through: %d", code)
	}
}
