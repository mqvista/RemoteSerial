package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// 占住的安装程序能运行，但不能被调换：它以管理员权限运行，而临时目录谁都能写。
func TestHeldFileRunsButCannotBeReplaced(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "setup.exe")
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
	held, err := holdFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := os.WriteFile(path, []byte("x"), 0o755); err == nil {
		t.Error("the file could be overwritten")
	}
	if err := os.Rename(path, path+".old"); err == nil {
		t.Error("the file could be moved away")
	}
	if out, err := exec.Command(path, "-test.run=^$").CombinedOutput(); err != nil {
		t.Errorf("the file does not run: %v %s", err, out)
	}
}
