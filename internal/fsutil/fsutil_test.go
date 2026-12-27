package fsutil

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 目标文件被别的程序短暂打开时，保存不应失败。
func TestWriteFileWhileTargetIsOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "f.json")
	if err := WriteFile(path, []byte("old"), 0o600, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, func() { _ = f.Close() })
	if err := WriteFile(path, []byte("new"), 0o600, 0o700); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "new" {
		t.Fatalf("content %q", data)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Error("temporary file left behind")
	}
}
