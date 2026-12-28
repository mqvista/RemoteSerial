// Package usb 把本机的 USB 设备交给远端使用，以及把远端的设备交给本机的系统（R-015）。
//
// 两边都用现成的 USB/IP 实现：Linux 为内核模块，Windows 为 usbipd-win（共享）与 usbip-win2（使用）。它们只与
// 本机的 rsagent 相连，这里在它们与通道之间原样转发。
//
// 通道上先是 312 字节的设备描述（Record，同 USB/IP 接入应答里的那一段），之后是 USB/IP 的请求与应答。描述里的
// 总线号与设备号要原样保留：之后每个请求都带着它们，共享端按它们核对。
package usb

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"regexp"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/msg"
)

// Device 是插在本机上的一个设备。
type Device struct {
	VID    string `json:"vid"`
	PID    string `json:"pid"`
	Serial string `json:"serial,omitempty"`
	Bus    string `json:"bus"` // 所在的插口，如 1-1.4
	Name   string `json:"name"`
	Bound  bool   `json:"-"` // Windows：usbipd-win 已允许共享它
}

// matches 判断是不是配置里的那一个：有序列号的换插口后仍然是，没有的只能按插口认。
func (d Device) matches(c config.USB) bool {
	if d.VID != c.VID || d.PID != c.PID || d.Serial != c.Serial {
		return false
	}
	return c.Serial != "" || d.Bus == c.Bus
}

// find 找出配置里的设备。几个设备的序列号相同时，优先原来的插口。
func find(all []Device, c config.USB) (Device, bool) {
	var hit Device
	ok := false
	for _, d := range all {
		if d.matches(c) && (!ok || d.Bus == c.Bus) {
			hit, ok = d, true
		}
	}
	return hit, ok
}

// Host 是本机的共享端。测试可以换掉。
type Host interface {
	// List 列出可以共享的设备。
	List(ctx context.Context) ([]Device, error)
	// Open 接管一个设备。连接上先读到 Record，之后是 USB/IP 的数据；关闭时把设备还给系统，还完才返回。
	Open(ctx context.Context, d Device) (net.Conn, error)
}

// recoverer 是需要善后的共享端：上次没有正常退出时，设备还留在 USB/IP 手里。
type recoverer interface{ Recover(d Device) }

// ErrBusy 表示设备正由别的程序或别的 USB/IP 使用者占用。
var ErrBusy = errors.New("the USB device is in use")

const (
	recordSize   = 312
	busOffset    = 256
	usbipVersion = 0x0111
	opReqImport  = 0x8003
	opRepImport  = 0x0003
	// 5000 Mbit/s。更快的也按它报：旧的内核不认识更高的，而协议没有区别
	speedSuper = 5
)

var be = binary.BigEndian

// Record 是一个设备的描述，格式同 USB/IP 的 usbip_usb_device。
type Record [recordSize]byte

func (r *Record) bus() string {
	b := r[busOffset : busOffset+32]
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
func (r *Record) devID() uint32 { return be.Uint32(r[288:])<<16 | be.Uint32(r[292:]) }
func (r *Record) speed() uint32 { return be.Uint32(r[296:]) }

// Name 是厂商号与产品号，只供日志。
func (r *Record) Name() string {
	const hex = "0123456789abcdef"
	out := make([]byte, 0, 9)
	for i, b := range r[300:304] {
		if i == 2 {
			out = append(out, ':')
		}
		out = append(out, hex[b>>4], hex[b&15])
	}
	return string(out)
}

// BusID 检查一个插口的写法。它会用在 sysfs 的路径与命令行里，来自对方的也要先过这里。
var busPattern = regexp.MustCompile(`^[0-9]{1,5}-[0-9]{1,5}(\.[0-9]{1,5}){0,6}$`)

// ValidBus 判断插口的写法是否正确。
func ValidBus(s string) bool { return len(s) < 32 && busPattern.MatchString(s) }

// Import 把远端的设备交给本机的系统，阻塞到设备断开，返回时 c 已关闭。attached 在系统接受之后调用。
func Import(ctx context.Context, c net.Conn, attached func()) error {
	defer c.Close()
	defer context.AfterFunc(ctx, func() { _ = c.Close() })()
	var rec Record
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.ReadFull(c, rec[:]); err != nil {
		return msg.UsbDisconnected().With(err)
	}
	_ = c.SetReadDeadline(time.Time{})
	if !ValidBus(rec.bus()) {
		return msg.UsbAttachFailed().With(errors.New("malformed device record"))
	}
	return attach(ctx, c, &rec, attached)
}

// relay 双向转发，任一边结束就都关掉：USB/IP 没有只结束一个方向的情形。
func relay(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	_ = a.Close()
	_ = b.Close()
	<-done
}

// prefixed 先读出 head，再读连接本身。
type prefixed struct {
	net.Conn
	head []byte
	end  func()
}

func (p *prefixed) Read(b []byte) (int, error) {
	if len(p.head) > 0 {
		n := copy(b, p.head)
		p.head = p.head[n:]
		return n, nil
	}
	return p.Conn.Read(b)
}

func (p *prefixed) Close() error {
	err := p.Conn.Close()
	p.end()
	return err
}
