package web

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// 停止监听时，已打开的页面也要断开。窗口所在的进程把 core 让位给系统服务之后并不退出，留着的推送连接
// 会让页面以为一切照旧，一直停在「正在重新启动」。
func TestStoppingClosesOpenPages(t *testing.T) {
	s := testServer(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx, ln, SourceLocal) }()

	limit, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(limit, "ws://"+ln.Addr().String()+"/ws/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	if _, _, err := c.Read(limit); err != nil {
		t.Fatal(err)
	}
	stop()
	for err == nil {
		_, _, err = c.Read(limit)
	}
	if limit.Err() != nil {
		t.Fatal("the page is still connected to the server that stopped")
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
