package config

import (
	"os"
	"path/filepath"
	"testing"
)

// 升级上来的仍开着 Tailscale 连入；不论新旧，新设备都要授权，旧的允许清单不再有特权。
func TestTailscaleChannelAfterUpgrade(t *testing.T) {
	const head = `{"version":1,"listen":"127.0.0.1:7890","logLevel":"info","tailscale":{"hostname":"rs-x","udpPort":41641,"webPort":80},"channels":{`
	for name, c := range map[string]struct {
		body    string
		enabled bool
	}{
		"old, no list":   {head + `"direct":{"enabled":true,"port":7891}}}`, true},
		"old, with list": {head + `"direct":{"port":7891}},"access":{"allowedLogins":["*"]}}`, true},
		"turned off":     {head + `"tailscale":{"enabled":false},"direct":{"port":7891}}}`, false},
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
			if cfg.Channels.Open || cfg.Channels.Tailscale.Enabled != c.enabled {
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
