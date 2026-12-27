// Package fsutil 提供保存小文件的公共做法。
package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// WriteFile 写入临时文件再替换 path，中途断电或失败时原文件不受影响。目录不存在时以 dirPerm 创建。
func WriteFile(path string, data []byte, perm, dirPerm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := replace(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// replace 改名并覆盖。Windows 上杀毒、索引或备份程序刚好打开着目标文件时会报拒绝访问，
// 它们通常几十毫秒就放开，所以在约一秒内重试。
func replace(from, to string) error {
	err := os.Rename(from, to)
	if runtime.GOOS != "windows" {
		return err
	}
	for wait := 5 * time.Millisecond; err != nil && wait < time.Second; wait *= 2 {
		time.Sleep(wait)
		err = os.Rename(from, to)
	}
	return err
}
