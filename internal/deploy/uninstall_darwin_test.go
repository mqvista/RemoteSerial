package deploy

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"rsagent/internal/msg"
)

func put(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// 保留数据时只清掉程序自己放的；数据在程序退出之前不能动，退出时的保存会写回来。
func TestRemoveAppsAndLeftovers(t *testing.T) {
	for _, data := range []bool{false, true} {
		home := t.TempDir()
		o := Options{DataDir: filepath.Join(home, "Library", "Application Support", "RemoteSerial")}
		app := filepath.Join(home, "Applications", "It's $(x).app")
		put(t, filepath.Join(app, "Contents", "MacOS", "rsagent"))
		config := put(t, filepath.Join(o.DataDir, "config.json"))
		binary := put(t, ServiceBinary(o))
		window := put(t, filepath.Join(home, "Library", "Preferences", bundleID+".plist"))
		other := put(t, filepath.Join(home, "Library", "Preferences", "other.plist"))

		running := exec.Command("/bin/sleep", "60")
		if err := running.Start(); err != nil {
			t.Fatal(err)
		}
		if err := removeApps([]string{app}, running.Process.Pid, leftovers(o, home, data)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
		if exists(app) || !exists(config) || !exists(binary) {
			t.Fatalf("before exit: app %v, config %v, service program %v", exists(app), exists(config), exists(binary))
		}
		_ = running.Process.Kill()
		_ = running.Wait()
		for i := 0; i < 100 && (exists(binary) || data && (exists(o.DataDir) || exists(window))); i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if exists(binary) || exists(config) == data || exists(window) == data || !exists(other) {
			t.Fatalf("data %v: service program %v, config %v, window %v, other %v", data, exists(binary), exists(config), exists(window), exists(other))
		}
	}
}

// 程序删不掉时还会继续使用，设置不能在它退出后消失。
func TestRemoveAppsFailureKeepsData(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "locked", "a.app", "x"))
	locked := filepath.Join(dir, "locked")
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o700)
	if removable(filepath.Join(locked, "a.app")) {
		t.Fatal("a program in a folder that cannot be written needs authorization")
	}
	keep := put(t, filepath.Join(dir, "config.json"))
	running := exec.Command("/bin/sleep", "60")
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	err := removeApps([]string{filepath.Join(locked, "a.app")}, running.Process.Pid, []string{keep})
	_ = running.Process.Kill()
	_ = running.Wait()
	if err == nil {
		t.Fatal("no error")
	}
	time.Sleep(700 * time.Millisecond)
	if !exists(keep) {
		t.Fatal("the settings were deleted although the program is still there")
	}
}

// 这两种情形要在改动任何东西之前拒绝。
func TestUninstallRefuses(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var m msg.Msg
	if err := Uninstall(Options{ExePath: "/usr/local/bin/rsagent"}, false); !errors.As(err, &m) || m.Code != "deploy.noApp" {
		t.Fatalf("outside an app: %v", err)
	}
	dir := t.TempDir()
	exe := put(t, filepath.Join(dir, "A.app", "Contents", "MacOS", "rsagent"))
	if err := Uninstall(Options{ExePath: exe, DataDir: dir}, true); !errors.As(err, &m) || m.Code != "deploy.customData" {
		t.Fatalf("custom data directory: %v", err)
	}
	if !exists(exe) {
		t.Fatal("the program was deleted")
	}
}
