// Package secret 保存密钥与令牌：Windows 上经 DPAPI 加密，其他系统以 0600 权限写入。
//
// DPAPI 用机器范围而不是当前用户：同一数据目录会在单进程（当前用户）与系统服务（SYSTEM）之间
// 切换使用，按用户加密会让切换后读不出来。它防的是文件被复制到别的电脑，不防本机的其他用户。
package secret

import (
	"encoding/json"
	"errors"
	"os"

	"rsagent/internal/fsutil"
	"rsagent/internal/i18n"
)

// Read 读出 Write 保存的内容；文件不存在时返回 os.ErrNotExist。
func Read(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	plain, err := unprotect(data)
	if err != nil {
		return nil, i18n.Errorf("解密 %s: %w", path, err)
	}
	return plain, nil
}

// Write 加密后写入临时文件再改名，不会留下写到一半的文件。
func Write(path string, plain []byte) error {
	data, err := protect(plain)
	if err != nil {
		return i18n.Errorf("加密 %s: %w", path, err)
	}
	return fsutil.WriteFile(path, data, 0o600, 0o700)
}

// ReadJSON 读取并解析；文件不存在时 v 保持原样并返回 nil。
func ReadJSON(path string, v any) error {
	data, err := Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return i18n.Errorf("解析 %s: %w", path, err)
	}
	return nil
}

// WriteJSON 序列化后保存。
func WriteJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return Write(path, data)
}
