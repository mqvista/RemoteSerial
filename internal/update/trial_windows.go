package update

import (
	"strings"

	"golang.org/x/sys/windows"
)

func spawnWatcher(exe string, args []string, _ Trial) error { return SpawnDetached(exe, args, nil) }

func saveCopy(src, dst string) error { return copyFile(src, dst) }

func restoreBundle(string, string) error { return nil }

func samePath(a, b string) bool { return strings.EqualFold(a, b) }

// processPath 返回进程的程序文件，进程不存在时为空。
func processPath(pid int) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// SystemdUnit 只在 Linux 上有。
func SystemdUnit() string { return "" }
