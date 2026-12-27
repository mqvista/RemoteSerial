package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"rsagent/internal/link"
	"rsagent/internal/remote"
)

// run 执行一条命令，返回退出码与标准输出。
func run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	t.Setenv("RSAGENT_DATA_DIR", t.TempDir())
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	code := execute(newRoot(), args)
	os.Stdout = old
	_ = w.Close()
	return code, <-done
}

// 安装包、服务定义、计划任务与 LuCI 都写死了这些命令，改了会让已装好的机器起不来。
func TestCommandsUsedElsewhere(t *testing.T) {
	for _, line := range []string{
		"ui --data-dir /d",
		"ui --background",
		"run --console --data-dir /d --listen 127.0.0.1:1 --log-level debug",
		"service run --data-dir /d --listen 0.0.0.0:7890",
		"service install --data-dir /d",
		"service uninstall",
		"service remove",
		"service stop",
		"deploy firewall-add",
		"deploy firewall-remove",
		"deploy task-install",
		"deploy task-remove",
		"deploy service-install --data-dir /d --listen 127.0.0.1:7890",
		"provision --auth-key k --tags tag:a,tag:b --hostname h --control-url= --timeout 1m --data-dir /d",
		"tailscale backend system --data-dir /d",
		"tailscale start",
		"screen photonicat install",
		"update --check --force --url u",
		"update-watch --data-dir /d --listen 127.0.0.1:1",
		"quit",
		"version",
		"ctl status --data-dir /d",
		"ctl lang zh-tw",
		"ctl service restart",
		"ctl bridge b1 stop",
		"ctl bridge-add --device /dev/ttyUSB0 --name n --baud 9600 --mode raw --tcp-port 4001 --match-usb",
		"ctl bridge-remove b1",
		"ctl console --port 7890 --lan=true",
		"ctl console --lan false",
		"ctl password --clear",
		"ctl tailscale install",
		"ctl tailscale-authkey --tags tag:a",
		"ctl screen remove",
		"ctl proxy --set",
		"channel enable tailcat --derp-map https://a",
		"channel enable direct --bind 10.0.0.1 --port 7891",
		"channel disable direct",
		"access approve x --once",
		"access new-devices allow",
		"remote open site plc --raw --port 7000",
	} {
		cmd, rest, err := newRoot().Find(strings.Fields(line))
		if err == nil {
			err = cmd.ParseFlags(rest)
		}
		if err == nil {
			err = cmd.ValidateArgs(cmd.Flags().Args())
		}
		if err != nil {
			t.Errorf("%s: %v", line, err)
			continue
		}
		if len(cmd.Commands()) > 0 {
			t.Errorf("%s: resolved to the group %q", line, cmd.CommandPath())
		}
	}
}

func TestMistakesFail(t *testing.T) {
	for _, line := range []string{"bogus", "service", "service bogus", "service install extra", "run --bogus", "screen photonicat", "tailscale backend"} {
		if code, _ := run(t, strings.Fields(line)...); code == 0 {
			t.Errorf("%q reported success", line)
		}
	}
}

// LuCI 只解析标准输出：任何失败都要是一个带 error 的 JSON 对象。
func TestCtlErrorsAreJSON(t *testing.T) {
	for _, line := range []string{"ctl", "ctl bogus", "ctl --bogus", "ctl status extra", "ctl bridge b1 explode", "ctl forward f1 explode", "ctl forward-add", "ctl ports --listen 127.0.0.1:1"} {
		code, out := run(t, strings.Fields(line)...)
		var v struct{ Error string }
		if err := json.Unmarshal([]byte(out), &v); err != nil || v.Error == "" || code != 1 {
			t.Errorf("%q: code %d, output %q", line, code, out)
		}
	}
}

func TestCtlCallsTheAPI(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.Path
		_, _ = io.WriteString(w, "{\"ok\":true}\n")
	}))
	defer srv.Close()
	code, out := run(t, "ctl", "bridge", "b1", "stop", "--listen", srv.Listener.Addr().String())
	if code != 0 || got != "POST /api/bridges/b1/stop" || out != "{\"ok\":true}\n" {
		t.Fatalf("code %d, request %q, output %q", code, got, out)
	}
	for line, want := range map[string]string{
		"ctl forwards":                           "GET /api/forwards",
		"ctl forward-add --target 192.0.2.5:502": "POST /api/forwards",
		"ctl forward f1 stop":                    "PATCH /api/forwards/f1",
		"ctl forward-remove f1":                  "DELETE /api/forwards/f1",
	} {
		if code, _ := run(t, append(strings.Fields(line), "--listen", srv.Listener.Addr().String())...); code != 0 || got != want {
			t.Errorf("%s: code %d, request %q", line, code, got)
		}
	}
}

func TestFindForward(t *testing.T) {
	r := remote.Status{
		Info: &link.Info{Devices: []link.Device{
			{Kind: link.TargetSerial, ID: "b1", Name: "PLC"},
			{Kind: link.TargetSerial, ID: "b2", Name: "meter"},
			{Kind: link.TargetSerial, ID: "b3", Name: "meter"},
		}, Forwards: []link.Forward{{ID: "f1", Name: "camera", Protocol: "tcp"}}},
		Forwards: []remote.ForwardStatus{{Forward: remote.Forward{Target: link.TargetSerial, Device: "old", Name: "gone", Port: 7901}}},
	}
	for ref, want := range map[string]string{"b1": "b1", "plc": "b1", "b3": "b3", "gone": "old", "camera": "f1", "meter": "", "none": ""} {
		f, err := findForward(r, ref)
		if f.Device != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q, %v", ref, f.Device, err)
		}
	}
}
