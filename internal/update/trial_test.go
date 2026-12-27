package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rsagent/internal/msg"
)

// begin 做一次试运行：备份后把程序与配置换成新的。看守由测试自己运行。
func begin(t *testing.T, within time.Duration) (dir, program, config string) {
	t.Helper()
	old := spawn
	t.Cleanup(func() { spawn = old })
	dir = t.TempDir()
	program, config = filepath.Join(dir, "rsagent.exe"), filepath.Join(dir, "config.json")
	put(t, program, "old program")
	put(t, config, "old config")
	spawn = func(exe string, args []string, _ Trial) error {
		if got := get(t, exe); got != "old program" {
			t.Errorf("the rollback process runs %q", got)
		}
		return os.WriteFile(trialAlivePath(dir), nil, 0o600)
	}
	if err := BeginTrial(dir, Trial{From: "1.0.0", To: "1.1.0", Exe: program}, within, []string{program}, config); err != nil {
		t.Fatal(err)
	}
	put(t, program, "new program")
	put(t, config, "new config")
	return dir, program, config
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func nothing(Trial) error { return nil }

func TestUnconfirmedVersionIsRolledBack(t *testing.T) {
	dir, program, config := begin(t, 0)
	var steps []string
	err := WatchTrial(dir, func(Trial) error {
		steps = append(steps, "stop "+get(t, program))
		return errors.New("does not answer") // 停不下来也要换回
	}, func(Trial) error {
		steps = append(steps, "start "+get(t, program))
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "does not answer") {
		t.Errorf("the failed step is not reported: %v", err)
	}
	if got := strings.Join(steps, ", "); got != "stop new program, start old program" {
		t.Error(got)
	}
	if get(t, config) != "old config" {
		t.Error("the config was not restored")
	}
	if RolledBack(dir) != "1.1.0" {
		t.Error("the rollback was not recorded")
	}
	if err := ConfirmTrial(dir, "1.1.0"); !errors.Is(err, msg.UpdateNoTrial()) {
		t.Errorf("confirming after the rollback: %v", err)
	}
}

func TestConfirmedVersionStays(t *testing.T) {
	dir, program, config := begin(t, time.Hour)
	if err := BeginTrial(dir, Trial{To: "1.2.0", Exe: program}, time.Hour, nil, config); !errors.Is(err, msg.UpdateInProgress()) {
		t.Errorf("a second trial replaced the backup: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		done <- WatchTrial(dir, nothing, func(Trial) error { t.Error("rolled back a confirmed version"); return nil })
	}()
	if err := ConfirmTrial(dir, "1.2.0"); err == nil {
		t.Error("another version was confirmed")
	}
	if err := ConfirmTrial(dir, "1.1.0"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the rollback process keeps running")
	}
	if get(t, program) != "new program" || get(t, config) != "new config" || RolledBack(dir) != "" {
		t.Error("the new version was not kept")
	}
	if err := JoinTrial(dir, "1.1.0"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(rollbackDir(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the backup is still there")
	}
}

// 起不来的新版本不必等满期限；起来了的要等满。
func TestVersionThatNeverStartsIsRolledBackEarly(t *testing.T) {
	defer func(d time.Duration) { joinTime = d }(joinTime)
	joinTime = 0
	for _, starts := range []bool{false, true} {
		dir, _, _ := begin(t, 3*time.Second)
		if starts {
			if err := JoinTrial(dir, "1.1.0"); err != nil {
				t.Fatal(err)
			}
		}
		began := time.Now()
		_ = WatchTrial(dir, nothing, nothing)
		if waited := time.Since(began) > 2*time.Second; waited != starts {
			t.Errorf("starts %v: rolled back after %v", starts, time.Since(began))
		}
	}
}

// 没有看守就不能开始，否则新版本起不来时没有办法换回。
func TestNoTrialWithoutWatcher(t *testing.T) {
	dir := t.TempDir()
	defer func(f func(string, []string, Trial) error) { spawn = f }(spawn)
	spawn = func(string, []string, Trial) error { return errors.New("blocked") }
	program := filepath.Join(dir, "rsagent.exe")
	put(t, program, "old")
	put(t, filepath.Join(dir, "config.json"), "{}")
	if err := BeginTrial(dir, Trial{To: "2", Exe: program}, time.Minute, []string{program}, filepath.Join(dir, "config.json")); err == nil {
		t.Fatal("started without a rollback process")
	}
	if _, ok := ReadTrial(dir); ok {
		t.Error("the trial is still recorded")
	}
}

func TestReceiveOfferedFiles(t *testing.T) {
	dir := t.TempDir()
	u := New(Options{DataDir: dir, Current: "1.0.0", Log: slog.New(slog.DiscardHandler)})
	sum := sha256.Sum256([]byte("program"))
	good := hex.EncodeToString(sum[:])
	offer := func(version, hash string) ([]PkgFile, error) {
		return u.Offer(Manifest{Version: version, Assets: map[string]Asset{Platform(): {URL: "https://example.com/x", SHA256: hash, Size: 7}}})
	}
	if err := u.Receive(good, strings.NewReader("program")); err == nil {
		t.Error("accepted a file nobody offered")
	}
	if _, err := offer("1.0.0", good); !errors.Is(err, msg.UpdateUpToDate()) {
		t.Errorf("same version: %v", err)
	}
	if _, err := offer("1.1.0", ""); !errors.Is(err, msg.UpdateBadManifest()) {
		t.Errorf("no checksum: %v", err)
	}
	files, err := offer("1.1.0", good)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	for _, bad := range []string{"progra", "Program", "program and more"} {
		if err := u.Receive(good, strings.NewReader(bad)); !errors.Is(err, msg.UpdateBadFile()) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, ok := ReadPending(dir); ok {
		t.Fatal("a damaged file can be installed")
	}
	if err := u.Receive(good, strings.NewReader("program")); err != nil {
		t.Fatal(err)
	}
	if p, ok := ReadPending(dir); !ok || p.Version != "1.1.0" {
		t.Errorf("not ready to install: %+v", p)
	}
	if files, err := offer("1.1.0", good); err != nil || len(files) != 0 {
		t.Errorf("asks for the file again: %v %v", files, err)
	}
}
