package rfc2217

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// ErrUnsupported 表示对方没有同意 COM-PORT-OPTION，多半只传原始数据。
var ErrUnsupported = errors.New("the other side did not agree to use RFC2217")

// Client 是 RFC2217 会话的使用端：Read 与 Write 是串口数据，参数与控制线用命令送到远端。
//
// 命令与数据在同一条连接上按次序送达，所以发出即返回，不等回应；远端办不到时只在它的日志里留下记录，
// 设了 OnRejected 的也会得知。
type Client struct {
	decoder
	conn    net.Conn
	onModem func(ModemStatus)
	wmu     sync.Mutex
	offered bool // 对方发来过 WILL COM-PORT-OPTION；这四项只由读的一方使用
	refused bool // 发来过 DONT
	agreed  bool // 支持 COM-PORT-OPTION
	replied bool // 已对它的 WILL 回应 DO

	// OnRejected 在远端采用的参数与要求的不同时调用，可为空，要在第一次 SetMode 之前设定；它在 Read 中执行，不能阻塞。
	OnRejected func(what string, want, got uint32)
	amu        sync.Mutex
	asked      [cmdSetStopsize + 1]request
}

// request 是送出的一项参数。连着改几次时，只有最后一次的回应才能与 want 比较。
type request struct {
	want    uint32
	pending int
}

// NewClient 开始会话。onModem 在远端的输入控制线变化时调用，可为空；它在 Read 中执行，不能阻塞。
func NewClient(conn net.Conn, onModem func(ModemStatus)) (*Client, error) {
	c := &Client{conn: conn, onModem: onModem}
	c.decoder = decoder{r: conn, option: c.handleOption, sub: c.handleSub}
	return c, c.send([]byte{
		iac, will, optComPort,
		iac, will, optBinary, iac, do, optBinary,
		iac, will, optSGA, iac, do, optSGA,
	})
}

// Negotiate 等对方表明支持 COM-PORT-OPTION，要在第一次 Read 之前调用；期间收到的数据留给 Read。
// 过了时限没有表态时返回 ErrUnsupported。对方写了一行文字就断开的（多半是端口已被占用），以这行文字为错误。
//
// DO 是同意。rsagent 的服务端以 DONT 回应、另外自己发出 WILL，两样都有也算。只有 WILL 不算：会回显的原始端口
// 把这里发出的原样送回来，看起来就是这样。
func (c *Client) Negotiate(timeout time.Duration) error {
	_ = c.conn.SetReadDeadline(time.Now().Add(timeout))
	defer func() { _ = c.conn.SetReadDeadline(time.Time{}) }()
	buf := make([]byte, 4096)
	for !c.agreed {
		n, err := c.conn.Read(buf)
		if n > 0 {
			if ferr := c.feed(buf[:n]); ferr != nil {
				return ferr
			}
		}
		if err == nil || c.agreed {
			continue
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return ErrUnsupported
		}
		if text := reason(c.pend); text != "" {
			return errors.New(text)
		}
		if errors.Is(err, io.EOF) {
			return errors.New("the other side closed the connection")
		}
		return err
	}
	return nil
}

// reason 从断开前收到的内容中取出一行可读的文字，不是文字时返回空。
func reason(b []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	line = strings.TrimSpace(line)
	if len(line) > 200 || strings.ContainsFunc(line, func(r rune) bool { return r < ' ' || r > '~' }) {
		return ""
	}
	return line
}

// Close 关闭连接。
func (c *Client) Close() error { return c.conn.Close() }

func (c *Client) send(b []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.conn.Write(b)
	return err
}

// Write 把数据送到远端串口。
func (c *Client) Write(p []byte) (int, error) {
	if err := c.send(escape(make([]byte, 0, len(p)+8), p)); err != nil {
		return 0, err
	}
	return len(p), nil
}

// SetMode 设置远端串口的参数。
func (c *Client) SetMode(m Mode) error {
	parity, stop := parityToWire(m.Parity), stopToWire(m.StopBits)
	c.amu.Lock()
	for cmd, v := range map[byte]uint32{cmdSetBaudrate: uint32(m.Baud), cmdSetDatasize: uint32(m.DataBits), cmdSetParity: uint32(parity), cmdSetStopsize: uint32(stop)} {
		c.asked[cmd] = request{want: v, pending: c.asked[cmd].pending + 1}
	}
	c.amu.Unlock()
	b := command(cmdSetBaudrate, binary.BigEndian.AppendUint32(nil, uint32(m.Baud)))
	b = append(b, command(cmdSetDatasize, []byte{byte(m.DataBits)})...)
	b = append(b, command(cmdSetParity, []byte{parity})...)
	return c.send(append(b, command(cmdSetStopsize, []byte{stop})...))
}

// answered 核对远端对一项参数的回应。
func (c *Client) answered(cmd byte, data []byte) {
	names := [...]string{cmdSetBaudrate: "baud rate", cmdSetDatasize: "data bits", cmdSetParity: "parity", cmdSetStopsize: "stop bits"}
	var got uint32
	for _, b := range data {
		got = got<<8 | uint32(b)
	}
	c.amu.Lock()
	r := &c.asked[cmd]
	if r.pending > 0 {
		r.pending--
	}
	want, last := r.want, r.pending == 0
	c.amu.Unlock()
	if last && want != 0 && got != want && c.OnRejected != nil {
		c.OnRejected(names[cmd], want, got)
	}
}

// NoFlowControl 让远端串口不用流控。留着 XON/XOFF 的话，数据里的 0x11 与 0x13 会被吃掉。
func (c *Client) NoFlowControl() error { return c.send(command(cmdSetControl, []byte{ctlFlowNone})) }

// WatchModem 让远端在任一输入控制线变化时通知。
func (c *Client) WatchModem() error { return c.send(command(cmdSetModemMask, []byte{0xFF})) }

// Purge 清空远端串口的缓冲区。
func (c *Client) Purge(rx, tx bool) error {
	var v byte
	if rx {
		v |= 1
	}
	if tx {
		v |= 2
	}
	if v == 0 {
		return nil
	}
	return c.send(command(cmdPurgeData, []byte{v}))
}

// SetDTR 与 SetRTS 各设一根控制线；要一起变时用 SetLines。
func (c *Client) SetDTR(on bool) error { return c.send(command(cmdSetControl, []byte{dtrWire(on)})) }
func (c *Client) SetRTS(on bool) error { return c.send(command(cmdSetControl, []byte{rtsWire(on)})) }

// SetLines 设置 DTR 与 RTS。本机的 USB 串口两根线同时变，这里只能先后改变，中间的状态不能有别的含义。
// ESP32 等开发板把「DTR 关、RTS 开」当作复位，「DTR 开、RTS 关」当作要进下载模式，都关则取消。所以 DTR 要关时
// 先设 RTS：都关掉时不经过复位，从要进下载模式到复位也不经过都关。
func (c *Client) SetLines(dtr, rts bool) error {
	first, second := command(cmdSetControl, []byte{dtrWire(dtr)}), command(cmdSetControl, []byte{rtsWire(rts)})
	if !dtr {
		first, second = second, first
	}
	return c.send(append(first, second...))
}

// Break 开始或结束 break。
func (c *Client) Break(on bool) error {
	v := byte(ctlBreakOff)
	if on {
		v = ctlBreakOn
	}
	return c.send(command(cmdSetControl, []byte{v}))
}

// handleOption 只回绝不认识的选项；认识的在开始时已经全部声明。
func (c *Client) handleOption(st parseState, opt byte) error {
	known := opt == optComPort || opt == optBinary || opt == optSGA
	if opt == optComPort {
		c.offered = c.offered || st == stWill
		c.refused = c.refused || st == stDont
		c.agreed = c.agreed || st == stDo || c.offered && c.refused
		if c.agreed && c.offered && !c.replied { // 确认之前不回应：回显的话，这个 DO 也会回来，像是对方同意了
			c.replied = true
			return c.send([]byte{iac, do, opt})
		}
	}
	switch {
	case st == stWill && !known:
		return c.send([]byte{iac, dont, opt})
	case st == stDo && !known:
		return c.send([]byte{iac, wont, opt})
	}
	return nil
}

func (c *Client) handleSub(b []byte) error {
	if len(b) < 3 || b[0] != optComPort {
		return nil
	}
	switch cmd := b[1] - respOffset; cmd {
	case cmdNotifyModem:
		if v := b[2]; c.onModem != nil {
			c.onModem(ModemStatus{CTS: v&0x10 != 0, DSR: v&0x20 != 0, RI: v&0x40 != 0, DCD: v&0x80 != 0})
		}
	case cmdSetBaudrate, cmdSetDatasize, cmdSetParity, cmdSetStopsize:
		c.answered(cmd, b[2:])
	}
	return nil
}
