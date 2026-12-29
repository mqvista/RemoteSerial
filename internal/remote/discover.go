package remote

import (
	"context"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"rsagent/internal/link"
)

// 在 tailnet 中找运行着 rsagent 的设备（R-003）：请求升级成本协议，同意的就是。随后立即关闭，没有发出
// 握手内容，所以不算连入，对方不会把它列为待批准。

const (
	probeTimeout = 3 * time.Second
	probeAgain   = time.Minute // 结果保留这么久，之后再问；再问期间沿用旧结果
	maxProbes    = 16
)

// probePorts 是管理端口的默认值：OpenWrt 上是 7890。
var probePorts = []int{80, 7890}

type probe struct {
	port   int // 0 为没有答复
	at     time.Time
	asking bool
	wanted bool // 使用者要求重新搜索，正在等这一次的结果
}

// Discover 返回这些 tailnet 地址中运行着 rsagent 的，以及它们的管理端口。没有问过的在后台去问，
// searching 表示还有第一次的结果没有回来。again 为真时不等旧结果过期，全部再问一次，这时 searching 指这一次。
func (m *Manager) Discover(ips []string, again bool) (found map[string]int, searching bool) {
	found = map[string]int{}
	if m.o.DialTailnet == nil {
		return found, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ip := range ips {
		p := m.probes[ip]
		if p == nil {
			p = &probe{}
			m.probes[ip] = p
		}
		p.wanted = p.wanted || again
		if !p.asking && (again || time.Since(p.at) > probeAgain) && m.ctx.Err() == nil {
			p.asking = true
			m.background.Go(func() { m.probe(ip) })
		}
		if p.port != 0 {
			found[ip] = p.port
		}
		searching = searching || p.at.IsZero() || p.wanted
	}
	return found, searching
}

func (m *Manager) probe(ip string) {
	port := 0
	select {
	case m.probing <- struct{}{}:
		port = m.answers(ip)
		<-m.probing
	case <-m.ctx.Done():
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	*m.probes[ip] = probe{port: port, at: time.Now()}
}

// answers 返回答复本协议的端口，都没有时为 0。
func (m *Manager) answers(ip string) int {
	ctx, cancel := context.WithTimeout(m.ctx, probeTimeout)
	defer cancel()
	got := make(chan int, len(probePorts))
	for _, port := range probePorts {
		go func() {
			addr := net.JoinHostPort(ip, strconv.Itoa(port))
			c, err := m.o.DialTailnet(ctx, "tcp", addr)
			if err != nil {
				got <- 0
				return
			}
			defer context.AfterFunc(ctx, func() { _ = c.Close() })()
			if link.Upgrade(c, addr) != nil {
				port = 0
			}
			_ = c.Close()
			got <- port
		}()
	}
	for range probePorts {
		if port := <-got; port != 0 {
			return port
		}
	}
	return 0
}

// SavedTailnet 查找已保存的、经 Tailscale 连接这台设备的远端，names 是它的各种写法。没有时返回空。
func (m *Manager) SavedTailnet(names ...string) string {
	for _, r := range m.snapshot() {
		a, err := link.ParseAddress(r.Address)
		if err == nil && a.Channel == link.ChannelTailscale &&
			slices.ContainsFunc(names, func(n string) bool { return n != "" && strings.EqualFold(n, strings.TrimSuffix(a.Host, ".")) }) {
			return r.ID
		}
	}
	return ""
}
