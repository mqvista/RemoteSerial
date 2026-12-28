package vserial

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// RSAGENT_USBIP_TOOL 指定没有装在“应用程序”里的 usbip-macos，供 TestRealDriver 使用。
func init() {
	if path := os.Getenv("RSAGENT_USBIP_TOOL"); path != "" {
		toolPath = func() string { return path }
	}
}

// 使用端接不上时给出它的报错，不改用伪终端。
func TestToolFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho no entitlement >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := toolPath
	toolPath = func() string { return path }
	defer func() { toolPath = old }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := newDevice(Options{Serial: "RSNONE"}).attach(ctx, func(name string, _ error) { t.Errorf("reported %q", name) })
	if err == nil || !strings.Contains(err.Error(), "no entitlement") {
		t.Errorf("err = %v", err)
	}
}
