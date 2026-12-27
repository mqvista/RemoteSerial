package config

import (
	"os"
	"path/filepath"
	"testing"
)

// 升级上来的仍开着 Tailscale 连入，要不要授权照旧：原来没有允许清单的不需授权，有清单的要授权。
func TestTailscaleChannelAfterUpgrade(t *testing.T) {
	const head = `{"version":1,"listen":"127.0.0.1:7890","logLevel":"info","tailscale":{"hostname":"rs-x","udpPort":41641,"webPort":80}`
	for name, c := range map[string]struct {
		body          string
		enabled, open bool
	}{
		"0.6, no list":   {head + `,"access":{"allowedLogins":[]}}`, true, true},
		"0.6, no access": {head + `}`, true, true},
		"0.6, with list": {head + `,"access":{"allowedLogins":["tag:x"]}}`, true, false},
		"early channels": {head + `,"channels":{"direct":{"enabled":true,"port":7891}}}`, true, false},
		"turned off":     {head + `,"channels":{"tailscale":{"enabled":false},"direct":{"port":7891}}}`, false, false},
	} {
		p := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(p, []byte(c.body), 0o600); err != nil {
			t.Fatal(err)
		}
		for range 2 { // 保存后再读，结果不变
			cfg, _, err := Load(p)
			if err != nil {
				t.Fatal(name, err)
			}
			if cfg.Channels.Open != c.open || cfg.Channels.Tailscale.Enabled != c.enabled {
				t.Errorf("%s: %+v", name, cfg.Channels)
			}
			if err := cfg.Save(p); err != nil {
				t.Fatal(err)
			}
		}
	}
	cfg, _, err := Load(filepath.Join(t.TempDir(), "config.json"))
	if err != nil || cfg.Channels.Open {
		t.Errorf("a new installation lets everyone in: %+v %v", cfg, err)
	}
}
