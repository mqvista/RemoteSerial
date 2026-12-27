package deploy

import (
	"net/http"
	"os"
	"runtime"
	"time"

	"os/exec"

	"rsagent/internal/link"
	"rsagent/internal/platform"
	"rsagent/internal/update"
)

// UpdateWay 报告控制端能不能远程升级本机（R-012），取值见 link 包。
func UpdateWay(o Options, canRestart, service bool) string {
	switch {
	case platform.PackageInstalled(procdName) != "":
		return link.UpdatePackage // 没有旧套件可退
	case !canRestart && !service, NeedsElevation(o, ActionUpdateApply) && !isElevated():
		return link.UpdateBlocked // 现场没有人点授权框
	}
	return link.UpdateRemote
}

// BeginTrial 在替换程序之前备份，并启动到期换回旧版本的看守。
func BeginTrial(o Options, service bool, configFile, from string, within time.Duration) error {
	p, _, _, ok := update.PendingBinary(o.DataDir)
	if !ok {
		return updateMissing()
	}
	dir, _ := os.Getwd()
	t := update.Trial{From: from, To: p.Version, Unit: update.SystemdUnit(), Service: service, Exe: o.ExePath, Args: os.Args[1:], Dir: dir, Listen: o.Listen}
	var programs []string
	for _, x := range updateTargets(o) {
		if x.bundle != "" {
			programs = append(programs, x.bundle)
		} else {
			programs = append(programs, x.exe)
		}
	}
	return update.BeginTrial(o.DataDir, t, within, programs, configFile)
}

// WatchTrial 是看守进程的主体。
func WatchTrial(o Options) error {
	return update.WatchTrial(o.DataDir, func(t update.Trial) error { return stopTrial(o, t) }, func(t update.Trial) error { return startTrial(o, t) })
}

func stopTrial(o Options, t update.Trial) error {
	switch {
	case t.Unit != "":
		return exec.Command("systemctl", "stop", t.Unit).Run()
	case t.Service && runtime.GOOS != "darwin":
		return serviceAction(o, ActionServiceStop)
	case t.Service:
		return nil // launchd 只有 root 能停；结束进程后它会自己重新启动
	}
	// 先请它自己退出，串口与托盘图标才收得干净；没有回应的由调用方结束
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Post("http://"+t.Listen+"/api/ui/quit", "application/json", nil)
	if err == nil {
		_ = resp.Body.Close()
		time.Sleep(3 * time.Second)
	}
	return nil
}

func startTrial(o Options, t update.Trial) error {
	switch {
	case t.Unit != "":
		_ = exec.Command("systemctl", "reset-failed", t.Unit).Run() // 反复崩溃后 systemd 会拒绝再启动
		return exec.Command("systemctl", "start", t.Unit).Run()
	case t.Service && runtime.GOOS != "darwin":
		return serviceAction(o, ActionServiceStart)
	case t.Service:
		return nil
	}
	if t.Dir != "" {
		_ = os.Chdir(t.Dir)
	}
	return update.SpawnDetached(t.Exe, t.Args, nil)
}
