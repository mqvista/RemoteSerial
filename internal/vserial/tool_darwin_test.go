package vserial

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

// 装上与卸载随即生效：伪终端换成 USB，再换回来。需要真实的 usbip-macos，用 RSAGENT_USBIP_TOOL 指定。
func TestRealToolSwitch(t *testing.T) {
	path := os.Getenv("RSAGENT_USBIP_TOOL")
	if path == "" {
		t.Skip("set RSAGENT_USBIP_TOOL to run with the real usbip-macos")
	}
	t.Setenv("HOME", t.TempDir())
	var present atomic.Bool
	old := toolPath
	toolPath = func() string {
		if present.Load() {
			return path
		}
		return ""
	}
	ctx, cancel := context.WithCancel(context.Background())
	names, done := make(chan string, 16), make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, Options{Serial: "RSSWITCH01"}, func(name string, err error) {
			if err != nil {
				t.Error(err)
			}
			names <- name
		})
	}()
	defer func() {
		cancel()
		<-done
		toolPath = old
	}()
	for i, want := range []string{"/.rsagent/", "/dev/cu.usbmodem", "/.rsagent/", "/dev/cu.usbmodem"} {
		present.Store(i%2 == 1)
		start := time.Now()
		select {
		case name := <-names:
			t.Logf("%s after %v", name, time.Since(start).Round(time.Millisecond))
			if !strings.Contains(name, want) {
				t.Fatalf("got %q, want %q", name, want)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("no port like %q", want)
		}
	}
}
