//go:build !windows

package update

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// spawnWatcher 启动看守。systemd 停止或重启单元时会结束单元里的全部进程，所以看守要放到自己的单元里。
func spawnWatcher(exe string, args []string, t Trial) error {
	if t.Unit == "" {
		return SpawnDetached(exe, args, nil)
	}
	out, err := exec.Command("systemd-run", append([]string{"--collect", "--quiet", exe}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemd-run: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func saveCopy(src, dst string) error {
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return copyFile(src, dst)
	}
	return copyBundle(src, dst)
}

func copyBundle(src, dst string) error {
	if out, err := exec.Command("ditto", src, dst).CombinedOutput(); err != nil {
		return fmt.Errorf("copy the app: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func restoreBundle(src, dst string) error {
	old := dst + ".old"
	_ = os.RemoveAll(old)
	if err := os.Rename(dst, old); err != nil && !os.IsNotExist(err) {
		return err
	}
	return copyBundle(src, dst)
}

func samePath(a, b string) bool { return a == b }

// processPath 返回进程的程序文件，进程不存在时为空。
func processPath(pid int) string {
	if runtime.GOOS == "linux" {
		p, _ := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
		return p
	}
	out, _ := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	return strings.TrimSpace(string(out))
}

// SystemdUnit 返回管理本进程的 systemd 服务单元，不由它管理时为空。
func SystemdUnit() string {
	if os.Getenv("INVOCATION_ID") == "" {
		return ""
	}
	data, _ := os.ReadFile("/proc/self/cgroup")
	for line := range strings.Lines(string(data)) {
		if u := filepath.Base(strings.TrimSpace(line)); strings.HasSuffix(u, ".service") {
			return u
		}
	}
	return ""
}
