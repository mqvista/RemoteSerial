// Package bridge 把串口桥接到 TCP。每个桥接独占一个串口和一个 TCP 端口。串口可以在本机，也可以在网络上
// （见 netport.go）。
//
// 运行模型：串口在桥接运行期间始终保持打开（设备拔出时等待重插），同一时刻只允许一个客户端。
// 客户端的来源：tailnet 侧的监听（随 Tailscale 节点上线、离线增减，见 setTailnet）、本机端口的监听、
// 网络串口的虚拟串口（virtual.go），以及 Tailcat 与直连通道交来的连接（ServeConn）。双向流量带时间戳记入最近的历史，供
// 网页终端监看，见 tap.go。
package bridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.bug.st/serial"

	"rsagent/internal/config"
	"rsagent/internal/i18n"
	"rsagent/internal/msg"
	"rsagent/internal/rfc2217"
)

// State 是桥接的运行状态。
type State string

const (
	StateDisabled       State = "Disabled"       // 配置为不启用
	StateWaitingNetwork State = "WaitingNetwork" // 节点未运行，无法监听
	StateWaitingDevice  State = "WaitingDevice"  // 串口不存在或被占用，等待重试
	StateListening      State = "Listening"      // 串口已打开，等待客户端
	StateConnected      State = "Connected"      // 有客户端
	StateError          State = "Error"
)

// Status 是桥接状态快照。
type Status struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Port         string    `json:"port"`         // 配置的串口
	ResolvedPort string    `json:"resolvedPort"` // 实际打开的串口
	TCPPort      int       `json:"tcpPort"`
	LocalPort    int       `json:"localPort,omitempty"`
	Mode         string    `json:"mode"`
	Baud         int       `json:"baud"`
	Active       string    `json:"active"`   // 实际生效的参数，如 115200 8N1；不知道时为空
	ParamsBy     string    `json:"paramsBy"` // config | client
	DTR          bool      `json:"dtr"`
	RTS          bool      `json:"rts"`
	Enabled      bool      `json:"enabled"`
	State        State     `json:"state"`
	DeviceOpen   bool      `json:"deviceOpen"`
	Client       string    `json:"client,omitempty"`
	ClientKind   string    `json:"clientKind,omitempty"` // tailnet | local | remote
	ClientSince  time.Time `json:"clientSince,omitzero"`
	FromDevice   int64     `json:"fromDevice"` // 串口 → TCP 字节数
	ToDevice     int64     `json:"toDevice"`   // TCP → 串口 字节数
	// 最近一秒的速率（字节/秒），由 Manager 每秒取样
	RateFromDevice int64         `json:"rateFromDevice"`
	RateToDevice   int64         `json:"rateToDevice"`
	Viewers        int           `json:"viewers"` // 网页终端订阅数
	Capture        CaptureStatus `json:"capture"`
	Problem        *msg.Payload  `json:"problem,omitempty"`
	LastError      string        `json:"lastError,omitempty"` // 与 Problem 相同，现成的文字，供 LuCI 使用

	// 网络串口在本机的虚拟串口，由 Manager 填写
	Virtual        bool         `json:"virtual,omitempty"`
	VirtualPort    string       `json:"virtualPort,omitempty"` // 系统分配的串口名；macOS 上为路径
	VirtualOpen    bool         `json:"virtualOpen,omitempty"`
	VirtualProblem *msg.Payload `json:"virtualProblem,omitempty"`
}

// ListenFunc 创建 TCP 监听，由 tsnet 节点提供。
type ListenFunc func(network, addr string) (net.Listener, error)

// AdmitFunc 认证一条直接连到 tailnet 侧端口的连接，返回此后要用的连接与可读的名称。ok 为假时连接已关闭。
type AdmitFunc func(ctx context.Context, c net.Conn, bridge string) (conn net.Conn, label string, ok bool)

// 客户端的来源。
const (
	kindTailnet = "tailnet"
	kindLocal   = "local"
	kindRemote  = "remote" // 经 Tailcat 或直连通道
)

const (
	deviceRetryInterval = 3 * time.Second
	listenRetryInterval = 5 * time.Second
	keepAlivePeriod     = 10 * time.Second
)

// OpenSerial 打开串口；测试时替换。
var OpenSerial = serial.Open

// Bridge 是一个串口到 TCP 的桥接实例。
type Bridge struct {
	cfg   config.Bridge
	log   *slog.Logger
	admit AdmitFunc
	onChg func()

	mu           sync.Mutex
	writeMu      sync.Mutex // 串行化对 serial.Port 的写入（TCP 客户端与网页终端可能同时写）
	state        State
	resolved     string
	lastErr      error
	port         serial.Port
	active       rfc2217.Mode
	paramsBy     string
	dtr, rts     bool
	client       io.ReadWriteCloser
	clientNet    net.Conn
	clientLabel  string
	clientKind   string // kindTailnet | kindLocal | kindRemote
	clientSince  time.Time
	clientCancel context.CancelFunc
	runCtx       context.Context // 运行期间有效，停止后为 nil
	cancel       context.CancelFunc
	tnCancel     context.CancelFunc // 停止 tailnet 侧的监听
	wg           sync.WaitGroup
	cap          *capture
	holder       func(port, self string) string // 返回已打开该串口的其他桥接名称，由 Manager 设置
	dial         DialFunc                       // 连接网络串口，由 Manager 设置
	wake         chan struct{}                  // 有客户端连上时通知 deviceLoop（OpenOnConnect）
	idleClosed   bool                           // 串口是因为客户端断开而关闭的，不是被拔出（OpenOnConnect）

	fromDevice atomic.Int64
	toDevice   atomic.Int64
	tap        *tap
	rate       rateMeter
}

// rateMeter 记录上次取样的计数，算出最近一个取样周期的速率。
type rateMeter struct {
	mu               sync.Mutex
	at               time.Time
	lastFrom, lastTo int64
	fromRate, toRate int64
}

// sampleRate 取样一次，返回速率是否有变化。
func (b *Bridge) sampleRate(now time.Time) bool {
	from, to := b.fromDevice.Load(), b.toDevice.Load()
	r := &b.rate
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.at.IsZero() {
		r.at, r.lastFrom, r.lastTo = now, from, to
		return false
	}
	secs := now.Sub(r.at).Seconds()
	if secs <= 0 {
		return false
	}
	// 计数器在重新打开时可能归零，这时不算出负速率
	fr, tr := int64(float64(max(from-r.lastFrom, 0))/secs+0.5), int64(float64(max(to-r.lastTo, 0))/secs+0.5)
	changed := fr != r.fromRate || tr != r.toRate
	r.fromRate, r.toRate = fr, tr
	r.at, r.lastFrom, r.lastTo = now, from, to
	return changed
}

func (b *Bridge) rates() (from, to int64) {
	b.rate.mu.Lock()
	defer b.rate.mu.Unlock()
	return b.rate.fromRate, b.rate.toRate
}

func newBridge(cfg config.Bridge, log *slog.Logger, admit AdmitFunc, onChange func()) *Bridge {
	b := &Bridge{
		cfg:      cfg,
		log:      log.With("bridge", cfg.ID),
		admit:    admit,
		onChg:    onChange,
		state:    StateDisabled,
		tap:      newTap(),
		wake:     make(chan struct{}, 1),
		active:   configMode(cfg),
		paramsBy: "config",
		dtr:      true,
		rts:      true,
		dial:     (&net.Dialer{}).DialContext,
	}
	if cfg.Enabled {
		b.state = StateWaitingNetwork
	}
	return b
}

func configMode(cfg config.Bridge) rfc2217.Mode {
	p := byte('N')
	if cfg.Parity != "" {
		p = cfg.Parity[0]
	}
	return rfc2217.Mode{Baud: cfg.Baud, DataBits: cfg.DataBits, Parity: p, StopBits: cfg.StopBits}
}

// Status 返回状态快照。
func (b *Bridge) Status() Status {
	capSt := b.Capture()
	viewers := b.tap.count()
	rateFrom, rateTo := b.rates()
	b.mu.Lock()
	defer b.mu.Unlock()
	active := b.active.String()
	if _, raw := b.cfg.NetAddress(); raw {
		active = "" // 由对方决定，这里不知道
	}
	return Status{
		Capture:        capSt,
		ID:             b.cfg.ID,
		Name:           b.cfg.Name,
		Port:           b.cfg.Port,
		ResolvedPort:   b.resolved,
		TCPPort:        b.cfg.TCPPort,
		LocalPort:      b.cfg.LocalPort,
		Mode:           b.cfg.Mode,
		Baud:           b.cfg.Baud,
		Active:         active,
		ParamsBy:       b.paramsBy,
		DTR:            b.dtr,
		RTS:            b.rts,
		Enabled:        b.cfg.Enabled,
		State:          b.state,
		DeviceOpen:     b.port != nil,
		Client:         b.clientLabel,
		ClientKind:     b.clientKind,
		ClientSince:    b.clientSince,
		FromDevice:     b.fromDevice.Load(),
		ToDevice:       b.toDevice.Load(),
		RateFromDevice: rateFrom,
		RateToDevice:   rateTo,
		Viewers:        viewers,
		LastError:      i18n.Say(b.lastErr),
		Problem:        msg.ProblemOf(b.lastErr),
		Virtual:        b.cfg.Virtual,
	}
}

// Follow 开始监看双向流量，用于网页终端。from 为空时从最近的历史开始，否则接着上次的位置，见 Reader。
func (b *Bridge) Follow(from string) *Reader {
	r := b.tap.follow(from)
	r.closed = b.notify
	b.notify()
	return r
}

// writePort 串行写入串口，避免 TCP 客户端与网页终端并发写同一个 serial.Port。
func (b *Bridge) writePort(p serial.Port, data []byte) (int, error) {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	return p.Write(data)
}

// WriteDevice 直接向串口写入，供网页终端输入使用。
func (b *Bridge) WriteDevice(p []byte) error {
	b.mu.Lock()
	port := b.port
	b.mu.Unlock()
	if port == nil {
		if b.cfg.OpenOnConnect {
			return msg.SerialOpenedOnUse()
		}
		return msg.SerialNotOpen()
	}
	n, err := b.writePort(port, p)
	b.toDevice.Add(int64(n))
	if n > 0 {
		b.captureTx(p[:n])
		b.tap.publish(DirTXWeb, p[:n])
	}
	return err
}

// WriteClient 把网页终端的数据发给当前连接的 TCP 客户端，像是设备输出的一样（RFC2217 模式下照常转义）。
// 不计入串口流量，记入流量历史以便监看。
func (b *Bridge) WriteClient(p []byte) error {
	b.mu.Lock()
	c := b.client
	b.mu.Unlock()
	if c == nil {
		return msg.TrafficNoUser()
	}
	n, err := c.Write(p)
	if n > 0 {
		b.tap.publish(DirRXWeb, p[:n])
	}
	if err != nil {
		b.dropClient(fmt.Sprintf("writing to the client failed: %v", err))
	}
	return err
}

// start 启动桥接的串口循环与各监听。listen 为 nil 表示 Tailscale 节点不在线：只服务本机端口与
// 其他通道，节点上线后由 setTailnet 补上监听。
func (b *Bridge) start(listen ListenFunc) {
	b.mu.Lock()
	if b.cancel != nil {
		b.mu.Unlock()
		b.setTailnet(listen)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.runCtx, b.cancel = ctx, cancel
	b.setStateLocked(StateWaitingDevice, nil)
	b.mu.Unlock()
	b.notify()

	b.wg.Add(1)
	go b.deviceLoop(ctx)
	if b.cfg.LocalPort > 0 {
		b.wg.Add(1)
		go b.listenLoop(ctx, net.Listen, fmt.Sprintf("127.0.0.1:%d", b.cfg.LocalPort), kindLocal)
	}
	b.setTailnet(listen)
}

// setTailnet 让 tailnet 侧的监听与节点状态一致。listen 为 nil 时停止监听并断开经 tailnet 来的客户端，
// 其他来源的客户端不受影响。
func (b *Bridge) setTailnet(listen ListenFunc) {
	b.mu.Lock()
	if b.runCtx == nil {
		b.mu.Unlock()
		return
	}
	if listen != nil {
		if b.tnCancel == nil {
			ctx, cancel := context.WithCancel(b.runCtx)
			b.tnCancel = cancel
			b.wg.Add(1)
			go b.listenLoop(ctx, listen, fmt.Sprintf(":%d", b.cfg.TCPPort), kindTailnet)
		}
		b.mu.Unlock()
		return
	}
	cancel := b.tnCancel
	b.tnCancel = nil
	tailnetClient := b.client != nil && b.clientKind == kindTailnet
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if tailnetClient {
		b.dropClient("Tailscale node went offline")
	}
}

// 现在不能接入的原因，供其他通道在答复对方之前查询。
var (
	ErrStopped   = errors.New("bridge: not running")
	ErrBusy      = errors.New("bridge: in use")
	ErrUnplugged = errors.New("bridge: device not connected")
)

// Ready 报告现在能否接入新的连接，规则与 acceptClient 相同。
func (b *Bridge) Ready() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case b.runCtx == nil:
		return ErrStopped
	case b.cfg.DisconnectOnUnplug && !b.cfg.OpenOnConnect && b.port == nil:
		return ErrUnplugged
	case b.client != nil && b.cfg.ClientPolicy == "reject":
		return ErrBusy
	}
	return nil
}

// ServeConn 接入一条由 Tailcat 或直连通道认证过的连接，label 是对端的可读名称。control 表示带波特率
// 与控制线（RFC2217），与桥接对外的协议设置无关（R-010）。
// 立即返回；连接由桥接持有，断开时关闭 c。桥接没有在运行时返回错误，c 由调用方关闭。
func (b *Bridge) ServeConn(c net.Conn, label string, control bool) error {
	return b.serve(c, kindRemote, label, control)
}

func (b *Bridge) serve(c net.Conn, kind, label string, control bool) error {
	b.mu.Lock()
	ctx := b.runCtx
	if ctx == nil {
		b.mu.Unlock()
		return ErrStopped
	}
	b.wg.Add(1)
	b.mu.Unlock()
	defer b.wg.Done()
	b.acceptClient(ctx, c, kind, label, control)
	return nil
}

// stop 停止桥接并释放串口、监听和客户端。
func (b *Bridge) stop(next State) {
	b.mu.Lock()
	cancel := b.cancel
	b.runCtx, b.cancel, b.tnCancel = nil, nil, nil
	b.mu.Unlock()
	if cancel != nil {
		cancel()
		b.dropClient("bridge stopped")
		b.closePort()
		b.wg.Wait()
		_ = b.StopCapture()
	}
	b.mu.Lock()
	b.setStateLocked(next, nil)
	b.mu.Unlock()
	b.notify()
}

// kick 断开当前客户端。
func (b *Bridge) kick() bool {
	return b.dropClient("disconnected by an administrator")
}

func (b *Bridge) setStateLocked(s State, problem error) {
	b.state = s
	if problem != nil {
		b.lastErr = problem
	}
}

func (b *Bridge) notify() {
	if b.onChg != nil {
		b.onChg()
	}
}

// ---- 串口侧 ----

func (b *Bridge) deviceLoop(ctx context.Context) {
	defer b.wg.Done()
	for ctx.Err() == nil {
		if b.cfg.OpenOnConnect && !b.hasClient() {
			// 没有客户端：不打开串口，等客户端连上
			b.mu.Lock()
			changed := b.state != StateListening
			b.lastErr = nil
			b.setStateLocked(StateListening, nil)
			b.mu.Unlock()
			if changed {
				b.notify()
			}
			select {
			case <-ctx.Done():
				return
			case <-b.wake:
			}
			continue
		}
		if err := b.openPort(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			problem := err
			if isNotFound(err) {
				problem = msg.SerialPortMissing()
			} else if isBusy(err) {
				problem = msg.SerialBusyElsewhere()
				if b.holder != nil {
					if other := b.holder(b.resolvedName(), b.cfg.ID); other != "" {
						problem = msg.SerialBusyShared(b.resolvedName(), other)
					}
				}
			}
			b.mu.Lock()
			changed := b.state != StateWaitingDevice || i18n.Say(b.lastErr) != i18n.Say(problem)
			b.setStateLocked(StateWaitingDevice, problem)
			b.mu.Unlock()
			if changed {
				b.log.Warn("failed to open the serial port", "err", err)
				b.notify()
			}
			if b.cfg.DisconnectOnUnplug {
				b.dropClient("Cannot open the serial port")
			}
			if !b.sleep(ctx) {
				return
			}
			continue
		}

		if b.cfg.OpenOnConnect && !b.hasClient() {
			// 打开期间客户端已经离开（网络串口要等几秒）；之后才离开的由 dropClientConn 关闭
			b.closePort()
			continue
		}
		b.mu.Lock()
		b.lastErr = nil
		if b.client != nil {
			b.setStateLocked(StateConnected, nil)
		} else {
			b.setStateLocked(StateListening, nil)
		}
		b.mu.Unlock()
		b.log.Info("serial port opened", "port", b.resolvedName(), "params", b.activeMode().String())
		b.notify()

		b.readPort(ctx)
		b.closePort()
		if ctx.Err() != nil {
			return
		}
		b.mu.Lock()
		idle := b.idleClosed
		b.idleClosed = false
		b.mu.Unlock()
		if idle {
			b.log.Info("client disconnected; closing the serial port")
			continue
		}
		b.mu.Lock()
		b.setStateLocked(StateWaitingDevice, msg.SerialDisconnected())
		b.mu.Unlock()
		b.log.Warn("serial port disconnected, waiting to reconnect")
		b.notify()
		if b.cfg.DisconnectOnUnplug {
			b.dropClient("Serial device unplugged")
		}
		if !b.sleep(ctx) {
			return
		}
	}
}

// portsSeen 更新空闲的 OpenOnConnect 桥接：设备不在时标为等待设备，插回后恢复。新的连接照常接入，由 deviceLoop 尝试打开。
func (b *Bridge) portsSeen(ports []PortInfo) {
	if !b.cfg.OpenOnConnect || b.cfg.Network() {
		return
	}
	state, problem := StateListening, error(nil)
	if !plugged(b.cfg, ports) {
		state, problem = StateWaitingDevice, msg.SerialPortMissing()
	}
	b.mu.Lock()
	idle := b.runCtx != nil && b.client == nil && b.port == nil && (b.state == StateListening || b.state == StateWaitingDevice)
	changed := idle && b.state != state
	if changed {
		b.lastErr = problem
		b.state = state
	}
	b.mu.Unlock()
	if changed {
		b.notify()
	}
}

// Unavailable 返回串口现在用不了的原因：没有插着，或打不开。与 Ready 不同，设备不在时仍可能接受连接，等它插回。
func (b *Bridge) Unavailable() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.runCtx == nil || b.state != StateWaitingDevice || b.lastErr == nil {
		return nil // 刚启动、还没有试过时不下结论
	}
	switch msg.ProblemOf(b.lastErr).Code {
	case msg.SerialPortMissing().Code, msg.SerialDisconnected().Code, msg.SerialUsbNotFound().Code, msg.SerialUnreachable("").Code:
		return ErrUnplugged
	}
	return b.lastErr
}

// sleep 等待重试间隔；ctx 结束时返回 false。
func (b *Bridge) sleep(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(deviceRetryInterval):
		return true
	}
}

func (b *Bridge) hasClient() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.client != nil
}

func (b *Bridge) openPort(ctx context.Context) error {
	if b.cfg.Network() {
		return b.openNetPort(ctx)
	}
	var held func(string) bool
	if b.holder != nil {
		held = func(port string) bool { return b.holder(port, b.cfg.ID) != "" }
	}
	name, err := resolvePort(b.cfg, held)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.resolved = name // 打开失败时状态也显示实际尝试的串口
	mode := b.active
	dtr, rts := b.dtr, b.rts
	b.mu.Unlock()
	sm, err := serialMode(mode)
	if err != nil {
		return err
	}
	sm.InitialStatusBits = &serial.ModemOutputBits{DTR: dtr, RTS: rts}
	p, err := OpenSerial(name, sm)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.port = p
	b.resolved = name
	b.idleClosed = false
	b.mu.Unlock()
	return nil
}

// openNetPort 连接网络串口。等待期间客户端可能改了参数或控制线，接上后补送。
func (b *Bridge) openNetPort(ctx context.Context) error {
	name := b.cfg.Port
	if b.holder != nil {
		if other := b.holder(name, b.cfg.ID); other != "" {
			return msg.SerialBusyShared(name, other)
		}
	}
	b.mu.Lock()
	b.resolved = name
	mode, dtr, rts := b.active, b.dtr, b.rts
	b.mu.Unlock()
	addr, raw := b.cfg.NetAddress()
	p, err := openNet(ctx, b.dial, addr, raw, mode, dtr, rts, b.log)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.port = p
	b.idleClosed = false
	now, nowDTR, nowRTS := b.active, b.dtr, b.rts
	b.mu.Unlock()
	if now != mode {
		if sm, err := serialMode(now); err == nil {
			_ = p.SetMode(sm)
		}
	}
	if np, ok := p.(*netPort); ok && (nowDTR != dtr || nowRTS != rts) {
		_ = np.SetLines(nowDTR, nowRTS)
	}
	return nil
}

func (b *Bridge) closePort() {
	b.mu.Lock()
	p := b.port
	b.port = nil
	b.mu.Unlock()
	if p != nil {
		_ = p.Close()
	}
}

func (b *Bridge) resolvedName() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.resolved
}

func (b *Bridge) activeMode() rfc2217.Mode {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.active
}

// readPort 把串口数据转发给客户端，并记入流量历史，直到出错或被关闭。
func (b *Bridge) readPort(ctx context.Context) {
	b.mu.Lock()
	p := b.port
	b.mu.Unlock()
	if p == nil {
		return
	}
	buf := make([]byte, 4096)
	for {
		n, err := p.Read(buf)
		if n > 0 {
			data := buf[:n]
			b.fromDevice.Add(int64(n))
			b.captureRx(data)
			b.tap.publish(DirRX, data)
			b.mu.Lock()
			c := b.client
			b.mu.Unlock()
			if c != nil {
				if _, werr := c.Write(data); werr != nil {
					b.dropClient(fmt.Sprintf("writing to the client failed: %v", werr))
				}
			}
		}
		if err != nil {
			// Windows 上 SetCommState（客户端改波特率）会中止挂起的 ReadFile，库把它报成 PortClosed。
			// 串口句柄仍由我们持有且控制线还能读到，就当作瞬时错误继续读，不要把设备判成断开。
			var pe *serial.PortError
			if errors.As(err, &pe) && pe.Code() == serial.PortClosed && b.holdsPort(p) {
				if _, serr := p.GetModemStatusBits(); serr == nil {
					b.log.Debug("serial read was interrupted and resumed", "err", err)
					continue
				}
			}
			if ctx.Err() == nil && !errors.Is(err, io.EOF) {
				b.log.Debug("serial read ended", "err", err)
			}
			return
		}
	}
}

func (b *Bridge) holdsPort(p serial.Port) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.port == p
}

// ---- rfc2217.Port 实现 ----

// GetMode 返回当前生效的参数。
func (b *Bridge) GetMode() rfc2217.Mode { return b.activeMode() }

// SetMode 由 RFC2217 客户端调用，修改串口参数。
func (b *Bridge) SetMode(m rfc2217.Mode) error {
	sm, err := serialMode(m)
	if err != nil {
		return err
	}
	b.mu.Lock()
	p := b.port
	b.mu.Unlock()
	if p != nil {
		if err := p.SetMode(sm); err != nil {
			return err
		}
	}
	b.mu.Lock()
	changed := b.active != m
	b.active = m
	b.paramsBy = "client"
	b.mu.Unlock()
	if changed {
		b.log.Info("client changed serial parameters", "params", m.String())
	}
	return nil
}

// SetDTR 设置 DTR。
func (b *Bridge) SetDTR(on bool) error {
	b.mu.Lock()
	p := b.port
	b.dtr = on
	b.mu.Unlock()
	if p == nil {
		return msg.SerialNotOpen()
	}
	return p.SetDTR(on)
}

// SetRTS 设置 RTS。
func (b *Bridge) SetRTS(on bool) error {
	b.mu.Lock()
	p := b.port
	b.rts = on
	b.mu.Unlock()
	if p == nil {
		return msg.SerialNotOpen()
	}
	return p.SetRTS(on)
}

// DTR 返回最近设置的 DTR。
func (b *Bridge) DTR() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.dtr
}

// RTS 返回最近设置的 RTS。
func (b *Bridge) RTS() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rts
}

// Break 发送 break 信号。
func (b *Bridge) Break(d time.Duration) error {
	b.mu.Lock()
	p := b.port
	b.mu.Unlock()
	if p == nil {
		return msg.SerialNotOpen()
	}
	return p.Break(d)
}

// Purge 清空缓冲区。
func (b *Bridge) Purge(rx, tx bool) error {
	b.mu.Lock()
	p := b.port
	b.mu.Unlock()
	if p == nil {
		return msg.SerialNotOpen()
	}
	var err error
	if rx {
		err = p.ResetInputBuffer()
	}
	if tx {
		if e := p.ResetOutputBuffer(); e != nil && err == nil {
			err = e
		}
	}
	return err
}

// ModemStatus 读取输入控制线。
func (b *Bridge) ModemStatus() (rfc2217.ModemStatus, error) {
	b.mu.Lock()
	p := b.port
	b.mu.Unlock()
	if p == nil {
		return rfc2217.ModemStatus{}, msg.SerialNotOpen()
	}
	bits, err := p.GetModemStatusBits()
	if err != nil {
		return rfc2217.ModemStatus{}, err
	}
	return rfc2217.ModemStatus{CTS: bits.CTS, DSR: bits.DSR, RI: bits.RI, DCD: bits.DCD}, nil
}

// restoreConfigMode 客户端断开后恢复配置的参数，并把 DTR/RTS 拉回默认的高电平。
func (b *Bridge) restoreConfigMode() {
	b.mu.Lock()
	changedMode := b.paramsBy == "client"
	changedLines := !b.dtr || !b.rts
	if !changedMode && !changedLines {
		b.mu.Unlock()
		return
	}
	b.active = configMode(b.cfg)
	b.paramsBy = "config"
	b.dtr, b.rts = true, true
	p := b.port
	m := b.active
	b.mu.Unlock()
	if p != nil {
		if changedMode {
			if sm, err := serialMode(m); err == nil {
				if err := p.SetMode(sm); err != nil {
					b.log.Debug("failed to restore the configured parameters", "err", err)
				}
			}
		}
		if changedLines {
			_ = p.SetDTR(true)
			_ = p.SetRTS(true)
		}
	}
	b.log.Info("restored the configured serial parameters", "params", m.String())
	b.notify()
}

// ---- TCP 侧 ----

// listenLoop 监听直到 ctx 取消，失败后定时重试。
func (b *Bridge) listenLoop(ctx context.Context, listen ListenFunc, addr, kind string) {
	defer b.wg.Done()
	for ctx.Err() == nil {
		ln, err := listen("tcp", addr)
		if err != nil {
			b.mu.Lock()
			b.setStateLocked(StateError, msg.ConfigListenFailed(strings.TrimPrefix(addr[strings.LastIndex(addr, ":"):], ":")).With(err))
			b.mu.Unlock()
			b.log.Error("TCP listen failed", "kind", kind, "addr", addr, "err", err)
			b.notify()
			select {
			case <-ctx.Done():
				return
			case <-time.After(listenRetryInterval):
			}
			continue
		}
		unhook := context.AfterFunc(ctx, func() { _ = ln.Close() })
		b.listenOK()
		b.log.Info("TCP listening", "kind", kind, "addr", addr)

		for {
			c, err := ln.Accept()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				b.log.Warn("failed to accept a connection", "kind", kind, "err", err)
				break
			}
			label := c.RemoteAddr().String()
			if kind != kindLocal && b.admit != nil {
				var ok bool
				if c, label, ok = b.admit(ctx, c, b.cfg.ID); !ok {
					continue
				}
			}
			b.acceptClient(ctx, c, kind, label, b.cfg.Mode == "rfc2217")
		}
		unhook()
		_ = ln.Close()
		select {
		case <-ctx.Done():
			return
		case <-time.After(listenRetryInterval):
		}
	}
}

// listenOK 在监听成功后清除此前监听失败留下的错误状态。
func (b *Bridge) listenOK() {
	b.mu.Lock()
	recovered := b.state == StateError
	if recovered {
		b.lastErr = nil
		switch {
		case b.client != nil && b.port != nil:
			b.state = StateConnected
		case b.port != nil || b.cfg.OpenOnConnect:
			b.state = StateListening
		default:
			b.state = StateWaitingDevice
		}
	}
	b.mu.Unlock()
	if recovered {
		b.notify()
	}
}

// acceptClient 按占用策略接入一条连接，之后由 serveClient 转发。
func (b *Bridge) acceptClient(ctx context.Context, c net.Conn, kind, label string, control bool) {
	// 给直接用 TCP 连端口的人看的一行原因；其他通道已在握手时说明，数据流里不能混入文字
	deny := func(reason string) {
		if kind != kindRemote {
			_, _ = c.Write([]byte("rsagent: " + reason + "\r\n"))
		}
		_ = c.Close()
	}
	b.mu.Lock()
	if b.cfg.DisconnectOnUnplug && !b.cfg.OpenOnConnect && b.port == nil {
		b.mu.Unlock()
		b.log.Info("serial device not present; rejecting the new connection", "new", label)
		deny("device not connected")
		return
	}
	if b.client != nil {
		if b.cfg.ClientPolicy == "reject" {
			b.mu.Unlock()
			b.log.Info("a client is already connected; rejecting the new connection", "new", label)
			deny("port busy")
			return
		}
		b.mu.Unlock()
		b.dropClient("replaced by a new connection")
		b.mu.Lock()
	}
	tuneConn(c)

	var client io.ReadWriteCloser = c
	mode := "raw"
	if control {
		mode = "rfc2217"
		srv := rfc2217.NewServer(c, b, b.log)
		srv.OnChange = b.notify
		b.mu.Unlock()
		if err := srv.Start(); err != nil {
			b.log.Warn("RFC2217 negotiation send failed", "err", err)
			_ = c.Close()
			return
		}
		b.mu.Lock()
		client = srv
	}

	// 放锁期间（replace 断开旧连接或 RFC2217 协商）桥接可能已停止，或有另一个新连接抢先接入。
	if ctx.Err() != nil {
		b.mu.Unlock()
		_ = c.Close()
		return
	}
	for b.client != nil {
		if b.cfg.ClientPolicy == "reject" {
			b.mu.Unlock()
			b.log.Info("a client is already connected; rejecting the new connection", "new", label)
			deny("port busy")
			return
		}
		prev := b.client
		b.mu.Unlock()
		b.dropClientConn(prev, "replaced by a new connection")
		b.mu.Lock()
		if ctx.Err() != nil {
			b.mu.Unlock()
			_ = c.Close()
			return
		}
	}

	cctx, ccancel := context.WithCancel(ctx)
	b.client = client
	b.clientNet = c
	b.clientLabel = label
	b.clientKind = kind
	b.clientSince = time.Now()
	b.clientCancel = ccancel
	if b.port != nil {
		b.setStateLocked(StateConnected, nil)
	}
	b.mu.Unlock()
	b.log.Info("client connected", "client", label, "mode", mode)
	b.notify()
	if b.cfg.OpenOnConnect {
		select {
		case b.wake <- struct{}{}:
		default:
		}
	}

	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		b.serveClient(cctx, client, c)
	}()
}

// serveClient 把客户端数据写入串口，直到连接断开或空闲超时。
func (b *Bridge) serveClient(ctx context.Context, client io.ReadWriteCloser, nc net.Conn) {
	idle := time.Duration(b.cfg.IdleTimeoutSec) * time.Second
	buf := make([]byte, 4096)
	for {
		if idle > 0 {
			_ = nc.SetReadDeadline(time.Now().Add(idle))
		}
		n, err := client.Read(buf)
		if n > 0 {
			b.toDevice.Add(int64(n))
			b.mu.Lock()
			p := b.port
			b.mu.Unlock()
			if p != nil {
				if wn, werr := b.writePort(p, buf[:n]); werr != nil {
					b.log.Debug("failed to write to the serial port", "err", werr)
				} else if wn > 0 {
					b.captureTx(buf[:wn])
					b.tap.publish(DirTX, buf[:wn])
				}
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			reason := "client disconnected"
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				reason = "idle timeout"
			} else if !errors.Is(err, io.EOF) {
				reason = fmt.Sprintf("reading from the client failed: %v", err)
			}
			b.dropClientConn(client, reason)
			return
		}
	}
}

// dropClient 断开当前客户端。
func (b *Bridge) dropClient(reason string) bool {
	b.mu.Lock()
	c := b.client
	b.mu.Unlock()
	if c == nil {
		return false
	}
	b.dropClientConn(c, reason)
	return true
}

// dropClientConn 只在 c 仍是当前客户端时断开，避免误杀替换后的新连接。
func (b *Bridge) dropClientConn(c io.ReadWriteCloser, reason string) {
	b.mu.Lock()
	if b.client != c {
		b.mu.Unlock()
		return
	}
	label := b.clientLabel
	cancel := b.clientCancel
	b.client = nil
	b.clientNet = nil
	b.clientLabel, b.clientKind = "", ""
	b.clientSince = time.Time{}
	b.clientCancel = nil
	if b.state == StateConnected {
		b.setStateLocked(StateListening, nil)
	}
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	_ = c.Close()
	b.restoreConfigMode()
	b.log.Info("client disconnected", "client", label, "reason", reason)
	if b.cfg.OpenOnConnect {
		b.mu.Lock()
		open := b.port != nil && b.client == nil
		if open {
			b.idleClosed = true
		}
		b.mu.Unlock()
		if open {
			b.closePort() // deviceLoop 的读取随之结束，回到等待用户端
		}
	}
	b.notify()
}

// tuneConn 关闭 Nagle 并开启 keepalive。tsnet 的连接不是 *net.TCPConn，用接口断言。
func tuneConn(c net.Conn) {
	if nd, ok := c.(interface{ SetNoDelay(bool) error }); ok {
		_ = nd.SetNoDelay(true)
	}
	if ka, ok := c.(interface{ SetKeepAlive(bool) error }); ok {
		_ = ka.SetKeepAlive(true)
	}
	if kp, ok := c.(interface{ SetKeepAlivePeriod(time.Duration) error }); ok {
		_ = kp.SetKeepAlivePeriod(keepAlivePeriod)
	}
}
