package bridge

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"sync"

	"tailscale.com/net/memnet"

	"rsagent/internal/config"
	"rsagent/internal/msg"
	"rsagent/internal/rfc2217"
	"rsagent/internal/vserial"
)

// virtual 是网络串口在本机的虚拟串口（R-017）。程序打开它时，成为这个桥接的一个使用者，与经本机端口来的
// 一样；监看与占用规则因此照常有效。它归 Manager 而不归 Bridge：改了设置桥接会换成新的一个，虚拟串口留着，
// 正在使用的程序不必重新打开。
type virtual struct {
	cancel context.CancelFunc
	done   chan struct{}

	mu      sync.Mutex
	name    string // 系统分配的串口名
	open    bool   // 有程序打开着
	missing error  // 没有虚拟串口的原因
	problem error  // 最近一次接入桥接的失败
}

// runVirtual 提供虚拟串口直到 ctx 取消；测试时替换。
var runVirtual = vserial.Run

// syncVirtuals 让虚拟串口与配置一致。调用方持有 opMu。
func (m *Manager) syncVirtuals() {
	want := map[string]config.Bridge{}
	m.mu.Lock()
	for id, b := range m.bridges {
		b.mu.Lock()
		if b.cfg.Enabled && b.cfg.Virtual && b.cfg.Network() {
			want[id] = b.cfg
		}
		b.mu.Unlock()
	}
	var stale []*virtual
	for id, v := range m.virtuals {
		if _, ok := want[id]; ok {
			delete(want, id)
			continue
		}
		stale = append(stale, v)
		delete(m.virtuals, id)
	}
	for id, c := range want {
		m.virtuals[id] = m.startVirtual(c)
	}
	m.mu.Unlock()
	for _, v := range stale {
		v.cancel()
		<-v.done
	}
}

func (m *Manager) startVirtual(c config.Bridge) *virtual {
	ctx, cancel := context.WithCancel(context.Background())
	v := &virtual{cancel: cancel, done: make(chan struct{})}
	if !vserial.Supported() {
		v.missing = msg.VirtualUnsupported()
		close(v.done)
		return v
	}
	set := func(change func()) {
		v.mu.Lock()
		change()
		v.mu.Unlock()
		if m.onChange != nil {
			m.onChange()
		}
	}
	go func() {
		defer close(v.done)
		runVirtual(ctx, vserial.Options{
			Name:   strings.TrimSpace("RemoteSerial " + c.Name),
			Serial: vserial.SerialNumber("local", c.ID),
			Log:    m.log.With("bridge", c.ID),
			Open: func(_ context.Context, onModem func(rfc2217.ModemStatus)) (vserial.Remote, error) {
				v.mu.Lock()
				label := cmp.Or(v.name, "virtual serial port")
				v.mu.Unlock()
				return m.openVirtual(c.ID, label, onModem)
			},
			OnUse: func(open bool, err error) { set(func() { v.open, v.problem = open, err }) },
		}, func(name string, err error) {
			set(func() { v.name, v.missing = name, err })
		})
	}()
	return v
}

// openVirtual 以使用者的身份接入桥接，带波特率与控制线。
func (m *Manager) openVirtual(id, label string, onModem func(rfc2217.ModemStatus)) (vserial.Remote, error) {
	b, ok := m.Get(id)
	if !ok {
		return nil, msg.SerialNotFound()
	}
	if err := b.Ready(); errors.Is(err, ErrBusy) {
		return nil, msg.SerialBusy()
	} else if err != nil {
		return nil, msg.SerialNotOpen()
	}
	// 两端一开始都先写协商，没有缓冲会互相等待
	near, far := memnet.NewConn(label, 64<<10)
	if err := b.serve(near, kindLocal, label, true); err != nil {
		_ = near.Close()
		return nil, msg.SerialNotOpen()
	}
	c, err := rfc2217.NewClient(far, onModem)
	if err != nil {
		_ = far.Close()
		return nil, err
	}
	return c, nil
}

// fill 把状态写进 s。
func (v *virtual) fill(s *Status) {
	v.mu.Lock()
	defer v.mu.Unlock()
	s.VirtualPort, s.VirtualOpen = v.name, v.open
	switch {
	case v.missing != nil:
		s.VirtualProblem = msg.ProblemOf(v.missing)
	case v.open:
		s.VirtualProblem = msg.ProblemOf(v.problem)
	}
}
