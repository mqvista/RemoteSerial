package usb

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"slices"
	"sync"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/msg"
)

// 接管要在握手的时限之内完成，控制端只等那么久。
const openLimit = link.HandshakeTimeout - time.Second

const pollEvery = 3 * time.Second // 多久看一次设备还在不在

// 设备的状态。
const (
	StateOff    = "off"
	StateAbsent = "absent"
	StateReady  = "ready"
	StateUsed   = "used"
)

// Status 是一个共享的设备的显示内容。
type Status struct {
	config.USB
	State   string       `json:"state"`
	Problem *msg.Payload `json:"problem,omitempty"` // 最近一次没能接管的原因
}

// Options 是 Manager 的参数。
type Options struct {
	Log      *slog.Logger
	Host     Host // 空为本机的
	OnChange func()
}

// Manager 管理共享的全部设备。
type Manager struct {
	o      Options
	ctx    context.Context
	cancel context.CancelFunc
	wake   chan struct{}
	done   chan struct{}

	mu    sync.Mutex
	items map[string]*Share
	order []string
}

// NewManager 创建管理器。
func NewManager(o Options) *Manager {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.OnChange == nil {
		o.OnChange = func() {}
	}
	if o.Host == nil {
		o.Host = system{log: o.Log}
	}
	m := &Manager{o: o, wake: make(chan struct{}, 1), done: make(chan struct{}), items: map[string]*Share{}}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	go m.watch()
	return m
}

// Share 是一个共享的设备。
type Share struct {
	m *Manager

	mu      sync.Mutex
	cfg     config.USB
	present bool
	busy    bool     // 正在接管、使用或归还
	conn    net.Conn // 使用中的连接
	problem error
}

// Apply 让共享的设备与配置一致。只改了名称的不断开。
func (m *Manager) Apply(list []config.USB) {
	m.mu.Lock()
	seen := map[string]bool{}
	var cut []*Share
	m.order = m.order[:0]
	for _, c := range list {
		seen[c.ID] = true
		m.order = append(m.order, c.ID)
		s := m.items[c.ID]
		if s == nil {
			s = &Share{m: m, present: true} // 马上就会去看
			m.items[c.ID] = s
		}
		s.mu.Lock()
		s.cfg = c
		s.mu.Unlock()
		if !c.Enabled {
			cut = append(cut, s)
		}
	}
	for id, s := range m.items {
		if !seen[id] {
			s.mu.Lock()
			s.cfg.Enabled = false
			s.mu.Unlock()
			cut = append(cut, s)
			delete(m.items, id)
		}
	}
	m.mu.Unlock()
	for _, s := range cut {
		s.disconnect()
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
	m.o.OnChange()
}

// Get 返回一个共享的设备。
func (m *Manager) Get(id string) (*Share, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.items[id]
	return s, ok
}

func (m *Manager) all() []*Share {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Share, 0, len(m.order))
	for _, id := range m.order {
		out = append(out, m.items[id])
	}
	return out
}

// Devices 列出插着的设备，不含已经共享的。
func (m *Manager) Devices(ctx context.Context) ([]Device, error) {
	list, err := m.o.Host.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range m.all() {
		s.mu.Lock()
		d, ok := find(list, s.cfg)
		s.mu.Unlock()
		if ok {
			list = slices.DeleteFunc(list, func(x Device) bool { return x.Bus == d.Bus })
		}
	}
	return list, nil
}

// watch 跟踪设备有没有插着。没有共享的设备时不去看。
func (m *Manager) watch() {
	defer close(m.done)
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	recovered := false
	for {
		if all := m.all(); len(all) > 0 {
			if list, err := m.o.Host.List(m.ctx); err == nil {
				if r, ok := m.o.Host.(recoverer); ok && !recovered {
					for _, s := range all {
						s.mu.Lock()
						d, found := find(list, s.cfg)
						s.mu.Unlock()
						if found {
							r.Recover(d)
						}
					}
				}
				recovered = true
				changed := false
				for _, s := range all {
					s.mu.Lock()
					_, now := find(list, s.cfg)
					// 接管的过程中系统会让设备短暂消失
					if now != s.present && !s.busy {
						s.present, changed = now, true
						if now {
							s.problem = nil
						}
					}
					s.mu.Unlock()
				}
				if changed {
					m.o.OnChange()
				}
			} else if m.ctx.Err() == nil {
				m.o.Log.Debug("cannot list USB devices", "err", err)
			}
		}
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		case <-t.C:
		}
	}
}

// StopAll 断开全部使用者并归还设备，进程退出时调用。
func (m *Manager) StopAll() {
	all := m.all()
	m.Apply(nil)
	m.cancel()
	<-m.done
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if !slices.ContainsFunc(all, func(s *Share) bool { s.mu.Lock(); defer s.mu.Unlock(); return s.busy }) {
			return
		}
	}
}

// Status 返回全部共享的设备，按配置的顺序。
func (m *Manager) Status() []Status {
	out := []Status{}
	for _, s := range m.all() {
		s.mu.Lock()
		v := Status{USB: s.cfg, State: StateReady, Problem: msg.ProblemOf(s.problem)}
		switch {
		case !s.cfg.Enabled:
			v.State = StateOff
		case s.busy:
			v.State = StateUsed
		case !s.present:
			v.State = StateAbsent
		}
		s.mu.Unlock()
		out = append(out, v)
	}
	return out
}

// Info 是发给控制端的清单。
func (m *Manager) Info() []link.USB {
	codes := map[string]link.Code{StateOff: link.CodeDeviceStopped, StateAbsent: link.CodeDeviceAbsent, StateUsed: link.CodeBusy}
	var out []link.USB
	for _, s := range m.Status() {
		out = append(out, link.USB{ID: s.ID, Name: s.Name, Device: s.VID + ":" + s.PID, Code: codes[s.State]})
	}
	return out
}

// Open 接管设备，供一个使用者用；关闭返回的连接时归还。
func (s *Share) Open(ctx context.Context, form string) (net.Conn, link.Code) {
	if form != link.FormUSBIP {
		return nil, link.CodeUnsupported
	}
	s.mu.Lock()
	cfg := s.cfg
	if !cfg.Enabled || s.busy {
		s.mu.Unlock()
		if !cfg.Enabled {
			return nil, link.CodeDeviceStopped
		}
		return nil, link.CodeBusy
	}
	s.busy = true
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, openLimit)
	defer cancel()
	c, code, err := s.open(ctx, cfg)
	s.mu.Lock()
	s.problem = err
	if c == nil {
		s.busy = false
		s.mu.Unlock()
		if err != nil {
			s.m.o.Log.Warn("cannot take over the USB device", "usb", cfg.ID, "err", err)
		}
		s.m.o.OnChange()
		return nil, code
	}
	once := sync.OnceFunc(func() {
		_ = c.Close() // 归还给系统，可能要一两秒
		s.mu.Lock()
		s.busy, s.conn = false, nil
		s.mu.Unlock()
		s.m.o.Log.Info("USB device returned to this computer", "usb", cfg.ID)
		s.m.o.OnChange()
	})
	held := &shared{Conn: c, close: once}
	s.conn, s.present = held, true
	off := !s.cfg.Enabled // 接管期间停用了
	s.mu.Unlock()
	if off {
		_ = held.Close()
		return nil, link.CodeDeviceStopped
	}
	s.m.o.OnChange()
	return held, ""
}

func (s *Share) open(ctx context.Context, cfg config.USB) (net.Conn, link.Code, error) {
	list, err := s.m.o.Host.List(ctx)
	if err != nil {
		return nil, link.CodeDeviceFailed, err
	}
	d, ok := find(list, cfg)
	if !ok {
		return nil, link.CodeDeviceAbsent, nil
	}
	c, err := s.m.o.Host.Open(ctx, d)
	switch {
	case errors.Is(err, ErrBusy):
		return nil, link.CodeBusy, nil
	case err != nil:
		return nil, link.CodeDeviceFailed, err
	}
	return c, "", nil
}

// Serve 在 c 与接管的设备之间转发并立即返回，用完时关闭两者。
func (s *Share) Serve(c, target net.Conn) { go relay(c, target) }

func (s *Share) disconnect() {
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if c != nil {
		go c.Close()
	}
}

type shared struct {
	net.Conn
	close func()
}

func (s *shared) Close() error {
	s.close()
	return nil
}
