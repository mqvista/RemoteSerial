package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"rsagent/internal/msg"
	"rsagent/internal/vserial"
)

// 只用验证过的这一版，换版本要重新做 R-011 的实测。它没有写许可证，所以不随 rsagent 分发，
// 由使用者的电脑直接从作者的发布页下载。测试可以改。
var (
	usbipURL    = "https://github.com/karstx/usbip-macos/releases/download/v0.1.0/usbip-0.1.0.dmg"
	usbipSHA256 = "fec0e423f11ad567398aa45da4ded1d7c2e531c569e5db7f8affc2e91d19aaf1"
)

func drivers() map[string]driver {
	return map[string]driver{ActionUSBIPInstall: {usbipURL, usbipSHA256, "usbip-download.dmg"}}
}

func usbipPackage(o Options) string { return drivers()[ActionUSBIPInstall].path(o) }

func usbipInstall(o Options) error {
	defer os.Remove(usbipPackage(o))
	if vserial.Installed() {
		return nil
	}
	dir, err := appsDir()
	if err != nil {
		return msg.VirtualInstallFailed().With(err)
	}
	if err := FetchDriver(context.Background(), o, ActionUSBIPInstall, func(int64, int64) {}); err != nil {
		return err
	}
	return installUSBIP(usbipPackage(o), dir)
}

// appsDir 是安装的位置：当前用户不能写“应用程序”时用自己的那一个，都不需要管理员授权。
func appsDir() (string, error) {
	const shared = "/Applications"
	if writableDir(shared) {
		return shared, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Applications")
	return dir, os.MkdirAll(dir, 0o700)
}

// installUSBIP 核对下载的映像，把里面的 usbip.app 放进 dir。
func installUSBIP(pkg, dir string) error {
	tmp, err := os.MkdirTemp("", "rsagent-usbip-") // 只有当前用户能进入，核对之后不会被调换
	if err != nil {
		return err
	}
	image, volume := filepath.Join(tmp, "usbip.dmg"), filepath.Join(tmp, "volume")
	// 不用 RemoveAll：映像没能推出时不去碰里面的内容
	defer func() {
		_ = os.Remove(image)
		_ = os.Remove(volume)
		_ = os.Remove(tmp)
	}()
	if err := system("/bin/cp", pkg, image); err != nil {
		return msg.VirtualInstallFailed().With(err)
	}
	f, err := os.Open(image)
	if err != nil {
		return err
	}
	err = checkSum(f, usbipSHA256)
	f.Close()
	if err != nil {
		return err
	}
	if err := os.Mkdir(volume, 0o700); err != nil {
		return err
	}
	if err := system("/usr/bin/hdiutil", "attach", "-quiet", "-nobrowse", "-noautoopen", "-readonly", "-mountpoint", volume, image); err != nil {
		return msg.VirtualInstallFailed().With(err)
	}
	defer func() { _ = system("/usr/bin/hdiutil", "detach", "-quiet", "-force", volume) }()
	// 先复制到旁边再改名：虚拟串口看到它就会使用，不能让它看到复制了一半的
	staging, err := os.MkdirTemp(dir, ".rsagent-usbip-")
	if err != nil {
		return msg.VirtualInstallFailed().With(err)
	}
	defer os.RemoveAll(staging)
	app := filepath.Join(staging, "usbip.app")
	if err := system("/usr/bin/ditto", filepath.Join(volume, "usbip.app"), app); err != nil {
		return msg.VirtualInstallFailed().With(err)
	}
	if err := os.Rename(app, filepath.Join(dir, "usbip.app")); err != nil {
		return msg.VirtualInstallFailed().With(err)
	}
	return nil
}

// usbipRemove 删除 usbip.app；正在使用的虚拟串口随即换回伪终端。
func usbipRemove() error {
	app := vserial.ToolApp()
	if app == "" {
		return nil // 已经没有了
	}
	return os.RemoveAll(app)
}

func system(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		if text := strings.TrimSpace(string(out)); text != "" {
			err = errors.New(text)
		}
		return fmt.Errorf("%s: %w", filepath.Base(name), err)
	}
	return nil
}
