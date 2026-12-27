package deploy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"rsagent/internal/msg"
)

// 虚拟串口的驱动只用验证过的这一版，换版本要重新做 R-011 的实测。
const (
	usbipURL    = "https://github.com/vadimgrn/usbip-win2/releases/download/v.0.9.8.1/USBip-0.9.8.1-x64.exe"
	usbipSHA256 = "38cad6d4432b52d5bb9409d9ad03b72fdffc4ada4cd3a48fbeca1a2752a8518a"
	usbipKey    = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\{199505b0-b93d-4521-a8c7-897818e0205a}_is1`
)

func usbipStatus() USBIPStatus {
	st := USBIPStatus{Supported: runtime.GOARCH == "amd64"}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, usbipKey, registry.QUERY_VALUE)
	if err != nil {
		return st
	}
	defer key.Close()
	st.Installed = true
	st.Version, _, _ = key.GetStringValue("DisplayVersion")
	return st
}

func usbipInstall() error {
	if runtime.GOARCH != "amd64" {
		return msg.VirtualUnsupported()
	}
	dir, err := os.MkdirTemp("", "rsagent-usbip-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "USBip-setup.exe")
	if err := download(usbipURL, path); err != nil {
		return msg.VirtualInstallFailed().With(err)
	}
	// 本进程有管理员权限，而临时目录普通程序也能写：校验后一直占住文件直到安装结束，不给人调换的机会
	held, err := holdFile(path)
	if err != nil {
		return err
	}
	defer held.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, held); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != usbipSHA256 {
		return msg.VirtualBadInstaller()
	}
	// 安装程序默认会自动重启电脑
	return runSetup(path, "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/NOCLOSEAPPLICATIONS", "/COMPONENTS=main,client")
}

func usbipRemove() error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, usbipKey, registry.QUERY_VALUE)
	if err != nil {
		return nil // 已经没有了
	}
	dir, _, err := key.GetStringValue("InstallLocation")
	key.Close()
	if err != nil {
		return err
	}
	return runSetup(filepath.Join(dir, "unins000.exe"), "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART")
}

func runSetup(path string, args ...string) error {
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		return msg.VirtualInstallFailed().With(err)
	}
	return nil
}

// holdFile 打开文件读取，同时不许别的程序改写或删除。
func holdFile(path string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

func download(url, path string) error {
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(resp.Body, 100<<20))
	return errors.Join(err, f.Close())
}
