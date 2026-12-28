package config

import (
	"errors"
	"path/filepath"
	"testing"

	"rsagent/internal/msg"
)

// 保存后再读，内容不变；交出去的副本改了不影响原来的。
func TestForwardsSurviveModify(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := Default()
	f := Forward{ID: "f1", Name: "plc", Protocol: "tcp", Target: "192.0.2.5:502", Port: 2217, Enabled: true}
	saved, err := cfg.Modify(path, func(c *Config) error { c.Forwards = append(c.Forwards, f); return nil })
	if err != nil {
		t.Fatal(err)
	}
	saved.Forwards[0].Target = "changed"
	if _, err := cfg.Modify(path, func(c *Config) error { c.LogLevel = "debug"; return nil }); err != nil {
		t.Fatal(err)
	}
	again, _, err := Load(path)
	if err != nil || len(again.Forwards) != 1 || again.Forwards[0] != f {
		t.Fatalf("%+v, %v", again, err)
	}
}

func TestForwardsValidate(t *testing.T) {
	ok := Forward{ID: "f1", Name: "plc", Protocol: "tcp", Target: "plc.example:502", Port: 2300}
	for name, c := range map[string]struct {
		edit func(*Forward)
		want error
	}{
		"fine":             {func(*Forward) {}, nil},
		"IPv6":             {func(f *Forward) { f.Target = "[2001:db8::1]:502" }, nil},
		"UDP on same port": {func(f *Forward) { f.Protocol, f.Port = "udp", 2217 }, nil},
		"no protocol":      {func(f *Forward) { f.Protocol = "" }, msg.ForwardBadProtocol("")},
		"no target port":   {func(f *Forward) { f.Target = "192.0.2.5" }, msg.NetworkBadAddress()},
		"no target host":   {func(f *Forward) { f.Target = ":502" }, msg.NetworkBadAddress()},
		"bad target port":  {func(f *Forward) { f.Target = "192.0.2.5:70000" }, msg.ConfigBadPort(0)},
		"bad port":         {func(f *Forward) { f.Port = 0 }, msg.ConfigBadPort(0)},
		"serial port's":    {func(f *Forward) { f.Port = 2217 }, msg.ConfigPortUsed(0, "")},
		"admin page's":     {func(f *Forward) { f.Port = DefaultWebPort() }, msg.ConfigPortUsed(0, "")},
		"another one's":    {func(f *Forward) { f.Port = 2218 }, msg.ConfigPortUsed(0, "")},
	} {
		cfg := Default()
		cfg.Bridges = []Bridge{{ID: "b1", Port: "COM1", Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1, Mode: "raw", ClientPolicy: "replace", TCPPort: 2217}}
		f := ok
		c.edit(&f)
		cfg.Forwards = []Forward{{ID: "f0", Protocol: "tcp", Target: "192.0.2.6:80", Port: 2218}, f}
		if err := cfg.Validate(); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if p := cfg.FreePort("tcp"); p != 2219 && p != 2217 {
			t.Errorf("%s: free port %d", name, p)
		}
	}
}

func TestUSBSurvivesModifyAndValidates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := Default()
	u := USB{ID: "u1", Name: "board", VID: "303a", PID: "1001", Serial: "A", Bus: "1-1", Enabled: true, Bound: true}
	saved, err := cfg.Modify(path, func(c *Config) error { c.USB = append(c.USB, u); return nil })
	if err != nil {
		t.Fatal(err)
	}
	saved.USB[0].Name = "changed"
	if again, _, err := Load(path); err != nil || len(again.USB) != 1 || again.USB[0] != u || cfg.Snapshot().USB[0] != u {
		t.Fatalf("%+v, %v", again, err)
	}
	add := func(x USB) error {
		_, err := cfg.Modify("", func(c *Config) error { c.USB = append(c.USB, x); return nil })
		return err
	}
	// 换了插口的仍是同一个设备
	if err := add(USB{ID: "u2", VID: "303a", PID: "1001", Serial: "A", Bus: "1-2"}); !errors.Is(err, msg.UsbDuplicate("")) {
		t.Fatalf("duplicate: %v", err)
	}
	if err := add(USB{ID: "u3", VID: "30/a", PID: "1001", Bus: "1-2"}); err == nil {
		t.Fatal("bad vendor ID accepted")
	}
	// 没有序列号的同型号设备，插口不同就是两个
	for _, x := range []USB{{ID: "u4", VID: "0483", PID: "3748", Bus: "1-2"}, {ID: "u5", VID: "0483", PID: "3748", Bus: "1-3"}} {
		if err := add(x); err != nil {
			t.Fatal(err)
		}
	}
}
