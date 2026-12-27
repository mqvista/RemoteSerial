package main

import (
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"

	"rsagent/internal/app"
	"rsagent/internal/buildinfo"
	"rsagent/internal/config"
	"rsagent/internal/update"
)

func (c *cli) runCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use: "run", Short: "Run in the foreground without a window", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return c.runCore() },
	}
	cmd.Flags().BoolVar(&c.o.Console, "console", false, "also write logs to stderr")
	return cmd
}

func (c *cli) runCore() error {
	o := c.o
	ctx, stop := signalContext()
	defer stop()
	update.CleanupApplied(config.ResolvePaths(o.DataDir).DataDir, buildinfo.Version)
	var restart atomic.Bool
	o.Restart = func() { restart.Store(true); stop() }
	o.Quit = stop
	err := app.Run(ctx, o)
	if restart.Load() {
		// Linux 上 exec 原地替换，PID 不变；Windows 上拉起新进程后本进程退出。
		if rerr := update.RestartSelf(); rerr != nil {
			return fmt.Errorf("restart failed: %w", rerr)
		}
	}
	return err
}

func (c *cli) uiCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use: "ui", Short: "Open the window and the tray or menu bar icon", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return c.runUI() },
	}
	// 登录后自动启动时使用
	cmd.Flags().BoolVar(&c.o.Background, "background", false, "show only the icon, not the window")
	return cmd
}

func (c *cli) runUI() error {
	ctx, stop := signalContext()
	defer stop()
	return app.RunUI(ctx, c.o)
}

func (c *cli) quitCmd() *cobra.Command {
	return &cobra.Command{
		Use: "quit", Short: "Quit the instance running on this computer", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return c.quit() },
	}
}

func (c *cli) quit() error {
	paths := config.ResolvePaths(c.o.DataDir)
	listen := "127.0.0.1:7890"
	if cfg, _, err := config.Load(paths.ConfigFile); err == nil {
		listen = cfg.Listen
	}
	if c.o.Listen != "" {
		listen = c.o.Listen
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Post("http://"+listen+"/api/ui/quit", "application/json", nil)
	if err != nil {
		fmt.Println("No running instance on this machine")
		return nil
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the instance refused to quit: HTTP %d (in service mode use rsagent service stop)", resp.StatusCode)
	}
	// 等端口释放
	for i := 0; i < 50; i++ {
		if !localCoreResponds(listen) {
			fmt.Println("Quit")
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	fmt.Println("Quit request sent")
	return nil
}

func localCoreResponds(listen string) bool {
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get("http://" + listen + "/api/version")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// inMacAppBundle 判断程序是否在 .app 包里运行（双击 .app 时没有参数，默认进入 ui）。
func inMacAppBundle() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return strings.Contains(exe, ".app/Contents/MacOS/")
}
