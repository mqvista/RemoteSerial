package vserial

import (
	"cmp"
	"context"
	"errors"
	"net"
	"time"

	"rsagent/internal/msg"
)

// attachUSB 接入一次，设备离开系统时返回。
func (d *device) attachUSB(ctx context.Context, report func(string, error)) error {
	// 随机端口，只在本机；接上之后就不再接受连接
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(ctx, func() { _ = ln.Close() })()
	left := make(chan struct{})
	go func() {
		defer close(left)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			stop := context.AfterFunc(ctx, func() { _ = c.Close() }) // 连接断开，系统随即移除设备
			err = d.serve(c)
			stop()
			if errors.Is(err, errListed) {
				continue
			}
			if err != nil {
				d.o.Log.Debug("virtual serial port connection ended", "err", err)
			}
			d.mu.Lock()
			gone := d.host == nil
			d.mu.Unlock()
			if gone {
				_ = ln.Close()
			}
		}
	}()
	exited, err := attachHost(ctx, ln.Addr().(*net.TCPAddr).Port)
	if err != nil {
		cancel()
		<-left
		return err
	}
	// 设备离开的原因：使用端的进程退出时以它的报错为准，连接总是先断开，所以稍等它一下
	removed := func() error {
		select {
		case err := <-exited:
			return cmp.Or(err, error(msg.VirtualRemoved()))
		case <-time.After(time.Second):
			return msg.VirtualRemoved()
		}
	}
	for wait := time.Now().Add(20 * time.Second); ; {
		name, err := findPort(d.o.Serial)
		if name != "" {
			report(name, nil)
			d.o.Log.Info("virtual serial port ready", "port", name)
			break
		}
		if time.Now().After(wait) {
			cancel()
			<-left
			if err != nil {
				return err
			}
			return msg.VirtualNoPort()
		}
		select {
		case err := <-exited:
			cancel()
			<-left
			return cmp.Or(err, error(msg.VirtualRemoved()))
		case <-left:
			return removed()
		case <-time.After(300 * time.Millisecond):
		}
	}
	<-left
	return removed()
}
