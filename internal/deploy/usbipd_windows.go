package deploy

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"rsagent/internal/msg"
	"rsagent/internal/usb"
)

// 共享 USB 设备用的 usbipd-win（R-015），只用验证过的这一版。
const (
	usbipdURL    = "https://github.com/dorssel/usbipd-win/releases/download/v5.3.0/usbipd-win_5.3.0_x64.msi"
	usbipdSHA256 = "1c984914aec944de19b64eff232421439629699f8138e3ddc29301175bc6d938"
	usbipdName   = "usbipd-win"
	uninstallKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`
)

func usbipdStatus() USBIPStatus {
	st := USBIPStatus{Supported: runtime.GOARCH == "amd64", Installed: usb.Tool() != ""}
	if st.Installed {
		_, st.Version = usbipdProduct()
	}
	return st
}

// usbipdProduct 找出已安装的产品编号与版本。
func usbipdProduct() (code, version string) {
	root, err := registry.OpenKey(registry.LOCAL_MACHINE, uninstallKey, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return "", ""
	}
	defer root.Close()
	names, _ := root.ReadSubKeyNames(-1)
	for _, n := range names {
		if !strings.HasPrefix(n, "{") {
			continue
		}
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, uninstallKey+`\`+n, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		name, _, _ := k.GetStringValue("DisplayName")
		version, _, _ = k.GetStringValue("DisplayVersion")
		k.Close()
		if name == usbipdName {
			return n, version
		}
	}
	return "", ""
}

func usbipdInstall(o Options) error {
	if runtime.GOARCH != "amd64" {
		return msg.UsbUnsupported()
	}
	if usb.Tool() != "" {
		return nil // 使用者自己装的，不动它
	}
	return withDriver(o, ActionUSBIPDInstall, func(path string) error {
		// 不装 WSL 与 PowerShell 的部分
		if err := msiexec("/i", path, "/qn", "/norestart", "ADDLOCAL=Server,Drivers"); err != nil {
			return err
		}
		// 它让局域网里的电脑直接连入 3240，没有授权；只有本机的 rsagent 要用，不需要这条规则
		if out, err := runHidden("netsh", "advfirewall", "firewall", "delete", "rule", "name=usbipd"); err != nil {
			return msg.VirtualInstallFailed().With(errors.New(strings.TrimSpace(decodeConsole(out))))
		}
		return nil
	})
}

func usbipdRemove() error {
	code, _ := usbipdProduct()
	if code == "" {
		return nil // 已经没有了
	}
	return msiexec("/x", code, "/qn", "/norestart")
}

func msiexec(args ...string) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(dir, "msiexec.exe"), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 3010 {
		return nil // 装好了，重启电脑后才完全生效
	}
	if err != nil {
		return msg.VirtualInstallFailed().With(err)
	}
	return nil
}

// usbBind 允许或停止共享一个设备。
func usbBind(o Options, on bool) error {
	if !usb.ValidBus(o.USBBus) {
		return msg.UsbNotPlugged()
	}
	verb := "unbind"
	if on {
		verb = "bind"
	}
	_, err := usb.Run(context.Background(), verb, "--busid", o.USBBus)
	return err
}
