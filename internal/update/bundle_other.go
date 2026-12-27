//go:build !darwin

package update

import (
	"errors"
)

var downloadSuffix = exeSuffix()

// BundleOf 只在 macOS 上有意义。
func BundleOf(string) string { return "" }

func pendingBinary(_ string, p Pending) (string, error) { return p.File, nil }

// ReplaceBundle 只在 macOS 上有意义。
func ReplaceBundle(string, string) error {
	return errors.New("replacing an .app is only supported on macOS")
}

func cleanupOldBundle(string) {}
