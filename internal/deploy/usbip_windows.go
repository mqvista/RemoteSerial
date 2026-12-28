package deploy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"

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

func drivers() map[string]driver {
	return map[string]driver{
		ActionUSBIPInstall:  {usbipURL, usbipSHA256, "usbip-download.exe"},
		ActionUSBIPDInstall: {usbipdURL, usbipdSHA256, "usbipd-download.msi"},
	}
}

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

func usbipInstall(o Options) error {
	if runtime.GOARCH != "amd64" {
		return msg.VirtualUnsupported()
	}
	return withDriver(o, ActionUSBIPInstall, func(path string) error {
		// 安装程序默认会自动重启电脑
		return runSetup(path, "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/NOCLOSEAPPLICATIONS", "/COMPONENTS=main,client")
	})
}

// withDriver 下载并核对一个安装文件，交给 install，完成后删除。
func withDriver(o Options, action string, install func(path string) error) error {
	if err := FetchDriver(context.Background(), o, action, func(int64, int64) {}); err != nil {
		return err
	}
	d := drivers()[action]
	path := d.path(o)
	defer os.Remove(path)
	// 本进程有管理员权限，而数据目录普通程序也可能能写：校验后一直占住文件直到安装结束，不给人调换的机会
	held, err := holdFile(path)
	if err != nil {
		return err
	}
	defer held.Close()
	if err := checkSum(held, d.sha256); err != nil {
		return err
	}
	return install(path)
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
