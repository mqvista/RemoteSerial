package config

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestConfigConcurrentSnapshotAndUpdate(t *testing.T) {
	cfg := Default()
	path := filepath.Join(t.TempDir(), "config.json")

	// 校验失败时不得污染内存配置
	if _, err := cfg.Modify(path, func(c *Config) error {
		c.LogLevel = "invalid-level"
		return nil
	}); err == nil {
		t.Fatal("expected validation error")
	}
	if cfg.Snapshot().LogLevel != "info" {
		t.Fatalf("LogLevel mutated on failed Modify: %q", cfg.Snapshot().LogLevel)
	}

	// 并发读 Snapshot + 并发写 Modify，配合 -race 验证无竞态
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				snap := cfg.Snapshot()
				_ = len(snap.Access.AllowedLogins)
				_ = snap.ConsolePort()
			}
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				_, err := cfg.Modify(path, func(c *Config) error {
					c.Access.AllowedLogins = []string{"user@example.com", "tag:admin"}
					return nil
				})
				if err != nil {
					t.Errorf("Modify failed: %v", err)
				}
			}
		}(i)
	}
	wg.Wait()

	if len(cfg.Snapshot().Access.AllowedLogins) != 2 {
		t.Fatalf("unexpected AllowedLogins: %v", cfg.Snapshot().Access.AllowedLogins)
	}
}
