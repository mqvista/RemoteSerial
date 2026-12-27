package main

import (
	"cmp"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"rsagent/internal/app"
)

func (c *cli) provisionCmd() *cobra.Command {
	var (
		p    app.ProvisionOptions
		tags string
	)
	cmd := &cobra.Command{
		Use: "provision", Short: "Join the tailnet unattended", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p.DataDir, p.Listen = c.o.DataDir, c.o.Listen
			p.AuthKey = cmp.Or(p.AuthKey, os.Getenv("RSAGENT_AUTH_KEY"))
			p.Tags = app.SplitTags(tags)
			p.ControlURLSet = cmd.Flags().Changed("control-url")
			ctx, stop := signalContext()
			defer stop()
			res, err := app.Provision(ctx, p)
			if err != nil {
				return err
			}
			via := ""
			if res.ViaCore {
				via = " (via the running core)"
			}
			fmt.Printf("Joined the tailnet%s: %s  IP %s  %s\n", via, res.Hostname, res.IP, res.DNSName)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&p.AuthKey, "auth-key", "", "auth key or OAuth client secret; may also come from RSAGENT_AUTH_KEY")
	f.StringVar(&tags, "tags", os.Getenv("RSAGENT_TAGS"), "tags to request when joining, comma-separated, e.g. tag:serial-agent")
	f.StringVar(&p.Hostname, "hostname", "", "node name; empty keeps the configured one")
	f.StringVar(&p.ControlURL, "control-url", "", "control server URL; empty for the official one, or your Headscale URL")
	f.DurationVar(&p.Timeout, "timeout", 2*time.Minute, "how long to wait for the node to come online")
	return cmd
}
