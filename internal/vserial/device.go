// Package vserial 把远端的串口变成本机的一个串口（R-011）。
//
// 它不含驱动：模拟一个标准的 USB 串口设备（CDC-ACM），用 USB/IP 协议交给系统里的 USB/IP 使用端，由系统
// 自带的串口驱动生成 COM 口。usbip.go 是协议，cdc.go 是设备的描述与控制请求，这里是数据与使用状态，
// port.go 与 attach_usbip.go 把设备接到系统上。macOS 上没有 USB/IP 使用端时改用伪终端，见 attach_darwin.go。
//
// 虚拟设备一直接在系统上，远端的串口却只在程序打开 COM 口时才连：一个串口同一时刻只有一个使用者，不能
// 长期占着。CDC-ACM 没有「打开」这个请求，以驱动有没有在读为准：打开后一直有读取挂着，关闭时全部取消。
package vserial

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"time"

	"rsagent/internal/rfc2217"
)

const (
	inLimit    = 256 << 10              // 送往电脑、还没被读走的数据上限，满了就停止读远端
	closeDelay = 500 * time.Millisecond // 读取全部取消后等这么久才算关闭：驱动改参数时也会短暂取消
	flushLimit = 2 * time.Second        // 关闭后送完剩余数据的时限
	retryDelay = 3 * time.Second
)

// Remote 是已经打开的远端串口，*rfc2217.Client 实现它。
type Remote interface {
	io.ReadWriteCloser
	SetMode(rfc2217.Mode) error
	SetLines(dtr, rts bool) error
	Break(on bool) error
}

// Options 是设备的参数。
type Options struct {
	Name   string // 产品名，显示在系统的设备属性里
	Serial string // USB 序列号；不变则系统沿用同一个 COM 号
	// Open 连接远端的串口，程序打开 COM 口时调用；断开后重试时再次调用。
	Open func(ctx context.Context, onModem func(rfc2217.ModemStatus)) (Remote, error)
	// OnUse 报告 COM 口是否被程序打开，以及连接远端的结果。
	OnUse func(open bool, err error)
	Log   *slog.Logger
}

// settings 是电脑一侧设定的参数与控制线。
type settings struct {
	mode     rfc2217.Mode // Baud 为 0 表示还没有设过
	dtr, rts bool
}

// op 是排队送往远端的一件事。数据与参数在同一个队列里，保证先后。
type op struct {
	data []byte
	from *session // 数据送出后向它回复 seq
	seq  uint32
	set  *settings
	brk  *bool
}

type device struct {
	o Options

	mu      sync.Mutex
	cond    *sync.Cond
	host    *session // 接上本设备的系统，未接上时为空
	in      []byte   // 远端 → 电脑
	out     []op     // 电脑 → 远端
	current settings // 电脑最后设定的
	applied settings // 已经从队列取走的，重连时先送它
	modem   byte
	notify  bool // modem 有变化，还没有告诉系统
	wanted  bool // 程序打开着 COM 口
	running bool // use 在运行
	idle    *time.Timer
}

func newDevice(o Options) *device {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.OnUse == nil {
		o.OnUse = func(bool, error) {}
	}
	d := &device{o: o}
	d.cond = sync.NewCond(&d.mu)
	return d
}

// touch 在有读取挂上或全部取消时调用，持有 mu。
func (d *device) touch(reading bool) {
	if d.idle != nil {
		d.idle.Stop()
		d.idle = nil
	}
	if !reading {
		if d.wanted {
			d.idle = time.AfterFunc(closeDelay, d.release)
		}
		return
	}
	if d.wanted {
		return
	}
	d.wanted, d.in = true, nil
	if !d.running {
		d.running = true
		go d.use()
	}
}

// release 认定 COM 口已关闭。
func (d *device) release() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.host != nil && len(d.host.reads) > 0 {
		return
	}
	d.wanted, d.in = false, nil
	d.cond.Broadcast()
}

// push 把一件事排进队列，持有 mu。没有程序在用时只记下参数。
func (d *device) push(o op) {
	if o.set != nil {
		d.current = *o.set
	}
	if !d.running {
		d.take(o)
		return
	}
	d.out = append(d.out, o)
	d.cond.Broadcast()
}

// take 把取出或丢弃的一件事记下来，持有 mu。
func (d *device) take(o op) {
	if o.set != nil {
		d.applied = *o.set
	}
	if o.from != nil {
		o.from.reply(o.seq, 0, len(o.data), nil)
	}
}

func (d *device) pop() op {
	o := d.out[0]
	d.out[0] = op{}
	d.out = d.out[1:]
	d.cond.Broadcast()
	return o
}

// use 在程序打开 COM 口期间保持与远端串口的连接。
func (d *device) use() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// 关闭后留一点时间送完已写入的数据
	go func() {
		for {
			d.mu.Lock()
			for d.wanted && d.running {
				d.cond.Wait()
			}
			running := d.running
			d.mu.Unlock()
			if !running {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(flushLimit):
			}
			d.mu.Lock()
			wanted := d.wanted
			d.mu.Unlock()
			if !wanted {
				cancel()
				return
			}
		}
	}()
	d.o.OnUse(true, nil)
	for {
		r, err := d.o.Open(ctx, d.setModem)
		if err == nil {
			d.o.OnUse(true, nil)
			err = d.relay(ctx, r)
			_ = r.Close()
		}
		d.setModem(rfc2217.ModemStatus{})
		if d.finished() {
			return
		}
		d.o.Log.Info("remote serial port not available", "err", err)
		d.o.OnUse(true, err)
		if d.discard() {
			return
		}
	}
}

// finished 在 COM 口已关闭时结束 use。
func (d *device) finished() bool {
	d.mu.Lock()
	if d.wanted {
		d.mu.Unlock()
		return false
	}
	for len(d.out) > 0 {
		d.take(d.pop())
	}
	if d.wanted { // 回复时放开过 mu，这期间又被打开了
		d.mu.Unlock()
		return false
	}
	d.running = false
	d.cond.Broadcast()
	d.mu.Unlock()
	d.o.OnUse(false, nil)
	return true
}

// discard 在重试前的等待中丢弃写来的数据，与没有接设备的串口一样；COM 口关闭时返回 true。
func (d *device) discard() bool {
	due := false
	t := time.AfterFunc(retryDelay, func() {
		d.mu.Lock()
		due = true
		d.cond.Broadcast()
		d.mu.Unlock()
	})
	defer t.Stop()
	d.mu.Lock()
	for d.wanted && !due {
		for len(d.out) > 0 {
			d.take(d.pop())
		}
		d.cond.Wait()
	}
	d.mu.Unlock()
	return d.finished()
}

// relay 在两个方向传送，直到远端断开，或 COM 口已关闭且数据送完。
func (d *device) relay(ctx context.Context, r Remote) error {
	defer context.AfterFunc(ctx, func() { _ = r.Close() })()
	d.mu.Lock()
	// 打开时系统会连着设几次参数与控制线，只送最后的结果：多余的跳变会让靠 DTR、RTS 复位的板子重启
	for len(d.out) > 0 && d.out[0].set != nil {
		d.take(d.pop())
	}
	first := d.applied
	d.mu.Unlock()
	if first.mode.Baud > 0 {
		if err := r.SetMode(first.mode); err != nil {
			return err
		}
	}
	if err := r.SetLines(first.dtr, first.rts); err != nil {
		return err
	}
	var broken error
	stopped := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 32<<10)
		for {
			n, err := r.Read(buf)
			d.mu.Lock()
			for d.wanted && len(d.in) > inLimit && !stopped {
				d.cond.Wait()
			}
			if d.wanted && n > 0 {
				d.in = append(d.in, buf[:n]...)
			}
			if err != nil {
				broken = err
			}
			d.cond.Broadcast()
			d.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	defer func() {
		_ = r.Close()
		d.mu.Lock()
		stopped = true
		d.cond.Broadcast()
		d.mu.Unlock()
		<-done
	}()
	sent := first
	for {
		d.mu.Lock()
		for len(d.out) == 0 && d.wanted && broken == nil {
			d.cond.Wait()
		}
		if broken != nil || len(d.out) == 0 {
			err := broken
			d.mu.Unlock()
			return err
		}
		o := d.pop()
		d.mu.Unlock()
		var err error
		switch {
		case o.set != nil:
			if o.set.mode != sent.mode && o.set.mode.Baud > 0 {
				err = r.SetMode(o.set.mode)
			}
			if err == nil && (o.set.dtr != sent.dtr || o.set.rts != sent.rts) {
				err = r.SetLines(o.set.dtr, o.set.rts)
			}
			sent = *o.set
		case o.brk != nil:
			err = r.Break(*o.brk)
		default:
			_, err = r.Write(o.data)
		}
		d.mu.Lock()
		d.take(o)
		d.mu.Unlock()
		if err != nil {
			return err
		}
	}
}

// setModem 记下远端的输入控制线，变化时通知系统。CDC-ACM 没有 CTS。
func (d *device) setModem(m rfc2217.ModemStatus) {
	var v byte
	if m.DCD {
		v |= 1
	}
	if m.DSR {
		v |= 2
	}
	if m.RI {
		v |= 8
	}
	d.mu.Lock()
	if v != d.modem {
		d.modem, d.notify = v, true
		d.cond.Broadcast()
	}
	d.mu.Unlock()
}
