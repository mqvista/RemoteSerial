package forward

import (
	"log/slog"
	"net/netip"
	"sync"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/msg"
)

// Manager 按配置与网络状态启停全部转发。
type Manager struct {
	o Options

	opMu sync.Mutex // 串行化会启停转发的操作；持有它时可以再取 mu，反过来不行

	mu      sync.Mutex
	network Network // tailnet 侧可以监听时非空
	hosted  bool    // Tailcat 或直连开启了连入
	items   map[string]*Forward
	order   []string
}

// NewManager 创建管理器。
func NewManager(o Options) *Manager {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.OnChange == nil {
		o.OnChange = func() {}
	}
	return &Manager{o: o, items: map[string]*Forward{}}
}

// Apply 让运行中的转发与配置一致。只改了名称的不断开连接。
func (m *Manager) Apply(list []config.Forward) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	var stale, fresh []*Forward
	seen := map[string]bool{}
	m.order = m.order[:0]
	for _, c := range list {
		seen[c.ID] = true
		m.order = append(m.order, c.ID)
		if old := m.items[c.ID]; old != nil {
			if old.rename(c) {
				continue
			}
			stale = append(stale, old)
		}
		f := &Forward{o: &m.o, log: m.o.Log.With("forward", c.ID), cfg: c}
		m.items[c.ID] = f
		fresh = append(fresh, f)
	}
	for id, f := range m.items {
		if !seen[id] {
			stale = append(stale, f)
			delete(m.items, id)
		}
	}
	n := m.network
	m.mu.Unlock()
	for _, f := range stale { // 先全部停下再开新的，两条才能互换端口
		f.stop()
	}
	for _, f := range fresh {
		if f.config().Enabled {
			f.start()
			f.setNetwork(n)
		}
	}
	m.o.OnChange()
}

// rename 在只有名称不同时换上新的名称，返回真；还有别的不同时什么也不做。
func (f *Forward) rename(c config.Forward) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	same := f.cfg
	same.Name = c.Name
	if same != c {
		return false
	}
	f.cfg = c
	return true
}

// SetNetwork 在 tailnet 侧可以监听时调用，不能时传 nil。
func (m *Manager) SetNetwork(n Network) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	m.network = n
	all := m.allLocked()
	m.mu.Unlock()
	for _, f := range all {
		f.setNetwork(n)
	}
	m.o.OnChange()
}

// SetHosted 报告 Tailcat 或直连有没有开启连入，只影响显示的状态。
func (m *Manager) SetHosted(on bool) {
	m.mu.Lock()
	m.hosted = on
	m.mu.Unlock()
	m.o.OnChange()
}

// Own 判断一个地址是不是不能转发过去的管理端口。
func (m *Manager) Own(a netip.AddrPort) bool { return m.o.Own != nil && m.o.Own(a) }

// Get 返回一条转发。
func (m *Manager) Get(id string) (*Forward, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.items[id]
	return f, ok
}

// Status 返回全部转发的状态，按配置的顺序。
func (m *Manager) Status() []Status {
	m.mu.Lock()
	all, online := m.allLocked(), m.network != nil || m.hosted
	m.mu.Unlock()
	out := make([]Status, 0, len(all))
	for _, f := range all {
		f.mu.Lock()
		s := Status{Forward: f.cfg, State: StateReady, Clients: f.clients, Problem: msg.ProblemOf(f.targetErr)}
		switch {
		case f.ctx == nil:
			s.State = StateOff
		case !online:
			s.State = StateNoChannel
		case f.listenErr != nil:
			s.State, s.Problem = StateError, msg.ProblemOf(f.listenErr)
		}
		f.mu.Unlock()
		out = append(out, s)
	}
	return out
}

// Info 是发给控制端的清单。停用的也列出，带上不能使用的原因。
func (m *Manager) Info() []link.Forward {
	var out []link.Forward
	for _, s := range m.Status() {
		f := link.Forward{ID: s.ID, Name: s.Name, Protocol: s.Protocol, Target: s.Target}
		if s.State == StateOff {
			f.Code = link.CodeDeviceStopped
		}
		out = append(out, f)
	}
	return out
}

// StopAll 停止全部转发，进程退出时调用。
func (m *Manager) StopAll() { m.Apply(nil) }

func (m *Manager) allLocked() []*Forward {
	out := make([]*Forward, 0, len(m.order))
	for _, id := range m.order {
		out = append(out, m.items[id])
	}
	return out
}
