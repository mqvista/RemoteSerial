package vserial

import (
	"context"
	"net"
	"time"

	"rsagent/internal/msg"
)

// Run 让一个虚拟串口一直在系统上，直到 ctx 取消；接入失败或被系统移除时定时重试。
// report 给出系统分配的串口名，或没有串口的原因。
func Run(ctx context.Context, o Options, report func(name string, err error)) {
	d := newDevice(o)
	for ctx.Err() == nil {
		err := d.attach(ctx, report)
		if ctx.Err() != nil {
			return
		}
		d.o.Log.Warn("virtual serial port not available", "err", err)
		report("", err)
		select {
		case <-ctx.Done():
		case <-time.After(retryDelay):
		}
	}
}

// attach 接入一次，设备离开系统时返回。
func (d *device) attach(ctx context.Context, report func(string, error)) error {
	if !Installed() {
		return msg.VirtualNoDriver()
	}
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
	if err := attachHost(ctx, ln.Addr().(*net.TCPAddr).Port); err != nil {
		cancel()
		<-left
		return err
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
		case <-left:
			return msg.VirtualRemoved()
		case <-time.After(300 * time.Millisecond):
		}
	}
	<-left
	return msg.VirtualRemoved()
}
