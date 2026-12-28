package link

import (
	"bytes"
	"encoding/json"
	"net"
	"sync"
	"time"
)

// watch 目标：被控端有变化时才发一次设备清单；控制端定时发 Ping，被控端回 Pong。两边都据此发现对方失联，
// 长期挂着也几乎没有流量。

// Info 是被控端的概况。
type Info struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	OS      string   `json:"os,omitempty"`
	Devices []Device `json:"devices"`
	// 端口转发另列：0.7.0 的控制端把 Devices 里的都当作串口显示
	Forwards []Forward `json:"forwards,omitempty"`
	USB      []USB     `json:"usb,omitempty"`
	Update   string    `json:"update,omitempty"` // 能不能远程升级，见 UpdateRemote 等；空表示版本太旧，没有这个功能
}

// 远程升级的方式（R-012）。
const (
	UpdateRemote  = "remote"  // 可以，得不到确认时自动换回旧版本
	UpdatePackage = "package" // 可以，由套件管理器安装，不能自动换回
	UpdateBlocked = "blocked" // 替换文件要有人在现场授权
)

// Device 是被控端共享的一个设备。
type Device struct {
	Kind   string `json:"kind"` // 同握手的目标：TargetSerial
	ID     string `json:"id"`
	Name   string `json:"name"`
	Port   string `json:"port,omitempty"`   // 被控端上的名称，如 COM3
	Params string `json:"params,omitempty"` // 如 115200 8N1
	User   string `json:"user,omitempty"`   // 正在使用它的人
	Code   Code   `json:"code,omitempty"`   // 现在不能使用的原因
}

// Forward 是被控端的一条端口转发（R-014）。
type Forward struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"` // FormTCP 或 FormUDP
	Target   string `json:"target"`
	Code     Code   `json:"code,omitempty"` // 现在不能使用的原因
}

// USB 是被控端共享的一个 USB 设备（R-015）。
type USB struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Device string `json:"device"`         // 厂商号:产品号
	Code   Code   `json:"code,omitempty"` // 现在不能使用的原因
}

type watchFrame struct {
	Info *Info `json:"info,omitempty"`
	Ping int64 `json:"ping,omitempty"`
	Pong int64 `json:"pong,omitempty"`
}

const maxWatchFrame = 60 << 10

// 测试时缩短。
var (
	pingEvery    = 15 * time.Second
	watchTimeout = 45 * time.Second // 这么久没有收到任何内容就认为对方失联
	watchPoll    = time.Second
)

const watchWriteTimeout = 10 * time.Second

func sendWatch(c net.Conn, f watchFrame) error {
	_ = c.SetWriteDeadline(time.Now().Add(watchWriteTimeout))
	return writeFrame(c, f, maxWatchFrame)
}

// ServeWatch 是被控端一侧，阻塞到连接结束，返回时 c 已关闭。
func ServeWatch(c net.Conn, info func() Info) {
	pings, done := make(chan int64), make(chan struct{})
	defer close(done)
	defer c.Close()
	go func() {
		defer close(pings)
		for {
			_ = c.SetReadDeadline(time.Now().Add(watchTimeout))
			var f watchFrame
			if readFrame(c, &f, maxFrame) != nil {
				return
			}
			select {
			case pings <- f.Ping:
			case <-done:
				return
			}
		}
	}()
	tick := time.NewTicker(watchPoll)
	defer tick.Stop()
	var last []byte
	for {
		var f watchFrame
		cur := info()
		if data, err := json.Marshal(cur); err == nil && !bytes.Equal(data, last) {
			last, f.Info = data, &cur
			if sendWatch(c, f) != nil {
				return
			}
		}
		select {
		case n, ok := <-pings:
			if !ok || sendWatch(c, watchFrame{Pong: n}) != nil {
				return
			}
		case <-tick.C:
		}
	}
}

// Watch 是控制端一侧，阻塞到连接结束，返回结束的原因，此时 c 已关闭。
func Watch(c net.Conn, onInfo func(Info), onRTT func(time.Duration)) error {
	stop := make(chan struct{})
	defer close(stop)
	defer c.Close()
	var mu sync.Mutex
	var seq int64
	var sent time.Time
	go func() {
		t := time.NewTicker(pingEvery)
		defer t.Stop()
		for {
			mu.Lock()
			seq++
			n := seq
			sent = time.Now()
			mu.Unlock()
			if sendWatch(c, watchFrame{Ping: n}) != nil {
				_ = c.Close()
				return
			}
			select {
			case <-stop:
				return
			case <-t.C:
			}
		}
	}()
	for {
		_ = c.SetReadDeadline(time.Now().Add(watchTimeout))
		var f watchFrame
		if err := readFrame(c, &f, maxWatchFrame); err != nil {
			return err
		}
		if f.Info != nil {
			onInfo(*f.Info)
		}
		if f.Pong != 0 {
			mu.Lock()
			match, rtt := f.Pong == seq, time.Since(sent)
			mu.Unlock()
			if match {
				onRTT(rtt)
			}
		}
	}
}
