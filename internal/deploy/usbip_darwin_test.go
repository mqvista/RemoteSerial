package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"rsagent/internal/msg"
)

// 装好的内容完整、不留下临时文件；内容不符的下载不安装。
func TestInstallUSBIP(t *testing.T) {
	src := t.TempDir()
	tool := filepath.Join(src, "usbip.app", "Contents", "MacOS", "usbip-macos")
	if err := os.MkdirAll(filepath.Dir(tool), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(t.TempDir(), "usbip.dmg")
	if out, err := exec.Command("hdiutil", "create", "-quiet", "-srcfolder", src, "-volname", "rsagent-test", image).CombinedOutput(); err != nil {
		t.Fatalf("hdiutil: %v: %s", err, out)
	}
	data, err := os.ReadFile(image)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	oldURL, oldSum := usbipURL, usbipSHA256
	defer func() { usbipURL, usbipSHA256 = oldURL, oldSum }()
	usbipURL = srv.URL
	t.Setenv("TMPDIR", t.TempDir())

	empty := func(dir string) {
		t.Helper()
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("left behind in %s: %v", dir, left)
		}
	}
	apps := t.TempDir()
	o := Options{DataDir: t.TempDir()}
	none := func(int64, int64) {}
	if err := FetchDriver(context.Background(), o, ActionUSBIPInstall, none); err == nil {
		t.Error("accepted a file that does not match")
	}
	empty(o.DataDir)
	if err := installUSBIP(image, apps); err == nil {
		t.Error("installed a file that does not match")
	}
	empty(apps)
	empty(os.TempDir())

	sum := sha256.Sum256(data)
	usbipSHA256 = hex.EncodeToString(sum[:])
	// 下载到一半时取消，不留下文件
	ctx, cancel := context.WithCancel(context.Background())
	err = FetchDriver(ctx, o, ActionUSBIPInstall, func(int64, int64) { cancel() })
	if p := msg.ProblemOf(err); p == nil || p.Code != msg.UpdateCanceled().Code {
		t.Errorf("canceled: %v", err)
	}
	empty(o.DataDir)
	var got, total int64
	if err := FetchDriver(context.Background(), o, ActionUSBIPInstall, func(a, b int64) { got, total = a, b }); err != nil {
		t.Fatal(err)
	}
	if got != int64(len(data)) || total != got {
		t.Errorf("progress ended at %d of %d, want %d", got, total, len(data))
	}
	if err := installUSBIP(usbipPackage(o), apps); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(apps, "usbip.app", "Contents", "MacOS", "usbip-macos"))
	if err != nil || st.Mode().Perm()&0o111 == 0 {
		t.Errorf("tool: %v, %v", st, err)
	}
	if list, _ := os.ReadDir(apps); len(list) != 1 {
		t.Errorf("applications: %v", list)
	}
	empty(os.TempDir())
}

// 从作者的发布页真实安装到指定的目录，要联网，平时不运行：
//
//	RSAGENT_USBIP_DIR=<目录> go test -count=1 -v -run TestRealUSBIP ./internal/deploy
func TestRealUSBIP(t *testing.T) {
	dir := os.Getenv("RSAGENT_USBIP_DIR")
	if dir == "" {
		t.Skip("set RSAGENT_USBIP_DIR to download the real release")
	}
	o := Options{DataDir: t.TempDir()}
	if err := FetchDriver(context.Background(), o, ActionUSBIPInstall, func(int64, int64) {}); err != nil {
		t.Fatal(err)
	}
	if err := installUSBIP(usbipPackage(o), dir); err != nil {
		t.Fatal(err)
	}
	if err := system("/usr/bin/codesign", "--verify", "--deep", "--strict", filepath.Join(dir, "usbip.app")); err != nil {
		t.Error(err)
	}
}
