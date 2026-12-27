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

	"go.bug.st/serial/enumerator"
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

// Installed 报告系统里有没有 USB/IP 使用端。
func Installed() bool {
	_, err := os.Stat(tool())
	return err == nil
}

// Supported 报告这个系统能不能提供虚拟串口。
func Supported() bool { return true }

func attachHost(ctx context.Context, port int) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool(), "-t", strconv.Itoa(port), "attach", "-r", "127.0.0.1", "-b", busID, "--once", "--terse")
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

func findPort(serialNumber string) (string, error) {
	ports, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return "", err
	}
	for _, p := range ports {
		if p.IsUSB && strings.EqualFold(p.SerialNumber, serialNumber) {
			return p.Name, nil
		}
	}
	return "", nil
}
