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

// Optional 报告没有驱动时能不能建立虚拟串口。
const Optional = false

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

func attachHost(ctx context.Context, port int) (<-chan error, error) {
	return nil, AttachDevice(ctx, port, busID)
}

// AttachDevice 让系统接入本机端口 port 上的设备 bus。接上之后命令随即结束，设备由驱动保持，所以没有要跟随的进程。
func AttachDevice(ctx context.Context, port int, bus string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool(), "-t", strconv.Itoa(port), "attach", "-r", "127.0.0.1", "-b", bus, "--once", "--terse")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if text := strings.TrimSpace(string(out)); text != "" {
			err = errors.New(text)
		}
		return msg.VirtualAttachFailed().With(err)
	}
	return nil
}
