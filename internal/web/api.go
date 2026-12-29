package web

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"rsagent/internal/bridge"
	"rsagent/internal/buildinfo"
	"rsagent/internal/deploy"
	"rsagent/internal/forward"
	"rsagent/internal/i18n"
	"rsagent/internal/link"
	"rsagent/internal/logging"
	"rsagent/internal/msg"
	"rsagent/internal/netproxy"
	"rsagent/internal/platform"
	"rsagent/internal/remote"
	"rsagent/internal/tsnode"
	"rsagent/internal/usb"
	"rsagent/internal/vserial"
)

func (s *Server) routes() {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/status", s.handleStatus)
	api.HandleFunc("GET /api/version", s.handleVersion)
	api.HandleFunc("GET /api/logs", s.handleLogs)
	api.HandleFunc("GET /api/settings", s.handleSettingsGet)
	api.HandleFunc("PUT /api/settings", s.handleSettingsPut)
	api.HandleFunc("GET /api/proxy", s.handleProxyGet)
	api.HandleFunc("PUT /api/proxy", s.handleProxyPut)
	api.HandleFunc("POST /api/language/follow", s.handleLanguageFollow)
	api.HandleFunc("GET /api/network/interfaces", s.handleInterfaces)
	api.HandleFunc("POST /api/network/probe", s.handleNetworkProbe)

	api.HandleFunc("GET /api/tailscale/status", s.handleTailscaleStatus)
	api.HandleFunc("POST /api/tailscale/login", s.handleTailscaleLogin)
	api.HandleFunc("POST /api/tailscale/start", s.handleTailscaleStart)
	api.HandleFunc("POST /api/tailscale/stop", s.handleTailscaleStop)
	api.HandleFunc("POST /api/tailscale/logout", s.handleTailscaleLogout)
	api.HandleFunc("GET /api/tailscale/peers", s.handleTailscalePeers)
	api.HandleFunc("GET /api/tailscale/routes", s.handleTailscaleRoutesGet)
	api.HandleFunc("PUT /api/tailscale/routes", s.handleTailscaleRoutesPut)
	api.HandleFunc("POST /api/tailscale/ping", s.handleTailscalePing)
	api.HandleFunc("GET /api/tailscale/netcheck", s.handleTailscaleNetcheck)
	api.HandleFunc("POST /api/tailscale/login-interactive", s.handleTailscaleLoginInteractive)
	api.HandleFunc("PUT /api/tailscale/backend", s.handleTailscaleBackend)
	api.HandleFunc("POST /api/tailscale/system/{action}", s.handleSystemAction)
	api.HandleFunc("GET /api/tailscale/system/job", s.handleSystemJob)

	api.HandleFunc("POST /api/bridges/{id}/capture/start", s.handleCaptureStart)
	api.HandleFunc("POST /api/bridges/{id}/capture/stop", s.handleCaptureStop)
	api.HandleFunc("GET /api/captures", s.handleCapturesList)
	api.HandleFunc("GET /api/captures/{name}", s.handleCaptureDownload)
	api.HandleFunc("DELETE /api/captures/{name}", s.handleCaptureDelete)

	api.HandleFunc("GET /api/serial/ports", s.handleSerialPorts)
	api.HandleFunc("GET /api/bridges", s.handleBridgesGet)
	api.HandleFunc("PUT /api/bridges", s.handleBridgesPut)
	api.HandleFunc("PATCH /api/bridges/{id}", s.handleBridgePatch)
	api.HandleFunc("POST /api/bridges/{id}/{action}", s.handleBridgeAction)

	api.HandleFunc("POST /api/ui/show", s.handleUIShow)
	api.HandleFunc("POST /api/ui/quit", s.handleUIQuit)
	api.HandleFunc("GET /api/update/status", s.handleUpdateStatus)
	api.HandleFunc("POST /api/update/check", s.handleUpdateCheck)
	api.HandleFunc("POST /api/update/download", s.handleUpdateDownload)
	api.HandleFunc("POST /api/update/cancel", s.handleUpdateCancel)
	api.HandleFunc("DELETE /api/update/downloaded", s.handleUpdateClear)
	api.HandleFunc("POST /api/update/apply", s.handleUpdateApply)
	api.HandleFunc("POST /api/update/offer", s.handleUpdateOffer)
	api.HandleFunc("PUT /api/update/file/{sha256}", s.handleUpdateFile)
	api.HandleFunc("POST /api/update/confirm", s.handleUpdateConfirm)
	api.HandleFunc("POST /api/update/auto", s.handleUpdateAuto)
	api.HandleFunc("GET /api/deploy/status", s.handleDeployStatus)
	api.HandleFunc("POST /api/deploy/{action}", s.handleDeployAction)
	api.HandleFunc("POST /api/deploy/{action}/cancel", s.handleDriverCancel)

	api.HandleFunc("GET /api/session", s.handleSession)
	api.HandleFunc("POST /api/session/login", s.handleSessionLogin)
	api.HandleFunc("POST /api/session/logout", s.handleSessionLogout)
	api.HandleFunc("POST /api/session/token", s.handleSessionToken)
	api.HandleFunc("PUT /api/session/password", s.handleSessionPassword)
	api.HandleFunc("GET /api/console", s.handleConsoleGet)
	api.HandleFunc("PUT /api/console", s.handleConsolePut)

	s.accessRoutes(api)
	s.forwardRoutes(api)
	s.usbRoutes(api)
	s.remoteRoutes(api)
	api.HandleFunc("GET "+link.UpgradePath, s.handleLink)
	api.HandleFunc("GET /ws/events", s.handleEvents)
	api.HandleFunc("GET /ws/term/{id}", s.handleTerminal)

	s.mux.Handle("/api/", s.authMiddleware(api))
	s.mux.Handle("/ws/", s.authMiddleware(api))
	s.mux.Handle("/", s.authMiddleware(staticHandler()))
}

// StatusResponse 是 GET /api/status 与事件推送共用的总览结构。
type StatusResponse struct {
	Host           string           `json:"host"`
	Version        string           `json:"version"`
	Commit         string           `json:"commit"`
	Mode           string           `json:"mode"`
	Platform       string           `json:"platform"`                  // windows | darwin | linux | openwrt
	PlatformVer    string           `json:"platformVersion,omitempty"` // OpenWrt 版本
	UptimeSec      int64            `json:"uptimeSec"`
	DataDir        string           `json:"dataDir"`
	Listen         string           `json:"listen"`
	Source         Source           `json:"source,omitempty"`
	Identity       *tsnode.Identity `json:"identity,omitempty"`
	Language       string           `json:"language"`     // 当前界面语言 en | zh-TW
	LanguageAuto   bool             `json:"languageAuto"` // 配置未指定，跟随系统
	Tailscale      tsnode.Snapshot  `json:"tailscale"`
	WebPort        int              `json:"webPort"`
	Bridges        []bridge.Status  `json:"bridges"`
	Forwards       []forward.Status `json:"forwards"`
	USB            []usb.Status     `json:"usb"`
	Update         UpdateSummary    `json:"update"`
	Access         *AccessView      `json:"access,omitempty"` // 通道与接入；空表示不可用
	Remotes        []remote.Status  `json:"remotes"`
	VirtualSerial  VirtualSerial    `json:"virtualSerial"`
	USBShare       USBSupport       `json:"usbShare"`       // 能不能共享本机的 USB 设备
	USBUse         USBSupport       `json:"usbUse"`         // 能不能使用远端的；要的驱动与虚拟串口相同
	FirewallBlocks bool             `json:"firewallBlocks"` // 防火墙会拦住已开放的连接
}

// VirtualSerial 是本机能不能提供虚拟串口。
type VirtualSerial struct {
	Supported  bool            `json:"supported"`
	Installed  bool            `json:"installed"`            // 驱动已安装
	Optional   bool            `json:"optional"`             // 没有驱动也能建立，只是没有 DTR、RTS
	URL        string          `json:"url,omitempty"`        // 驱动的下载地址，供改用浏览器下载
	Installing *DriverProgress `json:"installing,omitempty"` // 正在下载或安装驱动
}

// USBSupport 是 USB 设备的一个方向（R-015）。
type USBSupport struct {
	Supported  bool            `json:"supported"`
	Installed  bool            `json:"installed"` // 需要的组件已安装
	URL        string          `json:"url,omitempty"`
	Installing *DriverProgress `json:"installing,omitempty"`
}

// UpdateSummary 是总览里的更新提示。
type UpdateSummary struct {
	Available  bool   `json:"available"`
	Latest     string `json:"latest,omitempty"`
	Downloaded string `json:"downloaded,omitempty"`
	// 正在换成哪个版本：从收下对方送来的文件开始，到程序重启或失败为止
	Applying string `json:"applying,omitempty"`
	Percent  int    `json:"percent,omitempty"` // 收文件的进度，0 为没有进度可报
}

func (s *Server) buildStatus(r *http.Request) StatusResponse {
	cfg := s.deps.Config.Snapshot()
	host, _ := os.Hostname()
	resp := StatusResponse{
		Host:          host,
		Version:       buildinfo.Version,
		Commit:        buildinfo.Commit,
		Mode:          s.deps.Mode,
		Platform:      platform.Name(),
		PlatformVer:   platform.OpenWrtRelease(),
		UptimeSec:     int64(time.Since(s.deps.StartedAt).Seconds()),
		DataDir:       s.deps.Paths.DataDir,
		Listen:        cfg.Listen,
		Language:      string(i18n.Current()),
		LanguageAuto:  cfg.Language == "",
		WebPort:       cfg.Tailscale.WebPort,
		Bridges:       []bridge.Status{},
		Forwards:      s.forwardList(),
		Access:        s.accessView(),
		Remotes:       s.remoteList(),
		VirtualSerial: VirtualSerial{Supported: vserial.Supported(), Installed: vserial.Installed(), Optional: vserial.Optional, URL: deploy.DriverURL(s.driver.action), Installing: s.driver.progress()},
		USB:           s.usbList(),
		USBShare:      USBSupport{Supported: usb.CanShare(), Installed: usb.ShareInstalled(), URL: deploy.DriverURL(s.usbipd.action), Installing: s.usbipd.progress()},
		USBUse:        USBSupport{Supported: usb.CanUse(), Installed: usb.UseInstalled()},
	}
	if r != nil {
		resp.Source = SourceOf(r)
		resp.Identity = IdentityOf(r)
	}
	if s.deps.Node != nil {
		resp.Tailscale = s.deps.Node.Snapshot()
	}
	resp.FirewallBlocks = s.firewallBlocks(cfg.Channels.Tailscale.Enabled && resp.Tailscale.Backend == "system" && resp.Tailscale.State == "Running")
	if s.deps.Bridges != nil {
		resp.Bridges = s.deps.Bridges.Status()
	}
	if s.deps.Updater != nil {
		st := s.deps.Updater.Status()
		resp.Update.Available = st.Available
		if st.Latest != nil {
			resp.Update.Latest = st.Latest.Version
		}
		if st.Downloaded != nil {
			resp.Update.Downloaded = st.Downloaded.Version
		}
		resp.Update.Applying, resp.Update.Percent = s.applying.get()
		if st.Installing && resp.Update.Applying == "" {
			resp.Update.Applying = resp.Update.Latest
		}
	}
	return resp
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildStatus(r))
}

func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version":      buildinfo.Version,
		"commit":       buildinfo.Commit,
		"date":         buildinfo.Date,
		"dependencies": buildinfo.Deps(),
	})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	n := 500
	if v := r.URL.Query().Get("n"); v != "" {
		if i, err := strconv.Atoi(v); err == nil && i > 0 && i <= 5000 {
			n = i
		}
	}
	level := slog.LevelDebug
	if v := r.URL.Query().Get("level"); v != "" {
		if l, err := logging.ParseLevel(v); err == nil {
			level = l
		}
	}
	entries := s.deps.Ring.Last(n, level)
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

// handleUIShow 由第二个实例调用，唤起本进程的窗口。只接受本机来源。
func (s *Server) handleUIShow(w http.ResponseWriter, r *http.Request) {
	if SourceOf(r) != SourceLocal {
		writeErr(w, http.StatusForbidden, msg.RequestLocalOnly())
		return
	}
	if s.deps.ShowUI == nil {
		writeErr(w, http.StatusNotFound, msg.AppNoWindow())
		return
	}
	s.deps.ShowUI()
	writeJSON(w, http.StatusOK, map[string]string{"result": "shown"})
}

// POST /api/language/follow {"lang": "zh-tw"}：LuCI 页面打开时告诉 rsagent 它正在使用的语言。
// 只在配置未指定语言（跟随系统）时切换，且不写入配置；只接受本机来源（rpcd 插件经 rsagent ctl 调用）。
func (s *Server) handleLanguageFollow(w http.ResponseWriter, r *http.Request) {
	if SourceOf(r) != SourceLocal {
		writeErr(w, http.StatusForbidden, msg.RequestLocalOnly())
		return
	}
	var req struct {
		Lang string `json:"lang"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, msg.RequestInvalid())
		return
	}
	followed := false
	if s.deps.Config.Snapshot().Language == "" {
		l := i18n.Normalize(req.Lang)
		if l == "" {
			l = i18n.EN
		}
		if l != i18n.Current() {
			i18n.SetLang(l)
			s.hub.Notify()
		}
		followed = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"language": string(i18n.Current()), "followed": followed})
}

func (s *Server) handleSettingsGet(w http.ResponseWriter, _ *http.Request) {
	// 配置里只有局域网密码的哈希算敏感项，去掉后整体返回。auth key 不落盘。
	c := s.deps.Config.Snapshot()
	c.Access.PasswordHash = ""
	c.Proxy.URL = netproxy.Redact(c.Proxy.URL)
	writeJSON(w, http.StatusOK, c)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}
