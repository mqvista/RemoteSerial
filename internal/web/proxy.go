package web

import (
	"encoding/json"
	"net/http"
	"strings"

	"rsagent/internal/config"
	"rsagent/internal/i18n"
	"rsagent/internal/msg"
	"rsagent/internal/netproxy"
	"rsagent/internal/platform"
)

// ProxyControl 由 app 实现：套用前置代理设置。
type ProxyControl interface {
	// Apply 套用新设置（配置已保存）。需要重启或重新连线 Tailscale 时在背景进行。
	Apply(old, p config.Proxy)
	// SystemState 报告是否由 rsagent 管理系统 tailscaled 的代理、服务脚本是否已带上代理设置、最近的错误。
	SystemState() (managed, hooked bool, err error)
}

type proxyInfo struct {
	URL       string `json:"url"` // 密码以 ****** 显示
	Update    bool   `json:"update"`
	Tailscale bool   `json:"tailscale"`
	Backend   string `json:"backend"` // embedded | system
	// System 为真表示 Tailscale 代理写在系统 tailscaled 的服务脚本里（OpenWrt）
	System        bool         `json:"system"`
	SystemHooked  bool         `json:"systemHooked"`
	SystemProblem *msg.Payload `json:"systemProblem,omitempty"`
	SystemError   string       `json:"systemError,omitempty"` // 与 SystemProblem 相同，现成的文字，供 LuCI 使用
	// PackageHTTPOnly 为真表示更新会用 SOCKS5 代理，但套件管理器（opkg、apk）只支持 HTTP 代理
	PackageHTTPOnly bool `json:"packageHttpOnly"`
}

func (s *Server) proxyInfo() proxyInfo {
	p := s.deps.Config.Snapshot().Proxy
	info := proxyInfo{URL: netproxy.Redact(p.URL), Update: p.Update, Tailscale: p.Tailscale, Backend: config.BackendEmbedded}
	if s.deps.Node != nil && s.deps.Node.System() {
		info.Backend = config.BackendSystem
	}
	if s.deps.Proxy != nil {
		var err error
		info.System, info.SystemHooked, err = s.deps.Proxy.SystemState()
		info.SystemError, info.SystemProblem = i18n.Say(err), msg.ProblemOf(err)
	}
	if p.Update && platform.OpenWrt() {
		if u, err := config.ParseProxyURL(p.URL); err == nil && !netproxy.IsHTTP(u) {
			info.PackageHTTPOnly = true
		}
	}
	return info
}

// GET /api/proxy
func (s *Server) handleProxyGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.proxyInfo())
}

// PUT /api/proxy
func (s *Server) handleProxyPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL       string `json:"url"`
		Update    bool   `json:"update"`
		Tailscale bool   `json:"tailscale"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, msg.RequestInvalid().With(err))
		return
	}
	var old, nextProxy config.Proxy
	_, err := s.deps.Config.Modify(s.deps.Paths.ConfigFile, func(cfg *config.Config) error {
		old = cfg.Proxy
		nextProxy = config.Proxy{URL: netproxy.Restore(strings.TrimSpace(req.URL), old.URL), Update: req.Update, Tailscale: req.Tailscale}
		cfg.Proxy = nextProxy
		if err := cfg.Validate(); err != nil {
			return httpError{http.StatusBadRequest, err}
		}
		return nil
	})
	if err != nil {
		if he, ok := err.(httpError); ok {
			writeErr(w, he.code, he.err)
			return
		}
		writeErr(w, http.StatusInternalServerError, msg.ConfigSaveFailed().With(err))
		return
	}
	if s.deps.Proxy != nil {
		s.deps.Proxy.Apply(old, nextProxy)
	}
	s.deps.Log.Info("proxy settings updated", "proxy", netproxy.Redact(nextProxy.URL), "update", nextProxy.Update, "tailscale", nextProxy.Tailscale, "by", requesterLabel(r))
	s.hub.Notify()
	writeJSON(w, http.StatusOK, s.proxyInfo())
}
