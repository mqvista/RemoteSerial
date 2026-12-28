package web

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rsagent/internal/config"
	"rsagent/internal/usb"
)

type usbHost struct{ devices []usb.Device }

func (h usbHost) List(context.Context) ([]usb.Device, error) { return h.devices, nil }
func (usbHost) Open(context.Context, usb.Device) (net.Conn, error) {
	return nil, usb.ErrBusy
}

func TestUSBAddRenameRemove(t *testing.T) {
	// Bound：Windows 上不必再请求授权
	m := usb.NewManager(usb.Options{Host: usbHost{[]usb.Device{{VID: "0483", PID: "3748", Serial: "S1", Bus: "1-2", Name: "ST-Link", Bound: true}}}})
	defer m.StopAll()
	cfg := config.Default()
	s := New(Deps{Log: slog.New(slog.DiscardHandler), Config: cfg, Paths: config.ResolvePaths(t.TempDir()), USB: m})
	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1:7890"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:5000"
		w := httptest.NewRecorder()
		s.Handler(SourceLocal).ServeHTTP(w, r)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w.Code, out
	}
	if code, out := call("POST", "/api/usb", `{"bus":"9-9"}`); code != http.StatusBadRequest || out["code"] != "usb.notPlugged" {
		t.Fatalf("absent device: %d %v", code, out)
	}
	code, out := call("POST", "/api/usb", `{"bus":"1-2"}`)
	id, _ := out["id"].(string)
	if code != http.StatusOK || id == "" {
		t.Fatalf("add: %d %v", code, out)
	}
	if u := cfg.Snapshot().USB; len(u) != 1 || u[0].Name != "ST-Link" || u[0].Serial != "S1" || !u[0].Enabled || u[0].Bound {
		t.Fatalf("saved %+v", u)
	}
	if _, out := call("GET", "/api/usb/devices", ""); len(out["devices"].([]any)) != 0 {
		t.Fatalf("a shared device is offered again: %v", out)
	}
	if code, _ := call("PATCH", "/api/usb/"+id, `{"name":"probe","enabled":false}`); code != http.StatusOK {
		t.Fatal(code)
	}
	if u := m.Status(); u[0].Name != "probe" || u[0].State != usb.StateOff {
		t.Fatalf("%+v", u)
	}
	if code, _ := call("DELETE", "/api/usb/"+id, ""); code != http.StatusOK || len(cfg.Snapshot().USB) != 0 || len(m.Status()) != 0 {
		t.Fatalf("remove: %d", code)
	}
	if code, _ := call("DELETE", "/api/usb/"+id, ""); code != http.StatusNotFound {
		t.Fatalf("removed twice: %d", code)
	}
}
