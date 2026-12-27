package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"rsagent/internal/config"
	"rsagent/internal/systs"
)

// tailscaleCmd 管理本机已装的 tailscale（OpenWrt），以及选择网络后端。
func (c *cli) tailscaleCmd() *cobra.Command {
	step := func(use, short string, run func(context.Context, io.Writer) error) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
			ctx, stop := signalContext()
			defer stop()
			return run(ctx, os.Stdout)
		}}
	}
	return group(&cobra.Command{Use: "tailscale", Short: "Manage the system Tailscale used by rsagent"},
		&cobra.Command{Use: "status", Short: "Show the backend and the system Tailscale as JSON", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
			cfg, _, err := config.Load(config.ResolvePaths(c.o.DataDir).ConfigFile)
			if err != nil {
				return err
			}
			return printJSON(struct {
				Backend string     `json:"backend"`
				System  systs.Info `json:"system"`
			}{cfg.Tailscale.EffectiveBackend(), systs.Detect(cfg.Tailscale.Socket())})
		}},
		step("install", "Install, start and configure the firewall", systs.Install),
		step("start", "Start the installed Tailscale and enable it at boot", func(ctx context.Context, w io.Writer) error {
			if err := systs.StartService(ctx, w); err != nil {
				return err
			}
			return systs.EnsureFirewall(ctx, w)
		}),
		step("firewall", "Configure the firewall only", systs.EnsureFirewall),
		step("service", "Create the boot service for an installed Tailscale", systs.InstallService),
		&cobra.Command{
			Use: "backend embedded|system", Short: "Choose the built-in node or the system Tailscale",
			Args: cobra.ExactArgs(1), ValidArgs: []string{config.BackendEmbedded, config.BackendSystem},
			RunE: func(_ *cobra.Command, args []string) error { return c.setBackend(args[0]) },
		},
	)
}

func (c *cli) setBackend(value string) error {
	if value != config.BackendEmbedded && value != config.BackendSystem {
		return fmt.Errorf("backend must be %q or %q", config.BackendEmbedded, config.BackendSystem)
	}
	paths := config.ResolvePaths(c.o.DataDir)
	if err := paths.Ensure(); err != nil {
		return err
	}
	cfg, _, err := config.Load(paths.ConfigFile)
	if err != nil {
		return err
	}
	cfg.Tailscale.Backend = value
	if err := cfg.Save(paths.ConfigFile); err != nil {
		return err
	}
	fmt.Printf("tailscale backend set to %s; restart rsagent to apply\n", value)
	return nil
}
