package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"rsagent/internal/app"
	"rsagent/internal/buildinfo"
)

// cli 是全局选项，各子命令共用。
type cli struct {
	o app.Options
}

func newRoot() *cobra.Command {
	// cobra 默认拦下从资源管理器双击的启动，而双击正是打开窗口的方式
	cobra.MousetrapHelpText = ""

	c := &cli{}
	root := &cobra.Command{
		Use:   "rsagent",
		Short: "Use serial ports on another computer as if they were here",
		Long: `Use serial ports on another computer as if they were here.

Started without a command, rsagent opens its window on Windows and from the macOS app.

Environment:
  RSAGENT_DATA_DIR   data directory
  RSAGENT_AUTH_KEY   join the tailnet on the first start of run or service when not logged in
  RSAGENT_TAGS       tags to request when joining
  RSAGENT_LANG       UI language (en | zh-TW) when the config does not specify one`,
		Version:       buildinfo.String(),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runtime.GOOS == "windows" || inMacAppBundle() {
				return c.runUI()
			}
			_ = cmd.Help()
			return errNoCommand
		},
	}
	root.SetVersionTemplate("{{.Version}}\n")
	f := root.PersistentFlags()
	f.StringVar(&c.o.DataDir, "data-dir", os.Getenv("RSAGENT_DATA_DIR"), "data directory")
	f.StringVar(&c.o.Listen, "listen", "", "local admin UI address, overrides the config")
	f.StringVar(&c.o.LogLevel, "log-level", "", "debug | info | warn | error, overrides the config")
	root.AddCommand(
		c.uiCmd(), c.runCmd(), c.quitCmd(),
		c.serviceCmd(), c.deployCmd(), c.updateCmd(), c.updateWatchCmd(),
		c.channelCmd(), c.accessCmd(), c.remoteCmd(),
		c.provisionCmd(), c.tailscaleCmd(), c.screenCmd(), c.ctlCmd(),
		&cobra.Command{
			Use: "version", Short: "Print the version", Args: cobra.NoArgs,
			Run: func(*cobra.Command, []string) {
				fmt.Println(buildinfo.String())
				for _, d := range buildinfo.Deps() {
					newer := ""
					if d.Latest != "" {
						newer = " (" + d.Latest + " was available at build time)"
					}
					fmt.Println(d.Name, d.Version+newer)
				}
			},
		},
	)
	return root
}

// errNoCommand 表示没有给出子命令，帮助已经打印。
var errNoCommand = errors.New("a command is required")

// execute 执行一条命令并返回退出码。
func execute(root *cobra.Command, args []string) int {
	root.SetArgs(args)
	cmd, err := root.ExecuteC()
	switch {
	case err == nil:
		return 0
	case inCtl(cmd):
		// LuCI 只读标准输出里的 JSON，参数错误也要这样返回
		printCtl(map[string]string{"error": err.Error()})
		return 1
	case errors.Is(err, errNoCommand):
		return 2
	}
	text := err.Error()
	var api *apiError
	if errors.As(err, &api) {
		text = api.english()
	}
	fmt.Fprintln(os.Stderr, "error:", text)
	return 1
}

// group 是只用来归类的命令。cobra 对没有动作的命令一律打印帮助并返回成功，子命令写错时脚本会以为做完了。
func group(cmd *cobra.Command, sub ...*cobra.Command) *cobra.Command {
	cmd.AddCommand(sub...)
	cmd.Args = cobra.ArbitraryArgs
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath())
		}
		names := []string{}
		for _, s := range cmd.Commands() {
			if s.IsAvailableCommand() {
				names = append(names, s.Name())
			}
		}
		return fmt.Errorf("usage: %s %s", cmd.CommandPath(), strings.Join(names, "|"))
	}
	return cmd
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// table 打印对齐的表格；空的单元格显示为 -。
func table(header string, rows [][]string) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, strings.ReplaceAll(header, " ", "\t"))
	for _, r := range rows {
		for i := range r {
			r[i] = cmp.Or(r[i], "-")
		}
		fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	return w.Flush()
}

// ask 从标准输入读一行秘密或地址；在终端中先显示提示。空行返回空串。
func ask(in *bufio.Reader, prompt string) (string, error) {
	if st, err := os.Stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
		fmt.Fprint(os.Stderr, prompt+": ")
	}
	line, err := in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
