package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"rsagent/internal/photonicat"
)

// screenCmd 管理外部显示屏上的 rsagent 状态页，目前支持 Photonicat 2 的小屏幕。
func (c *cli) screenCmd() *cobra.Command {
	return group(&cobra.Command{Use: "screen", Short: "Show rsagent on a device's built-in screen"},
		group(&cobra.Command{Use: "photonicat", Short: "RemoteSerial page on the Photonicat 2 screen"},
			&cobra.Command{Use: "status", Short: "Show whether the page is installed, as JSON", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
				return printJSON(photonicat.Status())
			}},
			&cobra.Command{Use: "install", Short: "Add the page", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
				if err := c.setScreen(os.Stdout, true); err != nil {
					return err
				}
				fmt.Println("The RemoteSerial page is on the screen; press the screen button to reach it")
				return nil
			}},
			&cobra.Command{Use: "remove", Short: "Remove the page", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
				if err := c.setScreen(os.Stdout, false); err != nil {
					return err
				}
				fmt.Println("The RemoteSerial page was removed from the screen")
				return nil
			}},
		),
	)
}

// setScreen 增加或移除屏幕上的页面，并开关它读取的状态文件。
func (c *cli) setScreen(log io.Writer, on bool) error {
	change, file, done := photonicat.Remove, "", "removed"
	if on {
		change, file, done = photonicat.Install, photonicat.StatusFile, "added"
	}
	if err := change(log); err != nil {
		return err
	}
	if err := c.setStatusFile(file); err != nil {
		return fmt.Errorf("the screen page was %s, but updating the status file setting failed: %w", done, err)
	}
	return nil
}

// setStatusFile 设置 rsagent 的 statusFile：正在运行时经本机 API 立即生效，否则直接改配置文件。
func (c *cli) setStatusFile(file string) error {
	api, err := c.client()
	if err != nil {
		return err
	}
	if _, err := api.call("PUT", "/api/settings", map[string]any{"statusFile": file}); !errors.Is(err, errAPIDown) {
		return err
	}
	api.cfg.StatusFile = file
	return api.cfg.Save(api.paths.ConfigFile)
}
