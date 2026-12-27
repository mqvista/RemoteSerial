package main

import (
	"github.com/spf13/cobra"

	"rsagent/internal/deploy"
)

// updateWatchCmd 是远程升级的看守（R-012）：由旧程序的副本运行，新版本到期没有得到确认就换回旧版本。
func (c *cli) updateWatchCmd() *cobra.Command {
	return &cobra.Command{
		Use: "update-watch", Hidden: true, Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			o, err := c.deployOptions()
			if err != nil {
				return err
			}
			return deploy.WatchTrial(o)
		},
	}
}
