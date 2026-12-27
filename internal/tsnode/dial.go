package tsnode

import (
	"context"
	"net"
	"strings"

	"rsagent/internal/msg"
)

// Dial 连接 tailnet 中的一个节点，host 可以是节点名、完整域名或 IP。
func (n *Node) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if !n.Running() {
		return nil, msg.RemoteTailscaleOffline()
	}
	n.mu.Lock()
	srv := n.srv
	n.mu.Unlock()
	if srv != nil {
		return srv.Dial(ctx, network, addr)
	}
	// 本机 Tailscale 不一定接管了系统的 DNS，节点名自己解析
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if net.ParseIP(host) == nil {
		peers, err := n.Peers(ctx)
		if err != nil {
			return nil, err
		}
		if ip := peerIP(peers, host); ip != "" {
			host = ip
		}
	}
	return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(host, port))
}

// peerIP 按完整域名或它的第一段查找节点。
func peerIP(peers []Peer, host string) string {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, p := range peers {
		name := strings.ToLower(p.Name)
		short, _, _ := strings.Cut(name, ".")
		if name == host || short == host {
			return p.IP
		}
	}
	return ""
}
