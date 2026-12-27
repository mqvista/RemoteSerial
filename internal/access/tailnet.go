package access

import (
	"context"
	"net"
	"strings"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/tsnode"
)

// tailnet 来的设备有三种进法：另一台 rsagent（ServeTailnet）、浏览器（CheckTailnet）、直接连串口端口的
// 工具（Raw）。身份都由 tailnet 认定，授权与登记和其他通道一样（R-013）。

// policy 是配置里决定谁能连入的部分。
type policy struct {
	channels config.Channels
	allowed  []string // tailnet 允许清单：其中的设备不必批准
}

// open 判断一台没有单独批准过的设备能不能直接进来。
func (p *policy) open(channel string, node *tsnode.Identity) bool {
	return p.channels.Open || channel == link.ChannelTailscale && listed(p.allowed, node)
}

// TailnetOpen 判断只凭设置，一台 tailnet 设备能不能进来。信任名单读不出来时用它。
func TailnetOpen(c config.Channels, allowed []string, node *tsnode.Identity) bool {
	return c.Tailscale.Enabled && (&policy{channels: c, allowed: allowed}).open(link.ChannelTailscale, node)
}

// listed 检查一台 tailnet 设备是否在允许清单内。清单支持四种写法（不区分大小写）：
//   - config.AllTailnet：全部设备
//   - 个人登录名，如 you@gmail.com（也兼容 tagged-devices）
//   - 标签，如 tag:mqvista
//   - 节点名，如 mq-router 或 mq-router.tail859833.ts.net
func listed(allowed []string, id *tsnode.Identity) bool {
	if id == nil {
		return false
	}
	login := strings.ToLower(strings.TrimSpace(id.LoginName))
	node := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(id.Node), "."))
	shortNode, _, _ := strings.Cut(node, ".")
	for _, raw := range allowed {
		a := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if a == "" {
			continue
		}
		if a == config.AllTailnet {
			return true
		}
		if strings.HasPrefix(a, "tag:") {
			for _, t := range id.Tags {
				if strings.ToLower(strings.TrimSpace(t)) == a {
					return true
				}
			}
			continue
		}
		if (login != "" && a == login) || (node != "" && (a == node || a == shortNode)) {
			return true
		}
	}
	return false
}

func (h *Host) trusted(p Peer) bool {
	return h.store.trusted(p, h.policy.Load().open(p.Channel, p.node))
}

// Trust 单独批准一台因「直接放行」而进来的设备。收紧设置的人不应因此把自己挡在外面。
func (h *Host) Trust(p Peer) error { return h.store.trust(p) }

// Keeps 判断换成新的设置后，p 还能不能连入。
func (h *Host) Keeps(p Peer, c config.Channels, allowed []string) bool {
	return h.store.trusted(p, (&policy{channels: c, allowed: allowed}).open(p.Channel, p.node))
}

func (h *Host) authorizeTailnet(id *tsnode.Identity, once bool) (Peer, link.Code) {
	p := h.policy.Load()
	if !p.channels.Tailscale.Enabled || id == nil || id.ID == "" {
		return Peer{}, link.CodeRejected
	}
	peer, code := h.store.authorize(request{
		channel: link.ChannelTailscale, peerKey: link.TailnetKey(id.ID), name: id.Node, node: id,
		open: p.open(link.ChannelTailscale, id), once: once,
	})
	if code != "" {
		h.o.OnChange()
	}
	return peer, code
}

// CheckTailnet 判断一台 tailnet 设备能不能使用管理界面，每个请求都要问。
func (h *Host) CheckTailnet(id *tsnode.Identity) (Peer, link.Code) {
	return h.authorizeTailnet(id, true)
}

// ServeTailnet 接管一条来自 tailnet 中另一台 rsagent 的连接。返回时连接已关闭或已由目标接管。
func (h *Host) ServeTailnet(c net.Conn, id *tsnode.Identity) {
	defer context.AfterFunc(h.ctx, func() { _ = c.Close() })()
	_ = c.SetDeadline(time.Now().Add(link.HandshakeTimeout))
	var hello link.Hello
	if err := link.ReadFrame(c, &hello); err != nil {
		_ = c.Close()
		return
	}
	peer, code := h.authorizeTailnet(id, false)
	if code != "" {
		refuse(c, code)
		return
	}
	h.admit(c, peer, hello)
}

// Raw 认证并登记一条直接连到串口端口的 tailnet 连接。没有通过时原因在 code 里，c 仍由调用方关闭。
func (h *Host) Raw(c net.Conn, id *tsnode.Identity, serial string) (net.Conn, link.Code) {
	peer, code := h.authorizeTailnet(id, true)
	if code != "" {
		return nil, code
	}
	s := h.register(c, peer, link.TargetSerial, serial)
	if s == nil {
		return nil, link.CodeRejected
	}
	return s, ""
}

// Track 登记一条正在使用管理界面的连接，断开与吊销才管得到它。c 关闭时要调用返回的函数；
// 已不再被信任时 c 被关闭，返回 nil。
func (h *Host) Track(c net.Conn, peer Peer) (closed func()) {
	s := h.register(c, peer, link.TargetWeb, "")
	if s == nil {
		return nil
	}
	return s.forget
}
