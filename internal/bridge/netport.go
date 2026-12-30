package bridge

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"
	"time"

	"go.bug.st/serial"

	"rsagent/internal/msg"
	"rsagent/internal/rfc2217"
)

// 网络串口（R-017）：对方没有 rsagent，用 RFC2217 或原始 TCP 把串口开在网络上。这里把一条连接包装成
// serial.Port，桥接的其余部分不必区分。连接断开就是串口断开，由 deviceLoop 重连。

// DialFunc 连接网络串口。
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

const netDialTimeout = 10 * time.Second

// 等对方表明支持 RFC2217 的时限；测试时缩短。
var netAgreeTimeout = 5 * time.Second

type netPort struct {
	*rfc2217.Client

	mu    sync.Mutex
	modem serial.ModemStatusBits
	mode  rfc2217.Mode // 已送出的参数
}

// rawPort 是只传原始数据的网络串口。参数与控制线由对方决定，要求改动时不理会。
type rawPort struct{ net.Conn }

func (rawPort) SetMode(*serial.Mode) error         { return nil }
func (rawPort) SetDTR(bool) error                  { return nil }
func (rawPort) SetRTS(bool) error                  { return nil }
func (rawPort) Break(time.Duration) error          { return nil }
func (rawPort) ResetInputBuffer() error            { return nil }
func (rawPort) ResetOutputBuffer() error           { return nil }
func (rawPort) Drain() error                       { return nil }
func (rawPort) SetReadTimeout(time.Duration) error { return nil }
func (rawPort) GetModemStatusBits() (*serial.ModemStatusBits, error) {
	return &serial.ModemStatusBits{}, nil
}

// openNet 连接 addr；不是 raw 的同时设好参数与控制线。
func openNet(ctx context.Context, dial DialFunc, addr string, raw bool, mode rfc2217.Mode, dtr, rts bool, log *slog.Logger) (serial.Port, error) {
	dctx, cancel := context.WithTimeout(ctx, netDialTimeout)
	defer cancel()
	c, err := dial(dctx, "tcp", addr)
	if err != nil {
		return nil, unreachable(addr, err)
	}
	tuneConn(c)
	if raw {
		return rawPort{c}, nil
	}
	unhook := context.AfterFunc(ctx, func() { _ = c.Close() }) // 桥接停止时不必等到时限
	p := &netPort{}
	err = p.start(c, mode, dtr, rts, log)
	if !unhook() {
		err = ctx.Err()
	}
	if err != nil {
		_ = c.Close()
		if errors.Is(err, rfc2217.ErrUnsupported) {
			return nil, msg.SerialNotRfc2217(addr)
		}
		return nil, unreachable(addr, err)
	}
	return p, nil
}

// unreachable 去掉网络错误里的本机端口：它每次不同，会让同一个原因看起来一直在变。
func unreachable(addr string, err error) error {
	if own := msg.SerialOwnPort(); errors.Is(err, own) {
		return own
	}
	var oe *net.OpError
	if errors.As(err, &oe) {
		err = oe.Err
	}
	return msg.SerialUnreachable(addr).With(err)
}

func (p *netPort) start(c net.Conn, mode rfc2217.Mode, dtr, rts bool, log *slog.Logger) error {
	var err error
	if p.Client, err = rfc2217.NewClient(c, p.setModem); err != nil {
		return err
	}
	p.OnRejected = func(what string, want, got uint32) {
		log.Warn("the network serial port did not accept a parameter", "parameter", what, "want", want, "got", got)
	}
	if err := p.Negotiate(netAgreeTimeout); err != nil {
		return err
	}
	p.mode = mode
	return errors.Join(p.NoFlowControl(), p.Client.SetMode(mode), p.SetLines(dtr, rts), p.WatchModem())
}

func (p *netPort) setModem(m rfc2217.ModemStatus) {
	p.mu.Lock()
	p.modem = serial.ModemStatusBits{CTS: m.CTS, DSR: m.DSR, RI: m.RI, DCD: m.DCD}
	p.mu.Unlock()
}

// GetModemStatusBits 返回对方最近一次通知的状态。
func (p *netPort) GetModemStatusBits() (*serial.ModemStatusBits, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.modem
	return &m, nil
}

// SetMode 只在参数有变化时送出：使用者的四项参数是分开来的，每项都会带着全部参数调用一次。
func (p *netPort) SetMode(m *serial.Mode) error {
	mode := netMode(m)
	p.mu.Lock()
	same := mode == p.mode
	p.mode = mode
	p.mu.Unlock()
	if same {
		return nil
	}
	return p.Client.SetMode(mode)
}

func (p *netPort) Break(d time.Duration) error {
	if err := p.Client.Break(true); err != nil {
		return err
	}
	time.Sleep(d)
	return p.Client.Break(false)
}

func (p *netPort) ResetInputBuffer() error            { return p.Purge(true, false) }
func (p *netPort) ResetOutputBuffer() error           { return p.Purge(false, true) }
func (p *netPort) Drain() error                       { return nil }
func (p *netPort) SetReadTimeout(time.Duration) error { return nil }

// netMode 是 serialMode 的反向。
func netMode(m *serial.Mode) rfc2217.Mode {
	parity := map[serial.Parity]byte{serial.NoParity: 'N', serial.OddParity: 'O', serial.EvenParity: 'E', serial.MarkParity: 'M', serial.SpaceParity: 'S'}
	stop := map[serial.StopBits]float64{serial.OneStopBit: 1, serial.OnePointFiveStopBits: 1.5, serial.TwoStopBits: 2}
	return rfc2217.Mode{Baud: m.BaudRate, DataBits: m.DataBits, Parity: parity[m.Parity], StopBits: stop[m.StopBits]}
}
