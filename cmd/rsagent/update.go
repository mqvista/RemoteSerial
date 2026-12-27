package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"rsagent/internal/buildinfo"
	"rsagent/internal/config"
	"rsagent/internal/deploy"
	"rsagent/internal/update"
)

func (c *cli) updateCmd() *cobra.Command {
	var (
		checkOnly, force bool
		manifest         string
	)
	cmd := &cobra.Command{
		Use: "update", Short: "Check for, download and apply an update", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return c.update(checkOnly, force, manifest) },
	}
	f := cmd.Flags()
	f.BoolVar(&checkOnly, "check", false, "only check, do not download")
	f.BoolVar(&force, "force", false, "download and apply even if the version is not newer")
	f.StringVar(&manifest, "url", "", "release manifest URL; empty uses the one in the config")
	return cmd
}

func (c *cli) update(checkOnly, force bool, manifest string) error {
	paths := config.ResolvePaths(c.o.DataDir)
	if err := paths.Ensure(); err != nil {
		return err
	}
	cfg, _, err := config.Load(paths.ConfigFile)
	if err != nil {
		return err
	}
	url := cfg.Update.URL
	if manifest != "" {
		url = manifest
	}
	ctx, stop := signalContext()
	defer stop()

	current := buildinfo.Version
	if force {
		// 强制模式：把当前版本当作最旧，任何清单版本都视为可更新
		current = "0.0.0"
	}
	u := update.New(update.Options{DataDir: paths.DataDir, Current: current, URL: url})
	st, err := u.Check(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("Current version %s, latest %s (%s)\n", buildinfo.Version, st.Latest.Version, st.Latest.PublishedAt)
	if st.Latest.Notes != "" {
		fmt.Println(strings.TrimSpace(st.Latest.Notes))
	}
	if !st.Available {
		fmt.Println("Already up to date")
		return nil
	}
	if checkOnly {
		fmt.Println("A new version is available; run without --check to download and apply it")
		return nil
	}
	if st.Downloaded == nil || st.Downloaded.Version != st.Latest.Version {
		if err := u.StartDownload(ctx); err != nil {
			return err
		}
		for {
			s := u.Status()
			if !s.Downloading {
				if s.Error != "" {
					return fmt.Errorf("download failed: %s", s.Error)
				}
				break
			}
			if s.Total > 0 {
				fmt.Printf("\rDownloading %d / %d KB", s.Received/1024, s.Total/1024)
			} else {
				fmt.Printf("\rDownloading %d KB", s.Received/1024)
			}
			select {
			case <-ctx.Done():
				u.CancelDownload()
				return ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
		fmt.Println()
	}
	st = u.Status()
	fmt.Printf("Downloaded %s, checksum verified\n", st.Downloaded.Version)

	dopts, err := c.deployOptions()
	if err != nil {
		return err
	}
	res := deploy.Execute(dopts, deploy.ActionUpdateApply)
	if !res.OK {
		return fmt.Errorf("applying the update failed: %s", res.Problem.In("en"))
	}
	listen := cfg.Listen
	if c.o.Listen != "" {
		listen = c.o.Listen
	}
	fmt.Printf("Updated to %s. ", st.Downloaded.Version)
	if svc := deploy.GetStatus(dopts).Service; svc.Installed && svc.Running {
		fmt.Println("The service has restarted on the new version.")
	} else if localCoreResponds(listen) {
		fmt.Println("The running instance is still the old version; restart it (quit the tray and run again, or rsagent quit then start it).")
	} else {
		fmt.Println()
	}
	return nil
}
