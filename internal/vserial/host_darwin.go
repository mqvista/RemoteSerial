package vserial

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rsagent/internal/msg"
)

// macOS 没有自带 USB/IP 使用端。模拟 USB 设备要有 Apple 发的权限，由使用者自己安装的 usbip-macos 提供；
// 没装时改用伪终端，见 attach_darwin.go。

// toolPath 是 usbip-macos 的命令行，没装时为空。测试可以改。
var toolPath = func() string {
	dirs := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil && os.Geteuid() != 0 {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	for _, dir := range dirs {
		path := filepath.Join(dir, "usbip.app", "Contents", "MacOS", "usbip-macos")
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// DownloadURL 是使用者自行安装 USB/IP 使用端的地址（R-011：usbip-macos 不由 rsagent 分发或下载）。
const DownloadURL = "https://github.com/karstx/usbip-macos/releases"

// Installed 报告系统里有没有 USB/IP 使用端。没有时仍有伪终端可用，但没有 DTR、RTS。
func Installed() bool { return toolPath() != "" }

// ToolVersion 是已安装的 usbip-macos 的版本，读不到时为空。
func ToolVersion() string {
	path := toolPath()
	if path == "" {
		return ""
	}
	plist := filepath.Join(filepath.Dir(filepath.Dir(path)), "Info.plist")
	out, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", plist).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Supported 报告这个系统能不能提供虚拟串口。
func Supported() bool { return true }

// attach 接入一次。装了 usbip-macos 而接不上时报告原因，不悄悄改用伪终端：那样 DTR、RTS 会无声地失效。
func (d *device) attach(ctx context.Context, report func(string, error)) error {
	if !Installed() {
		// 用着伪终端时装上了 usbip-macos，随即换过去
		if err := d.attachPTY(ctx, Installed, report); !errors.Is(err, errLeave) {
			return err
		}
	}
	return d.attachUSB(ctx, report)
}

// attachHost 启动 usbip-macos。设备在它运行期间存在；rsagent 意外退出时连接断开，它也随之退出。
func attachHost(ctx context.Context, port int) (<-chan error, error) {
	cmd := exec.CommandContext(ctx, toolPath(), "-r", "127.0.0.1", "-p", strconv.Itoa(port), "attach", "--busid", busID)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) } // 让它先移除设备
	cmd.WaitDelay = 3 * time.Second
	var out bytes.Buffer
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		return nil, msg.VirtualAttachFailed().With(err)
	}
	exited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		if err != nil {
			if text := strings.TrimSpace(out.String()); text != "" {
				err = errors.New(text)
			}
			err = msg.VirtualAttachFailed().With(err)
		}
		exited <- err
	}()
	return exited, nil
}
