package bridge

import (
	"log/slog"
	"reflect"
	"sync"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/msg"
)

// Manager 维护全部桥接实例，并根据网络状态启停它们：启用的桥接在 Tailscale 节点在线、
// 有其他通道（Tailcat、直连）开启接入，或自己设有本机端口时运行，否则标为等待网络。网络串口一直运行：
// 使用的人往往就在这台电脑上（R-017）。
type Manager struct {
	log      *slog.Logger
	admit    AdmitFunc
	onChange func()
	dial     DialFunc // 连接网络串口，空为经系统的网络

	opMu sync.Mutex // 串行化会启停桥接的操作；持有它时可以再取 mu，反过来不行

	mu      sync.Mutex
	listen  ListenFunc // Tailscale 节点在线时非空
	hosted  bool       // 有其他通道开启接入
	bridges map[string]*Bridge
	order   []string

	virtuals map[string]*virtual // 桥接编号 → 它的虚拟串口
}

// NewManager 创建管理器。onChange 在任何桥接状态变化时被调用。
func NewManager(log *slog.Logger, admit AdmitFunc, onChange func()) *Manager {
	m := &Manager{
		log:      log,
		admit:    admit,
		onChange: onChange,
		bridges:  map[string]*Bridge{},
		virtuals: map[string]*virtual{},
	}
	go m.rateLoop()
	return m
}

// SetDialer 指定怎样连接网络串口，在 Apply 之前调用。
func (m *Manager) SetDialer(f DialFunc) { m.dial = f }

// rateLoop 每秒为各桥接取样一次速率；有变化（包括降回 0）时通知界面，速率才会实时更新。
// Manager 与进程同生命周期，所以不需要停止。
func (m *Manager) rateLoop() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for now := range t.C {
		m.mu.Lock()
		list := m.allLocked()
		m.mu.Unlock()
		changed := false
		for _, b := range list {
			if b.sampleRate(now) {
				changed = true
			}
		}
		if changed && m.onChange != nil {
			m.onChange()
		}
	}
}

// SetListener 在节点可监听时调用：启动启用的桥接，已在运行的补上 tailnet 侧的监听。
func (m *Manager) SetListener(f ListenFunc) { m.setNetwork(func() { m.listen = f }) }

// ClearListener 在节点停止时调用。还有其他通道可用的桥接继续运行，其余停止并标为等待网络。
func (m *Manager) ClearListener() { m.setNetwork(func() { m.listen = nil }) }

// SetHosted 报告是否有 Tailcat 或直连通道开启了接入。
func (m *Manager) SetHosted(on bool) { m.setNetwork(func() { m.hosted = on }) }

func (m *Manager) setNetwork(change func()) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	change()
	all := m.allLocked()
	m.mu.Unlock()
	for _, b := range all {
		m.sync(b)
	}
}

// sync 让一个桥接的运行状态与配置、网络一致。调用方持有 opMu。
func (m *Manager) sync(b *Bridge) {
	m.mu.Lock()
	listen, hosted := m.listen, m.hosted
	m.mu.Unlock()
	b.mu.Lock()
	enabled, running, state, alone := b.cfg.Enabled, b.cancel != nil, b.state, b.cfg.LocalPort > 0 || b.cfg.Network()
	b.mu.Unlock()
	switch {
	case !enabled:
		if running || state != StateDisabled {
			b.stop(StateDisabled)
		}
	case listen != nil || hosted || alone:
		b.start(listen)
		b.setTailnet(listen)
	default:
		if running || state != StateWaitingNetwork {
			b.stop(StateWaitingNetwork)
		}
	}
}

// Apply 用新的配置列表对齐运行中的桥接：变更的重建，删除的停止，新增的启动。
func (m *Manager) Apply(cfgs []config.Bridge) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	seen := map[string]bool{}
	var toStop, toSync []*Bridge
	newOrder := make([]string, 0, len(cfgs))
	for _, c := range cfgs {
		seen[c.ID] = true
		newOrder = append(newOrder, c.ID)
		old, ok := m.bridges[c.ID]
		if ok && reflect.DeepEqual(old.cfg, c) {
			continue
		}
		nb := newBridge(c, m.log, m.admit, m.onChange)
		if ok {
			toStop = append(toStop, old)
			nb.tap = old.tap // 改了设置，正在监看的不中断，历史也接着用
		}
		nb.holder = m.holderOf
		if m.dial != nil {
			nb.dial = m.dial
		}
		m.bridges[c.ID] = nb
		toSync = append(toSync, nb)
	}
	for id, b := range m.bridges {
		if !seen[id] {
			toStop = append(toStop, b)
			delete(m.bridges, id)
		}
	}
	m.order = newOrder
	m.mu.Unlock()

	for _, b := range toStop {
		b.stop(StateDisabled)
	}
	for _, b := range toSync {
		m.sync(b)
	}
	m.syncVirtuals()
	if m.onChange != nil {
		m.onChange()
	}
}

// SetEnabled 启用或停用一个桥接。调用方负责把 Enabled 持久化到配置。
func (m *Manager) SetEnabled(id string, enabled bool) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	b, ok := m.Get(id)
	if !ok {
		return msg.SerialNotFound()
	}
	b.mu.Lock()
	b.cfg.Enabled = enabled
	b.mu.Unlock()
	m.sync(b)
	m.syncVirtuals()
	if enabled && b.Status().State == StateWaitingNetwork {
		return msg.SerialStartsLater()
	}
	return nil
}

// PortsSeen 在每次枚举串口后调用。使用时才打开的串口平时不打开，拔掉了只能从列表看出来。
func (m *Manager) PortsSeen(ports []PortInfo) {
	m.mu.Lock()
	list := m.allLocked()
	m.mu.Unlock()
	for _, b := range list {
		b.portsSeen(ports)
	}
}

// Kick 断开指定桥接的客户端。
func (m *Manager) Kick(id string) error {
	m.mu.Lock()
	b, ok := m.bridges[id]
	m.mu.Unlock()
	if !ok {
		return msg.SerialNotFound()
	}
	if !b.kick() {
		return msg.TrafficNoUser()
	}
	return nil
}

// Get 返回桥接实例。
func (m *Manager) Get(id string) (*Bridge, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.bridges[id]
	return b, ok
}

// Status 返回全部桥接状态，按配置顺序。
func (m *Manager) Status() []Status {
	m.mu.Lock()
	list := m.allLocked()
	m.mu.Unlock()
	out := make([]Status, 0, len(list))
	for _, b := range list {
		st := b.Status()
		m.mu.Lock()
		v := m.virtuals[st.ID]
		m.mu.Unlock()
		if v != nil {
			v.fill(&st)
		}
		out = append(out, st)
	}
	return out
}

// UsedPorts 返回被桥接占用的串口名到桥接 id 的映射。
func (m *Manager) UsedPorts() map[string]string {
	m.mu.Lock()
	list := m.allLocked()
	m.mu.Unlock()
	out := map[string]string{}
	for _, b := range list {
		st := b.Status()
		if st.DeviceOpen && st.ResolvedPort != "" {
			out[st.ResolvedPort] = st.ID
		}
	}
	return out
}

// holderOf 返回除 self 外已打开 port 的桥接名称，没有则返回空。
func (m *Manager) holderOf(port, self string) string {
	if port == "" {
		return ""
	}
	m.mu.Lock()
	list := m.allLocked()
	m.mu.Unlock()
	for _, b := range list {
		if b.cfg.ID == self {
			continue
		}
		st := b.Status()
		if st.DeviceOpen && st.ResolvedPort == port {
			if b.cfg.Name != "" {
				return b.cfg.Name
			}
			return b.cfg.ID
		}
	}
	return ""
}

// StopAll 停止全部桥接，进程退出时调用。
func (m *Manager) StopAll() {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	all, virtuals := m.allLocked(), m.virtuals
	m.virtuals = map[string]*virtual{}
	m.mu.Unlock()
	for _, v := range virtuals {
		v.cancel()
		<-v.done
	}
	for _, b := range all {
		b.stop(StateDisabled)
	}
}

func (m *Manager) allLocked() []*Bridge {
	out := make([]*Bridge, 0, len(m.order))
	for _, id := range m.order {
		if b, ok := m.bridges[id]; ok {
			out = append(out, b)
		}
	}
	return out
}
