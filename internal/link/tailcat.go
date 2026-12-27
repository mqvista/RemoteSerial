package link

import (
	"os"

	"tailscale.com/envknob"
)

// ShortenKeepAlive 把 Tailcat 隧道内 TCP 的保活从默认的两小时缩短到 30 秒。隧道里的连接不能逐条设置保活，
// 只有这个进程级开关；不缩短的话，断网的控制端会一直占着串口。用户自己设过环境变量时不改。
func ShortenKeepAlive() {
	for name, v := range map[string]string{"TS_NETSTACK_KEEPALIVE_IDLE": "30s", "TS_NETSTACK_KEEPALIVE_INTERVAL": "10s"} {
		if os.Getenv(name) == "" {
			envknob.Setenv(name, v)
		}
	}
}
