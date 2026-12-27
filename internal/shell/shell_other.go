//go:build !windows && !darwin

package shell

import (
	"context"
	"errors"
	"log/slog"
)

// Options 是壳层参数。非 Windows 平台没有桌面壳。
type Options struct {
	Listen     string
	DataDir    string
	Log        *slog.Logger
	Background bool // 启动时不弹出窗口
}

// Shell 在非 Windows 平台是空实现。
type Shell struct{}

// New 创建壳层。
func New(Options) *Shell { return &Shell{} }

// Open 无操作。
func (*Shell) Open() {}

// Visible 没有窗口。
func (*Shell) Visible() (visible, known bool) { return false, false }

// Quit 无操作。
func (*Shell) Quit() {}

// Run 返回不支持错误。
func (*Shell) Run(context.Context) error {
	return errors.New("the desktop shell is only available on Windows and macOS; on Linux use the run command with systemd")
}
