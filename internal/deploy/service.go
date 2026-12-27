package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/kardianos/service"

	"rsagent/internal/msg"
	"rsagent/internal/platform"
)

// ServiceName 是系统服务的内部名。
const ServiceName = "RemoteSerialAgent"

// ServiceBinary 返回服务使用的程序副本路径。
//
// 服务账户看不到用户的映射盘，也不该依赖用户随手放的位置，所以安装时把程序
// 复制到数据目录下的 bin\ 并用副本注册。更新程序后重新点一次"安装"即可。
//
// OpenWrt 上服务直接用 /usr/bin/rsagent（套件安装的位置），不复制到数据目录（闪存空间有限）。
func ServiceBinary(o Options) string {
	if platform.OpenWrt() {
		return OpenWrtBinary
	}
	name := "rsagent"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(o.DataDir, "bin", name)
}

func serviceArgs(o Options) []string {
	args := []string{"service", "run", "--data-dir", o.DataDir}
	if o.Listen != "" {
		args = append(args, "--listen", o.Listen)
	}
	return args
}

// ServiceConfig 返回 kardianos/service 的配置。
func ServiceConfig(o Options) *service.Config {
	c := &service.Config{
		Name:        ServiceName,
		DisplayName: "RemoteSerial Agent",
		Description: "Remote serial bridge agent: embeds a Tailscale node and exposes local serial ports as TCP services in the tailnet.",
		Executable:  ServiceBinary(o),
		Arguments:   serviceArgs(o),
		Option: service.KeyValue{
			"OnFailure":              "restart",
			"OnFailureDelayDuration": "5s",
			"OnFailureResetPeriod":   10,
			"Restart":                "always", // systemd
			"RestartSec":             5,
		},
	}
	platformServiceConfig(o, c)
	return c
}

// Program 是 kardianos/service 的回调实现，Run 函数由调用方注入（避免 deploy 依赖 app）。
type Program struct {
	RunCore func(ctx context.Context) error
	cancel  context.CancelFunc
	done    chan error
}

// Start 由服务管理器调用，非阻塞。
func (p *Program) Start(s service.Service) error {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.done = make(chan error, 1)
	go func() { p.done <- p.RunCore(ctx) }()
	return nil
}

// Stop 由服务管理器调用。
func (p *Program) Stop(s service.Service) error {
	if p.cancel != nil {
		p.cancel()
	}
	if p.done != nil {
		select {
		case err := <-p.done:
			return err
		case <-time.After(20 * time.Second):
			return errors.New("timed out stopping core")
		}
	}
	return nil
}

type noopProgram struct{}

func (noopProgram) Start(service.Service) error { return nil }
func (noopProgram) Stop(service.Service) error  { return nil }

func newControlService(o Options) (service.Service, error) {
	return service.New(noopProgram{}, ServiceConfig(o))
}

func serviceStatus(o Options) ServiceStatus {
	if platform.OpenWrt() {
		return openwrtServiceStatus(o)
	}
	st := ServiceStatus{Supported: true, Binary: ServiceBinary(o)}
	installed, running, err := queryServiceStatus(o)
	if err != nil {
		st.Detail = err.Error()
	}
	st.Installed = installed
	st.Running = running
	return st
}

// queryServiceStatusGeneric 用 kardianos/service 查询，非 Windows 平台使用。
func queryServiceStatusGeneric(o Options) (installed, running bool, err error) {
	svc, err := newControlService(o)
	if err != nil {
		return false, false, err
	}
	s, err := svc.Status()
	if err != nil {
		if errors.Is(err, service.ErrNotInstalled) || strings.Contains(err.Error(), "not installed") {
			return false, false, nil
		}
		return false, false, err
	}
	return true, s == service.StatusRunning, nil
}

func serviceAction(o Options, action string) error {
	if platform.OpenWrt() {
		return openwrtServiceAction(o, action)
	}
	svc, err := newControlService(o)
	if err != nil {
		return err
	}
	switch action {
	case ActionServiceInstall:
		return serviceInstall(o, svc)
	case ActionServiceRemove:
		_ = svcStop(o, svc)
		if err := svc.Uninstall(); err != nil && !errors.Is(err, service.ErrNotInstalled) {
			return fmt.Errorf("uninstall service: %w", err)
		}
		return nil
	case ActionServiceStart:
		if err := svcStart(o, svc); err != nil {
			return fmt.Errorf("start service: %w", err)
		}
		return nil
	case ActionServiceStop:
		if err := svcStop(o, svc); err != nil {
			return fmt.Errorf("stop service: %w", err)
		}
		return nil
	case ActionServiceRestart:
		_ = svcStop(o, svc)
		// 等服务管理器把旧进程收干净，否则立刻 Start 可能报“服务正在停止”。
		for i := 0; i < 20; i++ {
			if _, running, _ := queryServiceStatus(o); !running {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if err := svcStart(o, svc); err != nil {
			return fmt.Errorf("restart service: %w", err)
		}
		return nil
	}
	return msg.RequestUnknownAction()
}

func serviceInstall(o Options, svc service.Service) error {
	installed := serviceStatus(o).Installed
	if installed {
		_ = svcStop(o, svc)
	}
	if err := copyBinary(o.ExePath, ServiceBinary(o)); err != nil {
		return fmt.Errorf("copy the program to %s: %w", ServiceBinary(o), err)
	}
	fixOwner(o.DataDir, filepath.Dir(ServiceBinary(o)))
	if installed {
		if err := updateServiceBinPath(o); err != nil {
			return fmt.Errorf("update the service path: %w", err)
		}
	} else {
		if err := svc.Install(); err != nil {
			return fmt.Errorf("install service: %w", err)
		}
	}
	if err := svcStart(o, svc); err != nil {
		return msg.DeployStartFailed().With(err)
	}
	return nil
}

// copyBinary 把当前程序复制到服务路径。目标被占用时重试几次。
func copyBinary(src, dst string) error {
	if sameFile(src, dst) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	var lastErr error
	for i := 0; i < 5; i++ {
		lastErr = copyFile(src, dst)
		if lastErr == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return lastErr
}

func sameFile(a, b string) bool {
	ai, err1 := os.Stat(a)
	bi, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ai, bi)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	_ = os.Remove(dst)
	return os.Rename(tmp, dst)
}

// updateApplyAndRestartService 替换程序文件；服务在运行且不是本进程时顺带重启服务。
// 本进程就是服务时（服务模式下由 web 层调用）由调用方另起子进程重启。
func updateApplyAndRestartService(o Options) error {
	replaced, err := updateApply(o)
	if err != nil {
		return err
	}
	sb := ServiceBinary(o)
	if sameFile(sb, o.ExePath) {
		return nil
	}
	for _, t := range replaced {
		if t == sb {
			if st := serviceStatus(o); st.Installed && st.Running {
				return serviceAction(o, ActionServiceRestart)
			}
		}
	}
	return nil
}

// RunAsService 在服务管理器控制下运行 core。
func RunAsService(o Options, runCore func(ctx context.Context) error) error {
	prg := &Program{RunCore: runCore}
	svc, err := service.New(prg, ServiceConfig(o))
	if err != nil {
		return err
	}
	return svc.Run()
}
