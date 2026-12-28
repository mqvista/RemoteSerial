package vserial

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"runtime"
	"slices"
	"sync"
	"time"
)

// USB/IP 协议（Linux 内核 Documentation/usb/usbip_protocol.rst），版本 1.1.1。
const (
	usbipVersion = 0x0111
	opImport     = 0x8003
	opList       = 0x8005
	cmdSubmit    = 1
	cmdUnlink    = 2
	retSubmit    = 3
	retUnlink    = 4

	busID    = "1-1"
	devID    = 1<<16 | 1
	maxURB   = 16 << 20
	errPipe  = -32  // 设备不支持的控制请求
	errReset = -104 // 已取消
)

var be = binary.BigEndian

// resendCancelled 表示「取消」意味着那次读取的数据没有交给程序，要重发（R-011 第 6 条）。
// 这是 usbip-win2 的规则；Linux 的 vhci_hcd 会照常交付先到的数据，重发就重复了。
var resendCancelled = runtime.GOOS == "windows"

type urb struct {
	seq  uint32
	size int
}

// session 是系统与设备之间的一次接入。除 wmu 外的字段由 device.mu 保护。
type session struct {
	d      *device
	c      net.Conn
	wmu    sync.Mutex
	closed bool

	reads    []urb // 挂着的数据读取
	notifies []urb // 挂着的状态通知读取
	lastSeq  uint32
	last     []byte // 最近一次读取交出的数据
	lastNote uint32
}

// errListed 表示这条连接只是来问有哪些设备，usbip-macos 接入前会先问一次。
var errListed = errors.New("device list requested")

// serve 处理一条连接：只有一个设备，同一时刻只接一次。
func (d *device) serve(c net.Conn) error {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	head := make([]byte, 8+32)
	if _, err := io.ReadFull(c, head[:8]); err != nil {
		return err
	}
	if be.Uint16(head[2:]) == opList {
		reply := append([]byte{usbipVersion >> 8, usbipVersion & 0xff, 0, 5, 0, 0, 0, 0, 0, 0, 0, 1}, deviceRecord()...)
		if _, err := c.Write(append(reply, 2, 2, 1, 0, 10, 0, 0, 0)); err != nil { // 两个接口的类别
			return err
		}
		return errListed
	}
	if _, err := io.ReadFull(c, head[8:]); err != nil {
		return err
	}
	if be.Uint16(head[2:]) != opImport || string(head[8:8+len(busID)+1]) != busID+"\x00" {
		return errors.New("unexpected USB/IP request")
	}
	s := &session{d: d, c: c}
	d.mu.Lock()
	busy := d.host != nil
	if !busy {
		d.host, d.notify = s, true
	}
	d.mu.Unlock()
	reply := []byte{usbipVersion >> 8, usbipVersion & 0xff, 0, 3, 0, 0, 0, 0}
	if busy {
		reply[7] = 1
		_, _ = c.Write(reply)
		return errors.New("already attached")
	}
	defer s.end()
	if _, err := c.Write(append(reply, deviceRecord()...)); err != nil {
		return err
	}
	_ = c.SetDeadline(time.Time{})
	go s.pump()
	return s.read()
}

func (s *session) end() {
	d := s.d
	d.mu.Lock()
	s.closed, s.reads, s.notifies = true, nil, nil
	d.host = nil
	d.touch(false)
	d.cond.Broadcast()
	d.mu.Unlock()
}

// read 处理系统发来的请求。
func (s *session) read() error {
	d := s.d
	head := make([]byte, 48)
	for {
		if _, err := io.ReadFull(s.c, head); err != nil {
			return err
		}
		cmd, seq, in, ep := be.Uint32(head), be.Uint32(head[4:]), be.Uint32(head[12:]) != 0, be.Uint32(head[16:])
		if cmd == cmdUnlink {
			s.unlink(seq, be.Uint32(head[20:]))
			continue
		}
		size := int(be.Uint32(head[24:]))
		if cmd != cmdSubmit || size < 0 || size > maxURB {
			return errors.New("malformed USB/IP request")
		}
		var data []byte
		if !in && size > 0 {
			data = make([]byte, size)
			if _, err := io.ReadFull(s.c, data); err != nil {
				return err
			}
		}
		d.mu.Lock()
		switch {
		case ep == 0:
			answer, ok := d.control([8]byte(head[40:48]), data)
			switch {
			case !ok:
				s.reply(seq, errPipe, 0, nil)
			case in:
				answer = answer[:min(len(answer), size)]
				s.reply(seq, 0, len(answer), answer)
			default:
				s.reply(seq, 0, len(data), nil)
			}
		case in && ep == epNotify:
			s.notifies = append(s.notifies, urb{seq, size})
			d.cond.Broadcast()
		case in:
			s.reads = append(s.reads, urb{seq, size})
			d.touch(true)
			d.cond.Broadcast()
		default:
			// 送出后才答复，系统等着答复就不会再写，所以队列不必另设上限。这里不能停下来等：
			// 停了就收不到读取请求，两个方向会互相卡死
			if !d.wanted { // 有的程序先写后读
				d.touch(true)
				d.touch(len(s.reads) > 0)
			}
			d.push(op{data: data, from: s, seq: seq})
		}
		d.mu.Unlock()
	}
}

// unlink 处理取消。
func (s *session) unlink(seq, target uint32) {
	d := s.d
	d.mu.Lock()
	defer d.mu.Unlock()
	is := func(u urb) bool { return u.seq == target }
	status := int32(0)
	switch {
	case slices.ContainsFunc(s.reads, is):
		s.reads = slices.DeleteFunc(s.reads, is)
		status = errReset
	case slices.ContainsFunc(s.notifies, is):
		s.notifies = slices.DeleteFunc(s.notifies, is)
		status = errReset
	case slices.ContainsFunc(d.out, func(o op) bool { return o.from == s && o.seq == target }):
		d.out = slices.DeleteFunc(d.out, func(o op) bool { return o.from == s && o.seq == target })
		status = errReset
	case !resendCancelled:
	case target == s.lastSeq && s.last != nil:
		d.in = append(s.last, d.in...)
		s.last = nil
	case target == s.lastNote:
		d.notify = true
	}
	if len(s.reads) == 0 {
		d.touch(false)
	}
	d.cond.Broadcast()
	b := make([]byte, 48)
	be.PutUint32(b, retUnlink)
	be.PutUint32(b[4:], seq)
	be.PutUint32(b[20:], uint32(status))
	s.write(b)
}

// pump 把数据与状态变化交给挂着的读取。
func (s *session) pump() {
	d := s.d
	d.mu.Lock()
	defer d.mu.Unlock()
	for !s.closed {
		switch {
		case len(d.in) > 0 && len(s.reads) > 0:
			u := s.reads[0]
			s.reads = s.reads[1:]
			n := min(u.size, len(d.in))
			data := slices.Clone(d.in[:n])
			d.in = d.in[n:]
			s.lastSeq, s.last = u.seq, data
			d.cond.Broadcast()
			s.reply(u.seq, 0, n, data)
		case d.notify && len(s.notifies) > 0:
			u := s.notifies[0]
			s.notifies = s.notifies[1:]
			d.notify = false
			s.lastNote = u.seq
			note := serialState(d.modem)
			s.reply(u.seq, 0, len(note), note)
		default:
			d.cond.Wait()
		}
	}
}

// reply 回复一次请求，持有 device.mu：答复的次序必须与状态变化的次序一致，否则「取消」的答复可能先于
// 数据到达。
func (s *session) reply(seq uint32, status int32, actual int, data []byte) {
	b := make([]byte, 48, 48+len(data))
	be.PutUint32(b, retSubmit)
	be.PutUint32(b[4:], seq)
	be.PutUint32(b[20:], uint32(status))
	be.PutUint32(b[24:], uint32(actual))
	be.PutUint32(b[32:], 0xffffffff) // 不是等时传输
	s.write(append(b, data...))
}

// write 释放 device.mu 期间写出，写完再取回：系统不读时不能连带卡住另一个方向。
func (s *session) write(b []byte) {
	s.wmu.Lock()
	s.d.mu.Unlock()
	_, _ = s.c.Write(b) // 失败时 read 也会得到错误
	s.wmu.Unlock()
	s.d.mu.Lock()
}
