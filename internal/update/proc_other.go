//go:build !windows

package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// WaitForExit 等待指定进程退出，超时或进程不存在都返回。
func WaitForExit(pid int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// SpawnDetached 启动一个不随本进程退出的子进程。
func SpawnDetached(exe string, args []string, extraEnv []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = append(os.Environ(), extraEnv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// 启动时就记下自己的路径：Linux 上程序文件改名后，os.Executable 会跟着变成旧文件的新名字，
// 替换后再取就会重新启动旧版本。
var selfPath, errSelfPath = os.Executable()

// RestartSelf 用 exec 原地替换进程映像，PID 不变，systemd 不会察觉。
// 成功时不返回。
func RestartSelf() error {
	if errSelfPath != nil {
		return errSelfPath
	}
	return syscall.Exec(selfPath, os.Args, os.Environ())
}
