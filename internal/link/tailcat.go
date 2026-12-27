package link

import (
	"os"

	"tailscale.com/envknob"
)

// ShortenKeepAlive 把内置节点与 Tailcat 隧道内 TCP 的保活从默认的两小时缩短到约 40 秒（空闲 10 秒后每 3 秒探测一次，9 次没有回应算断线）。这些连接不能逐条设置保活，
// 只有这个进程级开关；不缩短的话，断网的控制端会一直占着串口。用户自己设过环境变量时不改。
func ShortenKeepAlive() {
	for name, v := range map[string]string{"TS_NETSTACK_KEEPALIVE_IDLE": "10s", "TS_NETSTACK_KEEPALIVE_INTERVAL": "3s"} {
		if os.Getenv(name) == "" {
			envknob.Setenv(name, v)
		}
	}
}
