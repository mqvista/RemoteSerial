//go:build !windows && !darwin

package deploy

import (
	"context"
	"os"
	"os/exec"

	"github.com/kardianos/service"

	"rsagent/internal/msg"
)

func isElevated() bool { return os.Geteuid() == 0 }

func fillStatus(st *Status, o Options) {
	st.Elevated = isElevated()
	st.Task = TaskStatus{Supported: false}
	st.Service = serviceStatus(o)
	st.Firewall = FirewallStatus{Supported: false, UDPPort: o.UDPPort}
	st.WebView2 = WebView2Status{Supported: false}
	st.AutoLogo = AutoLogon{Supported: false}
}

// DriverURL 是安装动作要下载的文件，这个系统上没有。
func DriverURL(string) string { return "" }

// FetchDriver 在这个系统上不支持。
func FetchDriver(context.Context, Options, string, func(received, total int64)) error {
	return msg.VirtualUnsupported()
}

func runAction(o Options, action string) error {
	switch action {
	case ActionLoginEnable, ActionLoginDisable:
		return msg.RequestUnknownAction()
	case ActionServiceInstall, ActionServiceRemove, ActionServiceStart, ActionServiceStop, ActionServiceRestart:
		return serviceAction(o, action)
	case ActionUpdateApply:
		return updateApplyAndRestartService(o)
	case ActionTaskInstall, ActionTaskRemove, ActionFirewallAdd, ActionFirewallRemove, ActionWebView2Install, ActionUSBIPInstall, ActionUSBIPRemove, ActionUSBIPDInstall, ActionUSBIPDRemove, ActionUSBBind, ActionUSBUnbind:
		return msg.RequestUnknownAction()
	}
	return msg.RequestUnknownAction()
}

func elevateAndWait(Options, string) error {
	return msg.RequestNeedsRoot()
}

func spawnDetached(o Options, action string, elevate bool) error {
	if elevate {
		return msg.RequestNeedsRoot()
	}
	args := []string{"deploy", action, "--data-dir", o.DataDir}
	if o.Listen != "" {
		args = append(args, "--listen", o.Listen)
	}
	cmd := exec.Command(o.ExePath, args...)
	return cmd.Start()
}

func queryServiceStatus(o Options) (installed, running bool, err error) {
	return queryServiceStatusGeneric(o)
}

// updateServiceBinPath 在 systemd 上重写单元文件即可，没有删除延迟问题。
func updateServiceBinPath(o Options) error {
	svc, err := newControlService(o)
	if err != nil {
		return err
	}
	_ = svc.Uninstall()
	return svc.Install()
}

func platformServiceConfig(Options, *service.Config) {}

func svcStart(_ Options, svc service.Service) error { return svc.Start() }

func svcStop(_ Options, svc service.Service) error { return svc.Stop() }
