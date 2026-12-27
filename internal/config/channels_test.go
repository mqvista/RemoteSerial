package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// 升级上来的照旧能从 tailnet 连入，填过允许清单的仍然只放行其中的，其他通道不因此放宽；新安装的都要批准。
func TestTailscaleChannelAfterUpgrade(t *testing.T) {
	const head = `{"version":1,"listen":"127.0.0.1:7890","logLevel":"info","tailscale":{"hostname":"rs-x","udpPort":41641,"webPort":80},"channels":{`
	for name, c := range map[string]struct {
		body    string
		enabled bool
		allowed []string
	}{
		"old, no list":   {head + `"direct":{"enabled":true,"port":7891}}}`, true, []string{AllTailnet}},
		"old, with list": {head + `"direct":{"port":7891}},"access":{"allowedLogins":["tag:ops"]}}`, true, []string{"tag:ops"}},
		"turned off":     {head + `"tailscale":{"enabled":false},"direct":{"port":7891}}}`, false, nil},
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
			if cfg.Channels.Open || cfg.Channels.Tailscale.Enabled != c.enabled || !slices.Equal(cfg.Access.AllowedLogins, c.allowed) {
				t.Errorf("%s: %+v %v", name, cfg.Channels, cfg.Access.AllowedLogins)
			}
			if err := cfg.Save(p); err != nil {
				t.Fatal(err)
			}
		}
	}
	cfg, _, err := Load(filepath.Join(t.TempDir(), "config.json"))
	if err != nil || cfg.Channels.Open || len(cfg.Access.AllowedLogins) != 0 {
		t.Errorf("a new installation lets everyone in: %+v %v", cfg, err)
	}
}
