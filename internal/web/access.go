package web

import (
	"cmp"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"

	"rsagent/internal/access"
	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/msg"
)

// 被控端的接口：Tailcat 与直连通道的开关与地址、待批准、授权、令牌、当前接入。
//
// 经某个通道来的请求不能切断自己：不能关闭或改动这个通道，也不能吊销或断开自己。

// AccessView 是通道设置与接入状态，不含任何秘密。
type AccessView struct {
	Channels config.Channels `json:"channels"`
	OpenTo   string          `json:"openTo,omitempty"` // 不需批准就能连入的范围：all | tailnet
	access.Status
}

// SetAccess 接上被控端。在开始监听之前调用；不调用时相应接口返回不可用。
func (s *Server) SetAccess(h *access.Host) { s.access = h }

func (s *Server) accessView() *AccessView {
	if s.access == nil {
		return nil
	}
	cfg := s.deps.Config.Snapshot()
	return &AccessView{Channels: cfg.Channels, OpenTo: openTo(cfg), Status: s.access.Status()}
}

func openTo(cfg *config.Config) string {
	c := cfg.Channels
	switch {
	case c.Open && (c.Tailscale.Enabled || c.Tailcat.Enabled || c.Direct.Enabled):
		return "all"
	case c.Tailscale.Enabled && slices.Contains(cfg.Access.AllowedLogins, config.AllTailnet):
		return "tailnet"
	}
	return ""
}

// withAccess 包装需要被控端的接口。run 返回的内容写给对方，nil 时返回最新的接入状态。
func (s *Server) withAccess(run func(w http.ResponseWriter, r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.access == nil {
			fail(w, msg.AccessUnavailable())
			return
		}
		out, err := run(w, r)
		if err != nil {
			fail(w, err)
			return
		}
		if out == nil {
			out = s.accessView()
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// channelOf 返回请求经过的通道；本机与局域网来源为空。
func channelOf(r *http.Request) string {
	switch SourceOf(r) {
	case SourceTailnet:
		return link.ChannelTailscale
	case SourceRemote:
		return peerOf(r).Channel
	}
	return ""
}

// peerOf 返回经通道而来的控制端。
func peerOf(r *http.Request) access.Peer {
	p, _ := r.Context().Value(peerKey).(access.Peer)
	return p
}

func (s *Server) accessRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/access", s.withAccess(func(http.ResponseWriter, *http.Request) (any, error) { return nil, nil }))
	api.HandleFunc("PUT /api/access/channels", s.withAccess(s.putChannels))
	api.HandleFunc("GET /api/access/channels/{channel}/address", s.withAccess(s.channelAddress))
	api.HandleFunc("POST /api/access/channels/tailcat/reset", s.withAccess(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		if channelOf(r) == link.ChannelTailcat {
			return nil, msg.AccessCutsSelf()
		}
		s.deps.Log.Info("tailcat address reset", "by", requesterLabel(r))
		return nil, s.access.ResetTailcat()
	}))
	api.HandleFunc("POST /api/access/pending/{id}/{decision}", s.withAccess(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.access.Decide(r.PathValue("id"), r.PathValue("decision"))
	}))
	api.HandleFunc("POST /api/access/tokens", s.withAccess(func(w http.ResponseWriter, r *http.Request) (any, error) {
		var req struct {
			Name string `json:"name"`
		}
		if err := decode(w, r, &req); err != nil {
			return nil, err
		}
		id, token, err := s.access.NewToken(req.Name)
		return map[string]string{"id": id, "token": token}, err
	}))
	api.HandleFunc("DELETE /api/access/grants/{id}", s.withAccess(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		if r.PathValue("id") == peerOf(r).ID {
			return nil, msg.AccessCutsSelf()
		}
		return nil, s.access.Revoke(r.PathValue("id"))
	}))
	api.HandleFunc("POST /api/access/peers/{id}/disconnect", s.withAccess(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		if r.PathValue("id") == peerOf(r).ID {
			return nil, msg.AccessCutsSelf()
		}
		return nil, s.access.Disconnect(r.PathValue("id"))
	}))
}

// channelsUpdate 的每个字段都是可选的，只更新提供的项。
type channelsUpdate struct {
	Open      *bool `json:"open"`
	Tailscale struct {
		Enabled *bool `json:"enabled"`
	} `json:"tailscale"`
	Tailcat struct {
		Enabled    *bool   `json:"enabled"`
		DERPMapURL *string `json:"derpMapURL"`
	} `json:"tailcat"`
	Direct struct {
		Enabled *bool   `json:"enabled"`
		Bind    *string `json:"bind"`
		Port    *int    `json:"port"`
	} `json:"direct"`
}

func set[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

// PUT /api/access/channels {"tailcat": {"enabled": true}, "direct": {"port": 7891}, "open": false}
func (s *Server) putChannels(w http.ResponseWriter, r *http.Request) (any, error) {
	var req channelsUpdate
	if err := decode(w, r, &req); err != nil {
		return nil, err
	}
	s.channelsMu.Lock() // 保存与套用的先后要一致，否则两个请求同时到达时运行的与保存的不同
	defer s.channelsMu.Unlock()
	was := s.deps.Config.Snapshot().Channels.Tailscale.Enabled
	saved, err := s.modify(func(cfg *config.Config) error {
		old, c := cfg.Channels, &cfg.Channels
		set(&c.Open, req.Open)
		set(&c.Tailscale.Enabled, req.Tailscale.Enabled)
		set(&c.Tailcat.Enabled, req.Tailcat.Enabled)
		set(&c.Tailcat.DERPMapURL, req.Tailcat.DERPMapURL)
		set(&c.Direct.Enabled, req.Direct.Enabled)
		set(&c.Direct.Bind, req.Direct.Bind)
		set(&c.Direct.Port, req.Direct.Port)
		switch channelOf(r) {
		case link.ChannelTailscale:
			if !c.Tailscale.Enabled {
				return msg.AccessCutsSelf()
			}
		case link.ChannelTailcat:
			if !c.Tailcat.Enabled || c.Tailcat.DERPMapURL != old.Tailcat.DERPMapURL {
				return msg.AccessCutsSelf()
			}
		case link.ChannelDirect:
			if !c.Direct.Enabled || c.Direct.Bind != old.Direct.Bind || c.Direct.Port != old.Direct.Port {
				return msg.AccessCutsSelf()
			}
		}
		return s.keepSelf(r, cfg)
	})
	if err != nil {
		return nil, err
	}
	if saved.Channels.Tailscale.Enabled && !was && SourceOf(r) == SourceLocal {
		s.useLocalTailscale(r)
	}
	s.access.Apply(saved.Channels, saved.Access.AllowedLogins)
	s.deps.Log.Info("access channels changed", "open", saved.Channels.Open, "tailscale", saved.Channels.Tailscale.Enabled, "tailcat", saved.Channels.Tailcat.Enabled, "direct", saved.Channels.Direct.Enabled, "by", requesterLabel(r))
	s.hub.Notify()
	return nil, nil
}

// keepSelf 在收紧设置的人自己也会因此被挡住时，先批准这台设备。
func (s *Server) keepSelf(r *http.Request, cfg *config.Config) error {
	if s.access == nil || channelOf(r) == "" || s.access.Keeps(peerOf(r), cfg.Channels, cfg.Access.AllowedLogins) {
		return nil
	}
	return s.access.Trust(peerOf(r))
}

// useLocalTailscale 在刚打开 Tailscale 连入、内置节点又没有登录时，改用本机已在线的 Tailscale，不必再登录。
func (s *Server) useLocalTailscale(r *http.Request) {
	n := s.deps.Node
	if n == nil || n.System() || n.HasState() || !n.ProbeLocal(r.Context()).Online {
		return
	}
	if err := s.setBackend(r, config.BackendSystem); err != nil {
		s.deps.Log.Warn("cannot use the Tailscale on this computer", "err", err)
	}
}

// GET /api/access/channels/{channel}/address：交给控制端的地址。Tailcat 地址整串都是秘密，所以不放在状态里。
func (s *Server) channelAddress(_ http.ResponseWriter, r *http.Request) (any, error) {
	switch r.PathValue("channel") {
	case link.ChannelTailcat:
		a, err := s.access.TailcatAddress()
		return map[string]any{"addresses": []string{a}}, err
	case link.ChannelDirect:
		st, cfg := s.access.Status().Direct, s.deps.Config.Snapshot().Channels.Direct
		if st.State != access.StateOnline {
			return nil, msg.AccessChannelNotOnline()
		}
		hosts := []string{cfg.Bind}
		if ip, err := netip.ParseAddr(cfg.Bind); err != nil || ip.IsUnspecified() {
			hosts = localHosts()
		}
		out := []string{}
		for _, h := range hosts {
			out = append(out, link.Address{Channel: link.ChannelDirect, Host: h, Port: cfg.Port, Fingerprint: st.Fingerprint}.String())
		}
		return map[string]any{"addresses": out}, nil
	}
	return nil, msg.ChannelUnknown()
}

// localHosts 列出本机可能被其他电脑连到的地址，IPv4 在前。
func localHosts() []string {
	addrs, _ := net.InterfaceAddrs()
	var v4, v6 []string
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || !n.IP.IsGlobalUnicast() {
			continue
		}
		if n.IP.To4() != nil {
			v4 = append(v4, n.IP.String())
		} else {
			v6 = append(v6, n.IP.String())
		}
	}
	return append(v4, v6...)
}

// modify 校验并保存配置。内容不对返回 400，存不进去才是服务端的错误。
func (s *Server) modify(change func(*config.Config) error) (*config.Config, error) {
	valid := false
	saved, err := s.deps.Config.Modify(s.deps.Paths.ConfigFile, func(cfg *config.Config) error {
		if err := change(cfg); err != nil {
			return err
		}
		if err := cfg.Validate(); err != nil {
			return httpError{http.StatusBadRequest, err}
		}
		valid = true
		return nil
	})
	if err != nil && valid {
		return nil, msg.ConfigSaveFailed().With(err)
	}
	return saved, err
}

// remoteLabel 是日志里对一个控制端的称呼。
func remoteLabel(p access.Peer) string {
	return cmp.Or(p.Channel, "remote") + ":" + strconv.Quote(p.Name)
}
