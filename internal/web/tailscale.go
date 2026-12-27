package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"rsagent/internal/config"
	"rsagent/internal/i18n"
	"rsagent/internal/link"
	"strings"
	"time"
)

type loginRequest struct {
	AuthKey    string   `json:"authKey"`
	Hostname   string   `json:"hostname"`
	ControlURL string   `json:"controlURL"`
	Tags       []string `json:"tags"` // OAuth client secret 登录时必填
}

// POST /api/tailscale/login：首次入网。auth key 只在内存中传递，不记录日志。
func (s *Server) handleTailscaleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, i18n.T("请求体格式错误"))
		return
	}
	req.AuthKey = strings.TrimSpace(req.AuthKey)
	req.Hostname = strings.TrimSpace(req.Hostname)
	req.ControlURL = strings.TrimSpace(req.ControlURL)
	if req.AuthKey == "" && !s.deps.Node.HasState() {
		writeError(w, http.StatusBadRequest, i18n.T("auth key 不能为空"))
		return
	}
	tags := make([]string, 0, len(req.Tags))
	for _, t := range req.Tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if !strings.HasPrefix(t, "tag:") {
			writeError(w, http.StatusBadRequest, i18n.Sprintf("tag 必须以 tag: 开头: %s", t))
			return
		}
		tags = append(tags, t)
	}

	// 节点在运行但卡在需要登录的状态：先停掉，让下面的改名、改 tag 和重新登录都能进行。
	if st := s.deps.Node.Snapshot().State; req.AuthKey != "" && !s.deps.Node.System() && (st == "NeedsLogin" || st == "NeedsMachineAuth" || st == "Error") {
		if err := s.deps.Node.Stop(); err != nil {
			s.deps.Log.Warn(i18n.T("重新登录前停止节点失败"), "err", err)
		}
	}
	cur := s.deps.Config.Snapshot()
	if req.Hostname != "" || req.ControlURL != cur.Tailscale.ControlURL {
		if err := s.deps.Node.UpdateConfig(req.Hostname, req.ControlURL); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		if _, err := s.deps.Config.Modify(s.deps.Paths.ConfigFile, func(cfg *config.Config) error {
			if req.Hostname != "" {
				cfg.Tailscale.Hostname = req.Hostname
			}
			cfg.Tailscale.ControlURL = req.ControlURL
			return nil
		}); err != nil {
			s.deps.Log.Error(i18n.T("保存配置失败"), "err", err)
		}
	}

	// system 后端在这里同步登录；客户端中途离开也要做完，免得 tailscaled 的设置只改了一半
	sctx, scancel := context.WithTimeout(context.WithoutCancel(r.Context()), 60*time.Second)
	err := s.deps.Node.Start(sctx, req.AuthKey, tags)
	scancel()
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	cur = s.deps.Config.Snapshot()
	if len(tags) > 0 && strings.Join(tags, ",") != strings.Join(cur.Tailscale.Tags, ",") {
		if _, err := s.deps.Config.Modify(s.deps.Paths.ConfigFile, func(cfg *config.Config) error {
			cfg.Tailscale.Tags = tags
			return nil
		}); err != nil {
			s.deps.Log.Error(i18n.T("保存配置失败"), "err", err)
		}
	}
	s.deps.Log.Info(i18n.T("已发起 Tailscale 登录"), "hostname", s.deps.Config.Snapshot().Tailscale.Hostname, "tags", tags, "oauth", strings.HasPrefix(req.AuthKey, "tskey-client-"), "by", requesterLabel(r))
	writeJSON(w, http.StatusAccepted, s.deps.Node.Snapshot())
}

// POST /api/tailscale/start：用已有状态启动。
func (s *Server) handleTailscaleStart(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Node.Start(r.Context(), "", nil); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, s.deps.Node.Snapshot())
}

// POST /api/tailscale/stop：停止但保留登录状态。
func (s *Server) handleTailscaleStop(w http.ResponseWriter, r *http.Request) {
	if channelOf(r) == link.ChannelTailscale {
		writeError(w, http.StatusForbidden, i18n.T("从 tailnet 侧停止节点会切断你自己的连接，请在远端本机操作"))
		return
	}
	if err := s.deps.Node.Stop(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.deps.Node.Snapshot())
}

// POST /api/tailscale/logout：退出并清除状态。
func (s *Server) handleTailscaleLogout(w http.ResponseWriter, r *http.Request) {
	if channelOf(r) == link.ChannelTailscale {
		writeError(w, http.StatusForbidden, i18n.T("从 tailnet 侧退出登录会切断你自己的连接，请在远端本机操作"))
		return
	}
	if err := s.deps.Node.Logout(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.deps.Node.Snapshot())
}

// GET /api/tailscale/status
func (s *Server) handleTailscaleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Node.Snapshot())
}

// GET /api/tailscale/peers
func (s *Server) handleTailscalePeers(w http.ResponseWriter, r *http.Request) {
	peers, err := s.deps.Node.Peers(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"peers": peers})
}

// GET /api/tailscale/routes
func (s *Server) handleTailscaleRoutesGet(w http.ResponseWriter, r *http.Request) {
	rs, err := s.deps.Node.Routes(r.Context())
	if err != nil {
		s.deps.Log.Warn(i18n.T("读取路由状态失败"), "err", err)
	}
	writeJSON(w, http.StatusOK, rs)
}

// PUT /api/tailscale/routes {"routes": ["192.168.10.0/24"]}
func (s *Server) handleTailscaleRoutesPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Routes []string `json:"routes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, i18n.T("请求体格式错误"))
		return
	}
	clean := make([]string, 0, len(req.Routes))
	for _, rt := range req.Routes {
		if rt = strings.TrimSpace(rt); rt != "" {
			clean = append(clean, rt)
		}
	}
	if _, err := s.deps.Config.Modify(s.deps.Paths.ConfigFile, func(cfg *config.Config) error {
		cfg.Tailscale.AdvertiseRoutes = clean
		if err := cfg.Validate(); err != nil {
			return httpError{http.StatusBadRequest, err.Error()}
		}
		if err := s.deps.Node.SetAdvertiseRoutesConfig(r.Context(), clean); err != nil {
			return httpError{http.StatusBadRequest, err.Error()}
		}
		return nil
	}); err != nil {
		var he httpError
		if errors.As(err, &he) {
			writeError(w, he.code, he.msg)
			return
		}
		writeError(w, http.StatusInternalServerError, i18n.Sprintf("保存配置失败: %v", err))
		return
	}
	s.deps.Log.Info(i18n.T("已更新子网路由"), "routes", clean, "by", requesterLabel(r))
	rs, _ := s.deps.Node.Routes(r.Context())
	writeJSON(w, http.StatusOK, rs)
}

// POST /api/tailscale/ping {"ip": "100.x.y.z"}
func (s *Server) handleTailscalePing(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IP string `json:"ip"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, i18n.T("请求体格式错误"))
		return
	}
	res, err := s.deps.Node.Ping(r.Context(), req.IP)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": res})
}

// GET /api/tailscale/netcheck
func (s *Server) handleTailscaleNetcheck(w http.ResponseWriter, r *http.Request) {
	rep, err := s.deps.Node.Netcheck(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	s.deps.Log.Info(i18n.T("netcheck 完成"), "udp", rep.UDP, "hardNAT", rep.HardNAT != nil && *rep.HardNAT, "preferredDERP", rep.PreferredDERP, "by", requesterLabel(r))
	writeJSON(w, http.StatusOK, rep)
}

func requesterLabel(r *http.Request) string {
	if id := IdentityOf(r); id != nil {
		return id.LoginName + "@" + id.Node
	}
	switch SourceOf(r) {
	case SourceLAN:
		return "lan:" + remoteIP(r).String()
	case SourceRemote:
		return remoteLabel(peerOf(r))
	}
	return "local"
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
