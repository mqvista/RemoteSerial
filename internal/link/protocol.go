// Package link 是 Tailcat 与直连两个通道共用的协议：两端都是 rsagent，一条加密连接承载一个目标。
//
// 连接建立后（Tailcat 隧道内的 TCP 流，或直连的 TLS 连接），控制端先发一帧 Hello，被控端认证后回一帧
// Reply；通过后连接上只剩目标的原始数据，不再有任何封装。帧为 4 字节魔数、2 字节大端长度与 JSON。
//
// 目标是管理界面（web，HTTP）、设备清单（watch），或一个设备，设备写作种类加编号（R-010）；种类有
// serial、forward 与 usb。要访问多个目标就开多条连接，不在一条连接里复用。
//
// Tailscale 上的控制端用同一套协议，连接由管理端口的 HTTP 升级而来，对端身份由 tailnet 认定（upgrade.go）。
package link

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// DefaultPort 是直连的默认端口，也是 Tailcat 隧道内的固定端口。
const DefaultPort = 7891

// HandshakeTimeout 限制从连接建立到收到 Reply 的时间。
const HandshakeTimeout = 10 * time.Second

// 目标。
const (
	TargetWeb     = "web"
	TargetWatch   = "watch"   // 设备清单与变化，也用来判断远端是否在线（watch.go）
	TargetSerial  = "serial"  // 串口，编号为桥接 id
	TargetForward = "forward" // 端口转发（R-014）
	TargetUSB     = "usb"     // USB 设备（R-015）
)

// Hello 由控制端发出。Token 只在直连（或用令牌经 Tailcat 接入）时带上。
type Hello struct {
	Name   string `json:"name,omitempty"` // 控制端的电脑名，供被控端显示
	Token  string `json:"token,omitempty"`
	Target string `json:"target"`
	ID     string `json:"id,omitempty"`   // 设备编号，web 时为空
	Form   string `json:"form,omitempty"` // 使用方式：串口为 FormControl 或 FormRaw，端口转发为 FormTCP 或 FormUDP，USB 设备为 FormUSBIP
}

// 串口的使用方式。
const (
	FormControl = "control" // 数据之外还带波特率、控制线（RFC2217 编码）
	FormRaw     = "raw"     // 只有数据，参数用被控端配置的
)

// 端口转发的协议，同配置中的写法。UDP 的数据报见 Packets。
const (
	FormTCP = "tcp"
	FormUDP = "udp"
)

// FormUSBIP 是 USB 设备唯一的使用方式，数据见 internal/usb。
const FormUSBIP = "usbip"

// Code 是被控端拒绝连接的原因，两端按它判断，不看文字。
type Code string

const (
	CodeBadRequest      Code = "BAD_REQUEST"
	CodePairingRequired Code = "PAIRING_REQUIRED" // 已列入待批准，批准后重连即可
	CodeRejected        Code = "REJECTED"         // 刚被拒绝，冷却中
	CodeBlocked         Code = "BLOCKED"
	CodeTokenRequired   Code = "TOKEN_REQUIRED"
	CodeTokenInvalid    Code = "TOKEN_INVALID" // 无效或已吊销
	CodeDeviceNotFound  Code = "DEVICE_NOT_FOUND"
	CodeDeviceStopped   Code = "DEVICE_STOPPED"
	CodeUnsupported     Code = "UNSUPPORTED" // 被控端不认识这种设备或使用方式
	CodeBusy            Code = "BUSY"
	CodeUnreachable     Code = "TARGET_UNREACHABLE" // 端口转发：被控端连不上目标
	CodeDeviceAbsent    Code = "DEVICE_ABSENT"      // USB 设备没有插着
	CodeDeviceFailed    Code = "DEVICE_FAILED"      // 被控端没能接管 USB 设备
)

// Codes 是全部原因，每个都要有界面文字（locales 的 link 组）。
var Codes = []Code{
	CodeBadRequest, CodePairingRequired, CodeRejected, CodeBlocked, CodeTokenRequired,
	CodeTokenInvalid, CodeDeviceNotFound, CodeDeviceStopped, CodeUnsupported, CodeBusy, CodeUnreachable,
	CodeDeviceAbsent, CodeDeviceFailed,
}

// Reply 由被控端发出，Code 为空表示通过。
type Reply struct {
	Code Code `json:"code,omitempty"`
}

// Error 是被控端的明确拒绝，与传输失败区分开。
type Error struct{ Code Code }

func (e *Error) Error() string { return string(e.Code) }

// Final 表示重试没有意义，应停止并告诉用户。
func (e *Error) Final() bool {
	switch e.Code {
	case CodeRejected, CodeBlocked, CodeTokenRequired, CodeTokenInvalid, CodeBadRequest:
		return true
	}
	return false
}

var magic = [4]byte{'R', 'S', 'L', '1'}

const maxFrame = 4 << 10

var errBadFrame = errors.New("link: not a RemoteSerial peer")

// WriteFrame 写出一帧。
func WriteFrame(w io.Writer, v any) error { return writeFrame(w, v, maxFrame) }

func writeFrame(w io.Writer, v any, limit int) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(body) > limit {
		return fmt.Errorf("link: frame too large (%d bytes)", len(body))
	}
	buf := make([]byte, 0, 6+len(body))
	buf = append(buf, magic[:]...)
	buf = binary.BigEndian.AppendUint16(buf, uint16(len(body)))
	_, err = w.Write(append(buf, body...))
	return err
}

// ReadFrame 读入一帧，不会多读帧之后的数据。
func ReadFrame(r io.Reader, v any) error { return readFrame(r, v, maxFrame) }

func readFrame(r io.Reader, v any, limit int) error {
	var head [6]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return err
	}
	n := int(binary.BigEndian.Uint16(head[4:]))
	if [4]byte(head[:4]) != magic || n > limit {
		return errBadFrame
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return errBadFrame
	}
	return nil
}

// Open 在已建立的连接上完成控制端的握手。被控端拒绝时返回 *Error。失败时关闭 c。
func Open(c net.Conn, h Hello) error {
	_ = c.SetDeadline(time.Now().Add(HandshakeTimeout))
	err := WriteFrame(c, h)
	var rep Reply
	if err == nil {
		err = ReadFrame(c, &rep)
	}
	if err == nil && rep.Code != "" {
		err = &Error{rep.Code}
	}
	if err != nil {
		_ = c.Close()
		return err
	}
	return c.SetDeadline(time.Time{})
}

// relayDrain 是一个方向结束后，另一个方向最多还能继续的时间。
const relayDrain = 2 * time.Second

// Relay 双向转发串口的数据，直到两边都结束。一个方向结束时半关闭对端，另一个方向再给 relayDrain 收尾，
// 对端消失时不会留下半开的连接。
func Relay(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		_ = CloseWrite(dst)
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	left := 1
	select {
	case <-done:
		left = 0
	case <-time.After(relayDrain):
	}
	_ = a.Close()
	_ = b.Close()
	if left > 0 {
		<-done
	}
}
