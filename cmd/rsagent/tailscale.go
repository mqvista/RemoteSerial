package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"rsagent/internal/config"
	"rsagent/internal/systs"
	"rsagent/internal/tsnode"
)

// tailscaleCmd 选择用内置节点还是本机已安装的 Tailscale，并在 OpenWrt 上管理后者。
func (c *cli) tailscaleCmd() *cobra.Command {
	step := func(use, short string, run func(context.Context, io.Writer) error) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
			ctx, stop := signalContext()
			defer stop()
			return run(ctx, os.Stdout)
		}}
	}
	return group(&cobra.Command{Use: "tailscale", Short: "Use the built-in node or the Tailscale installed on this computer"},
		&cobra.Command{Use: "status", Short: "Show the choice and the installed Tailscale as JSON", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
			cfg, _, err := config.Load(config.ResolvePaths(c.o.DataDir).ConfigFile)
			if err != nil {
				return err
			}
			return printJSON(struct {
				Backend string           `json:"backend"`
				System  systs.Info       `json:"system"`
				Node    tsnode.LocalNode `json:"node"` // 本机已安装的 Tailscale 的节点
			}{cfg.Tailscale.EffectiveBackend(), systs.Detect(cfg.Tailscale.Socket()), tsnode.ProbeLocal(context.Background(), cfg.Tailscale.Socket())})
		}},
		step("install", "OpenWrt: install, start and configure the firewall", systs.Install),
		step("start", "OpenWrt: start the installed Tailscale and enable it at boot", func(ctx context.Context, w io.Writer) error {
			if err := systs.StartService(ctx, w); err != nil {
				return err
			}
			return systs.EnsureFirewall(ctx, w)
		}),
		step("firewall", "OpenWrt: configure the firewall only", systs.EnsureFirewall),
		step("service", "OpenWrt: create the boot service for an installed Tailscale", systs.InstallService),
		&cobra.Command{
			Use: "backend embedded|system", Short: "Choose the built-in node or the installed Tailscale",
			Args: cobra.ExactArgs(1), ValidArgs: []string{config.BackendEmbedded, config.BackendSystem},
			RunE: func(_ *cobra.Command, args []string) error { return c.setBackend(args[0]) },
		},
	)
}

func (c *cli) setBackend(value string) error {
	if value != config.BackendEmbedded && value != config.BackendSystem {
		return fmt.Errorf("backend must be %q or %q", config.BackendEmbedded, config.BackendSystem)
	}
	api, err := c.client()
	if err != nil {
		return err
	}
	if _, err := api.call("PUT", "/api/tailscale/backend", map[string]string{"backend": value}); !errors.Is(err, errAPIDown) {
		return err
	}
	// 没有运行时直接改配置，下次启动生效
	if err := api.paths.Ensure(); err != nil {
		return err
	}
	api.cfg.Tailscale.Backend = value
	return api.cfg.Save(api.paths.ConfigFile)
}
