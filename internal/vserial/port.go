package vserial

import (
	"context"
	"time"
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
