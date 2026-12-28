package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"

	"rsagent/internal/app"
	"rsagent/internal/config"
	"rsagent/internal/deploy"
	"rsagent/internal/msg"
	"rsagent/internal/update"
)

// deployOptions 把命令行选项换算成部署动作需要的环境。
func (c *cli) deployOptions() (deploy.Options, error) {
	exe, err := os.Executable()
	if err != nil {
		return deploy.Options{}, err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	paths := config.ResolvePaths(c.o.DataDir)
	udp, direct := 41641, 0
	if cfg, _, err := config.Load(paths.ConfigFile); err == nil {
		udp = cfg.Tailscale.UDPPort
		if cfg.Channels.Direct.Enabled {
			direct = cfg.Channels.Direct.Port
		}
	}
	return deploy.Options{ExePath: exe, DataDir: paths.DataDir, Listen: c.o.Listen, UDPPort: udp, DirectPort: direct}, nil
}

func (c *cli) serviceCmd() *cobra.Command {
	action := func(use, short, action string) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
			dopts, err := c.deployOptions()
			if err != nil {
				return err
			}
			return deploy.Run(dopts, action)
		}}
	}
	uninstall := action("uninstall", "Remove the service", deploy.ActionServiceRemove)
	uninstall.Aliases = []string{"remove"}
	return group(&cobra.Command{Use: "service", Short: "Run as a system service"},
		action("install", "Install and start the service", deploy.ActionServiceInstall),
		uninstall,
		action("start", "Start the service", deploy.ActionServiceStart),
		action("stop", "Stop the service", deploy.ActionServiceStop),
		action("restart", "Restart the service", deploy.ActionServiceRestart),
		&cobra.Command{Use: "status", Short: "Show the service status as JSON", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
			dopts, err := c.deployOptions()
			if err != nil {
				return err
			}
			return printJSON(deploy.GetStatus(dopts).Service)
		}},
		&cobra.Command{Use: "run", Short: "Entry point for the service manager", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
			return c.runService()
		}},
	)
}

func (c *cli) runService() error {
	dopts, err := c.deployOptions()
	if err != nil {
		return err
	}
	o := c.o
	o.Mode = "service"
	return deploy.RunAsService(dopts, func(ctx context.Context) error {
		if runtime.GOOS == "windows" {
			return app.Run(ctx, o)
		}
		// macOS 的服务以用户身份运行，没有权限让 launchd 重启自己；systemd 与 procd 重启服务时
		// 又会连带结束发起重启的进程。所以更新后都在本进程内停掉 core，再 exec 新程序，PID 不变，
		// 服务管理器不会察觉。
		cctx, cancel := context.WithCancel(ctx)
		defer cancel()
		var restart atomic.Bool
		o.Restart = func() { restart.Store(true); cancel() }
		err := app.Run(cctx, o)
		if restart.Load() && ctx.Err() == nil {
			if rerr := update.RestartSelf(); rerr != nil {
				return fmt.Errorf("restart failed: %w", rerr)
			}
		}
		return err
	})
}

func (c *cli) deployCmd() *cobra.Command {
	var usb string
	cmd := &cobra.Command{
		Use:       "deploy <action>",
		Short:     "Run one deployment action, or show their status as JSON",
		Long:      "Run one deployment action. Actions that need administrator rights must be started with them.\n\nActions: status, " + strings.Join(deploy.Actions, ", "),
		Args:      cobra.ExactArgs(1),
		ValidArgs: append([]string{"status"}, deploy.Actions...),
		RunE:      func(_ *cobra.Command, args []string) error { return c.deploy(args[0], usb) },
	}
	cmd.Flags().StringVar(&usb, "usb", "", "USB port of the device for usb-bind and usb-unbind, e.g. 2-3")
	return cmd
}

// deploy 执行一个部署动作并把结果写回数据目录，供发起它的界面进程读取。
func (c *cli) deploy(action, usb string) error {
	dopts, err := c.deployOptions()
	if err != nil {
		return err
	}
	dopts.USBBus = usb
	if action == "status" {
		return printJSON(deploy.GetStatus(dopts))
	}
	runErr := deploy.Run(dopts, action)
	_ = deploy.WriteResult(dopts.DataDir, deploy.Result{Action: action, OK: runErr == nil, Problem: msg.ProblemOf(runErr), Time: time.Now()})
	if runErr != nil {
		return fmt.Errorf("%s: %v", action, runErr)
	}
	fmt.Println(action, "done")
	return nil
}
