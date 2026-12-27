package systs

import (
	"os"
	"os/exec"
)

// findDaemon 找 Tailscale 应用（App Store 版与独立安装版都在这个位置）或 Homebrew 装的 tailscaled。
func findDaemon() (binary string, running bool) {
	for _, p := range []string{"/Applications/Tailscale.app", "/opt/homebrew/bin/tailscaled", "/usr/local/bin/tailscaled"} {
		if _, err := os.Stat(p); err == nil {
			binary = p
			break
		}
	}
	// 应用版的后端在网络扩展里，进程名随版本不同，按标识查找
	running = exec.Command("pgrep", "-x", "tailscaled").Run() == nil ||
		exec.Command("pgrep", "-f", "io.tailscale.ipn|IPNExtension").Run() == nil
	return binary, running
}
