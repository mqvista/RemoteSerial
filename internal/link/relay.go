package link

import (
	"errors"
	"io"
	"net"
	"sync/atomic"
	"time"
)

// 双向转发。串口用 Relay（protocol.go），端口转发用 Splice（TCP）与 RelayPackets（UDP，packet.go）。

// KeepAlive 约 25 秒内发现断网或断电的对方，不让它一直占着串口或目标的连接名额。
var KeepAlive = net.KeepAliveConfig{Enable: true, Idle: 10 * time.Second, Interval: 5 * time.Second, Count: 3}

// SetKeepAlive 给连接开保活。外面包着 TLS 或登记用的几层时，找到最里面的 TCP 连接。
// 内置节点与 Tailcat 的连接不能逐条设置，见 ShortenKeepAlive。
func SetKeepAlive(c net.Conn) {
	for c != nil {
		if t, ok := c.(interface {
			SetKeepAliveConfig(net.KeepAliveConfig) error
		}); ok {
			_ = t.SetKeepAliveConfig(KeepAlive)
			return
		}
		w, ok := c.(interface{ NetConn() net.Conn })
		if !ok {
			return
		}
		c = w.NetConn()
	}
}

// CloseWrite 只结束发送的方向；做不到时关闭整条连接。
func CloseWrite(c net.Conn) error {
	if w, ok := c.(interface{ CloseWrite() error }); ok {
		return w.CloseWrite()
	}
	return c.Close()
}

// halfOpen 是一个方向正常结束后，另一个方向没有数据时还留多久。测试时缩短。
var halfOpen = 30 * time.Second

// Splice 双向转发一条 TCP 连接，返回时两边都已关闭。一边正常结束发送时，另一边也只结束这个方向，
// 对方还能把剩下的内容送完；一边出错时两边立即关闭。没有数据但两边都在的连接一直保留，失联由保活发现。
func Splice(a, b net.Conn) {
	defer a.Close()
	defer b.Close()
	var ending atomic.Bool
	done := make(chan error, 2)
	run := func(dst, src net.Conn) {
		err := pump(dst, src, &ending)
		if err == nil {
			ending.Store(true)
			_ = dst.SetReadDeadline(time.Now().Add(halfOpen))
			err = CloseWrite(dst)
		}
		done <- err
	}
	go run(a, b)
	go run(b, a)
	if <-done != nil {
		_ = a.Close()
		_ = b.Close()
	}
	<-done
}

// pump 把 src 转给 dst 直到 src 正常结束（返回 nil）或任一边出错。
func pump(dst, src net.Conn, ending *atomic.Bool) error {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if ending.Load() {
				_ = src.SetReadDeadline(time.Now().Add(halfOpen))
			}
			if _, err := dst.Write(buf[:n]); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
