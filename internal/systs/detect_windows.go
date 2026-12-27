package systs

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// findDaemon 查 Tailscale 安装的系统服务。只要查询权限，普通用户也能用（mgr.Connect 要管理员）。
func findDaemon() (binary string, running bool) {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return "", false
	}
	defer windows.CloseServiceHandle(m)
	name, _ := windows.UTF16PtrFromString("Tailscale")
	h, err := windows.OpenService(m, name, windows.SERVICE_QUERY_CONFIG|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return "", false
	}
	s := &mgr.Service{Name: "Tailscale", Handle: h}
	defer s.Close()
	binary = filepath.Join(os.Getenv("ProgramFiles"), "Tailscale", "tailscaled.exe")
	if c, err := s.Config(); err == nil {
		binary = exePath(c.BinaryPathName)
	}
	st, err := s.Query()
	return binary, err == nil && st.State == svc.Running
}

// exePath 从服务的命令行取出程序路径。
func exePath(cmd string) string {
	if rest, ok := strings.CutPrefix(cmd, `"`); ok {
		p, _, _ := strings.Cut(rest, `"`)
		return p
	}
	if i := strings.Index(strings.ToLower(cmd), ".exe"); i >= 0 {
		return cmd[:i+len(".exe")]
	}
	return cmd
}
