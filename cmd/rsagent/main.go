// rsagent 是远程串口桥接 Agent 的入口。命令行用 cobra：每组子命令一个文件，根命令在 root.go。
package main

import (
	"os"
	"strconv"
	"strings"
	"time"

	"rsagent/internal/shell"
	"rsagent/internal/update"
)

func main() {
	// 由更新流程拉起时，先等旧进程退出，端口和串口才会空出来。
	if v := os.Getenv("RSAGENT_WAIT_PID"); v != "" {
		_ = os.Unsetenv("RSAGENT_WAIT_PID")
		if pid, err := strconv.Atoi(v); err == nil && pid != os.Getpid() {
			update.WaitForExit(pid, 30*time.Second)
		}
	}
	if exe, err := os.Executable(); err == nil {
		update.CleanupOld(exe)
	}

	args := os.Args[1:]
	// 旧版 macOS 从 Finder 启动 .app 时会带上 -psn_ 进程序列号参数
	if len(args) > 0 && strings.HasPrefix(args[0], "-psn_") {
		args = args[1:]
	}
	root := newRoot()
	// 发布版以 windowsgui 子系统构建，没有控制台；在终端里执行非 ui 子命令时接回父进程的控制台。
	if cmd, _, err := root.Find(args); len(args) > 0 && (err != nil || cmd.Name() != "ui") {
		shell.AttachParentConsole()
	}
	os.Exit(execute(root, args))
}
