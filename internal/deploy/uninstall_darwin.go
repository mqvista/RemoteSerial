package deploy

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"rsagent/internal/config"
	"rsagent/internal/msg"
	"rsagent/internal/update"
	"rsagent/internal/vserial"
)

const bundleID = "com.github.mqvista.rsagent" // 与 deploy/macos/Info.plist 相同

func appStatus(o Options) AppStatus {
	return AppStatus{Supported: true, Bundle: loginBundle(o), CustomData: !defaultData(o)}
}

// defaultData 判断数据目录是不是默认的那一个。自行指定的可能还放着别的东西，不整个删除。
func defaultData(o Options) bool { return o.DataDir == config.DefaultDataDir() }

// Uninstall 移除系统服务、登录后启动、虚拟串口的驱动与 .app，data 为真时连同设置与登录状态。
//
// 只能由菜单栏程序调用：要弹授权框，而且成功之后调用方必须退出。数据目录等本进程退出后才清理，
// 否则退出时的保存又会把它写回来。需要授权的先做，取消授权时什么都没有改；中途失败可以再来一次。
func Uninstall(o Options, data bool) error {
	bundle := update.BundleOf(o.ExePath)
	if bundle == "" || readOnly(bundle) { // 从映像里直接运行时没有可卸载的
		return msg.DeployNoApp()
	}
	if data && !defaultData(o) {
		return msg.DeployCustomData(o.DataDir)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	apps := []string{bundle, bundle + ".old"} // 后者是更新时换下的
	if driver := vserial.ToolApp(); driver != "" {
		apps = append([]string{driver}, apps...) // 本程序放最后，前面失败时还能再试
	}
	var admin, own []string
	if serviceStatus(o).Installed {
		admin = append(admin, deployCommand(o, ActionServiceRemove))
	}
	for _, app := range apps {
		if removable(app) {
			own = append(own, app)
		} else {
			admin = append(admin, "/bin/rm -rf "+shellQuote(app))
		}
	}
	if len(admin) > 0 {
		out, err := exec.Command("osascript", "-e", adminScript(strings.Join(admin, " && "))).CombinedOutput()
		if err != nil {
			return adminError(out, err)
		}
		waitServiceGone()
	}
	if err := loginDisable(); err != nil {
		return err
	}
	return removeApps(own, os.Getpid(), leftovers(o, home, data))
}

// removeApps 删除各个 .app，并在进程 pid 退出后删除 later。.app 删不掉时 later 也保留：程序还在，要能照常使用。
func removeApps(apps []string, pid int, later []string) error {
	cancel, err := removeAfterExit(pid, later) // 先启动，起不来时还能再试
	if err != nil {
		return err
	}
	for _, app := range apps {
		if err := os.RemoveAll(app); err != nil {
			cancel()
			return fmt.Errorf("remove %s: %w", app, err)
		}
	}
	return nil
}

// leftovers 是退出后要清理的：程序自己放的总要清，设置、登录状态与窗口的数据由使用者决定。
func leftovers(o Options, home string, data bool) []string {
	list := []string{filepath.Join(home, ".rsagent")} // 虚拟串口的链接
	if !data {
		return append(list, filepath.Dir(ServiceBinary(o)), update.Dir(o.DataDir), resultPath(o.DataDir))
	}
	lib := filepath.Join(home, "Library")
	return append(list, o.DataDir,
		filepath.Join(lib, "Caches", bundleID),
		filepath.Join(lib, "HTTPStorages", bundleID),
		filepath.Join(lib, "Preferences", bundleID+".plist"),
		filepath.Join(lib, "Saved Application State", bundleID+".savedState"),
		filepath.Join(lib, "WebKit", bundleID))
}

// removeAfterExit 等进程 pid 退出后删除 paths。用系统的 sh，不依赖即将删除的程序。
func removeAfterExit(pid int, paths []string) (cancel func(), err error) {
	const script = `pid=$1; shift; while kill -0 "$pid" 2>/dev/null; do sleep 0.2; done; exec /bin/rm -rf -- "$@"`
	cmd := exec.Command("/bin/sh", append([]string{"-c", script, "rsagent-uninstall", strconv.Itoa(pid)}, paths...)...)
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}, nil
}

// waitServiceGone 等服务进程结束，它停止时还会写数据目录。
func waitServiceGone() {
	for range 100 {
		if _, err := launchctl("print", "system/"+ServiceName); err != nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// removable 判断当前用户能否删除整个 .app：放得进所在目录，而且包是自己的。
func removable(app string) bool {
	fi, err := os.Lstat(app)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid() && writableDir(filepath.Dir(app))
}

func readOnly(path string) bool {
	var st unix.Statfs_t
	return unix.Statfs(path, &st) == nil && st.Flags&unix.MNT_RDONLY != 0
}
