//go:build !windows && !darwin

package systs

import (
	"os"
	"os/exec"
)

func findDaemon() (binary string, running bool) {
	for _, p := range []string{"/usr/sbin/tailscaled", "/usr/bin/tailscaled"} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			binary = p
			break
		}
	}
	if binary == "" {
		if p, err := exec.LookPath("tailscaled"); err == nil {
			binary = p
		}
	}
	return binary, processRunning("tailscaled")
}
