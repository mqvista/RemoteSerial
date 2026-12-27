package rfc2217

import (
	"encoding/binary"
	"net"
	"sync"
)

// Client 是 RFC2217 会话的使用端：Read 与 Write 是串口数据，参数与控制线用命令送到远端。
//
// 命令与数据在同一条连接上按次序送达，所以发出即返回，不等回应；远端办不到时只在它的日志里留下记录。
type Client struct {
	decoder
	conn    net.Conn
	onModem func(ModemStatus)
	wmu     sync.Mutex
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
	b := command(cmdSetBaudrate, binary.BigEndian.AppendUint32(nil, uint32(m.Baud)))
	b = append(b, command(cmdSetDatasize, []byte{byte(m.DataBits)})...)
	b = append(b, command(cmdSetParity, []byte{parityToWire(m.Parity)})...)
	return c.send(append(b, command(cmdSetStopsize, []byte{stopToWire(m.StopBits)})...))
}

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
	switch {
	case st == stWill && opt == optComPort:
		return c.send([]byte{iac, do, opt})
	case st == stWill && !known:
		return c.send([]byte{iac, dont, opt})
	case st == stDo && !known:
		return c.send([]byte{iac, wont, opt})
	}
	return nil
}

func (c *Client) handleSub(b []byte) error {
	if len(b) >= 3 && b[0] == optComPort && b[1] == cmdNotifyModem+respOffset && c.onModem != nil {
		v := b[2]
		c.onModem(ModemStatus{CTS: v&0x10 != 0, DSR: v&0x20 != 0, RI: v&0x40 != 0, DCD: v&0x80 != 0})
	}
	return nil
}
