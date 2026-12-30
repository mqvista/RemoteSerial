package vserial

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

// SerialNumber 是虚拟设备的 USB 序列号。owner 是远端的编号，网络串口为 "local"；同一个串口始终相同，系统据此
// 沿用原来的 COM 号。
func SerialNumber(owner, device string) string {
	sum := sha256.Sum256([]byte(owner + "/" + device))
	return "RS" + strings.ToUpper(hex.EncodeToString(sum[:6]))
}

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
