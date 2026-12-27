package access

import (
	"context"
	"net"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/tsnode"
)

// tailnet 来的设备有三种进法：另一台 rsagent（ServeTailnet）、浏览器（CheckTailnet）、直接连串口端口或
// 转发端口的程序（Raw）。身份都由 tailnet 认定，授权与登记和其他通道一样（R-013）。

// TailnetOpen 判断只凭设置，tailnet 设备能不能进来。信任名单读不出来时用它。
func TailnetOpen(c config.Channels) bool { return c.Tailscale.Enabled && c.Open }

func (h *Host) trusted(p Peer) bool {
	return h.store.trusted(p, h.channels.Load().Open)
}

// Trust 授权一台因「不需授权」而进来的设备。收紧设置的人不应因此把自己挡在外面。
func (h *Host) Trust(p Peer) error { return h.store.trust(p) }

// Keeps 判断换成新的设置后，p 还能不能连入。
func (h *Host) Keeps(p Peer, c config.Channels) bool { return h.store.trusted(p, c.Open) }

func (h *Host) authorizeTailnet(id *tsnode.Identity, once bool) (Peer, link.Code) {
	c := h.channels.Load()
	if !c.Tailscale.Enabled || id == nil || id.ID == "" {
		return Peer{}, link.CodeRejected
	}
	peer, code := h.store.authorize(request{
		channel: link.ChannelTailscale, peerKey: link.TailnetKey(id.ID), name: id.Node,
		open: c.Open, once: once,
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

// Raw 认证并登记一条直接连到串口或转发端口的 tailnet 连接。没有通过时原因在 code 里，c 仍由调用方关闭。
func (h *Host) Raw(c net.Conn, id *tsnode.Identity, target, device string) (net.Conn, link.Code) {
	peer, code := h.authorizeTailnet(id, true)
	if code != "" {
		return nil, code
	}
	s := h.register(c, peer, target, device)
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
