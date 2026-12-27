//go:build !windows

package deploy

// FirewallOK 只在 Windows 上检查。
func FirewallOK(Options) bool { return true }
