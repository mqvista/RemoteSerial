package systs

import "testing"

func TestExePath(t *testing.T) {
	for cmd, want := range map[string]string{
		`"C:\Program Files\Tailscale\tailscaled.exe"`:              `C:\Program Files\Tailscale\tailscaled.exe`,
		`"C:\Program Files\Tailscale\tailscaled.exe" --port=41641`: `C:\Program Files\Tailscale\tailscaled.exe`,
		`C:\Tailscale\tailscaled.EXE --x`:                          `C:\Tailscale\tailscaled.EXE`,
	} {
		if got := exePath(cmd); got != want {
			t.Errorf("%s: %q", cmd, got)
		}
	}
}
