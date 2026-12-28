package vserial

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"rsagent/internal/msg"
)

// usbip-win2 的命令行。接入设备不需要管理员权限。
func tool() string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "USBip", "usbip.exe")
}

// DownloadURL 只在要由使用者自行安装的系统上才有。
const DownloadURL = ""

// Installed 报告系统里有没有 USB/IP 使用端。
func Installed() bool {
	_, err := os.Stat(tool())
	return err == nil
}

// Supported 报告这个系统能不能提供虚拟串口。
func Supported() bool { return true }

func (d *device) attach(ctx context.Context, report func(string, error)) error {
	if !Installed() {
		return msg.VirtualNoDriver()
	}
	return d.attachUSB(ctx, report)
}

// attachHost 让系统接入设备。接上之后命令随即结束，设备由驱动保持，所以没有要跟随的进程。
func attachHost(ctx context.Context, port int) (<-chan error, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool(), "-t", strconv.Itoa(port), "attach", "-r", "127.0.0.1", "-b", busID, "--once", "--terse")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if text := strings.TrimSpace(string(out)); text != "" {
			err = errors.New(text)
		}
		return nil, msg.VirtualAttachFailed().With(err)
	}
	return nil, nil
}
