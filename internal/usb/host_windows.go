package usb

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"rsagent/internal/msg"
	"rsagent/internal/vserial"
)

// 共享端是 usbipd-win 的服务，听在 3240；列出设备与允许共享用它的命令行。使用端与虚拟串口共用 usbip-win2。

const usbipdAddr = "127.0.0.1:3240"

// Tool 是 usbipd-win 的命令行，没有安装时为空。
func Tool() string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\usbipd-win`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	dir, _, err := key.GetStringValue("APPLICATIONFOLDER")
	if err != nil || dir == "" {
		return ""
	}
	path := filepath.Join(dir, "usbipd.exe")
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

func CanShare() bool       { return runtime.GOARCH == "amd64" }
func CanUse() bool         { return runtime.GOARCH == "amd64" }
func ShareInstalled() bool { return Tool() != "" }
func UseInstalled() bool   { return vserial.Installed() }

// Run 执行 usbipd-win 的命令，返回标准输出；失败时错误里是它的说明。
func Run(ctx context.Context, args ...string) ([]byte, error) {
	tool := Tool()
	if tool == "" {
		return nil, msg.UsbNoShareTool()
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if text := strings.TrimSpace(stderr.String()); text != "" {
			err = errors.New(text)
		}
		return nil, err
	}
	return out, nil
}

type system struct{ log *slog.Logger }

func (system) List(ctx context.Context) ([]Device, error) {
	out, err := Run(ctx, "state")
	if err != nil {
		return nil, err
	}
	return parseState(out)
}

func (system) Open(ctx context.Context, d Device) (net.Conn, error) {
	fail := func(err error) error { return msg.UsbTakeOverFailed().With(err) }
	if !d.Bound {
		return nil, msg.UsbNotAllowed()
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp", usbipdAddr)
	if err != nil {
		return nil, fail(err)
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	rec, err := requestImport(c, d.Bus)
	if !stop() && err == nil {
		err = context.Cause(ctx)
	}
	if err != nil {
		_ = c.Close()
		if errors.Is(err, ErrBusy) {
			return nil, err
		}
		return nil, fail(err)
	}
	return &prefixed{Conn: c, head: rec[:], end: func() {}}, nil
}

func attach(ctx context.Context, c net.Conn, rec *Record, attached func()) error {
	if !vserial.Installed() {
		return msg.VirtualNoDriver()
	}
	// 随机端口，只在本机，只接一次
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return msg.UsbAttachFailed().With(err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(ctx, func() { _ = ln.Close(); _ = c.Close() })()
	ended := make(chan error, 1)
	go func() {
		local, err := ln.Accept()
		_ = ln.Close()
		if err == nil {
			if err = answerImport(local, rec); err != nil {
				_ = local.Close()
			} else {
				relay(c, local)
			}
		}
		ended <- err
	}()
	if err := vserial.AttachDevice(ctx, ln.Addr().(*net.TCPAddr).Port, rec.bus()); err != nil {
		cancel()
		<-ended
		return err
	}
	_ = ln.Close() // 命令已经结束，不会再有人连
	attached()
	if err := <-ended; err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, io.EOF) {
		return msg.UsbAttachFailed().With(err)
	}
	return nil
}
