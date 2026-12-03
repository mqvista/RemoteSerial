package web

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"rsagent/internal/config"
	"rsagent/internal/i18n"
	"rsagent/internal/netproxy"
	"strconv"
	"strings"
	"time"
)

type httpError struct {
	code int
	msg  string
}

func (e httpError) Error() string { return e.msg }

// settingsUpdate 的每个字段都是可选的，只更新提供的项。
type settingsUpdate struct {
	LogLevel      *string   `json:"logLevel"`
	AllowedLogins *[]string `json:"allowedLogins"`
	Listen        *string   `json:"listen"`
	WebPort       *int      `json:"webPort"`
	UDPPort       *int      `json:"udpPort"`
	Hostname      *string   `json:"hostname"`
	ControlURL    *string   `json:"controlURL"`
	Tags          *[]string `json:"tags"`
	UpdateURL     *string   `json:"updateURL"`
	UpdateAuto    *bool     `json:"updateAutoCheck"`
	Language      *string   `json:"language"`   // en | zh-TW | ""（跟随系统）
	StatusFile    *string   `json:"statusFile"` // 状态文件路径，"" 表示不写
}

type settingsResponse struct {
	Config          any      `json:"config"`
	RestartRequired bool     `json:"restartRequired"`
	Applied         []string `json:"applied"`
	Pending         []string `json:"pending"` // 需要重启才生效的项
}

// PUT /api/settings
func (s *Server) handleSettingsPut(w http.ResponseWriter, r *http.Request) {
	var u settingsUpdate
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&u); err != nil {
		writeError(w, http.StatusBadRequest, i18n.Sprintf("请求体格式错误: %v", err))
		return
	}
	resp := settingsResponse{Applied: []string{}, Pending: []string{}}
	updateChanged := false

	saved, err := s.deps.Config.Modify(s.deps.Paths.ConfigFile, func(cfg *config.Config) error {
		resp.Applied = []string{}
		resp.Pending = []string{}
		updateChanged = false

		if u.LogLevel != nil {
			cfg.LogLevel = strings.ToLower(strings.TrimSpace(*u.LogLevel))
		}
		if u.AllowedLogins != nil {
			clean := make([]string, 0, len(*u.AllowedLogins))
			for _, l := range *u.AllowedLogins {
				if l = strings.TrimSpace(l); l != "" {
					clean = append(clean, l)
				}
			}
			if SourceOf(r) == SourceTailnet {
				if id := IdentityOf(r); id != nil && !identityAllowed(clean, id) {
					return httpError{http.StatusBadRequest, i18n.T("白名单不能把当前访问的身份排除在外，否则会切断你自己的连接")}
				}
			}
			cfg.Access.AllowedLogins = clean
		}
		if u.Listen != nil && strings.TrimSpace(*u.Listen) != cfg.Listen {
			cfg.Listen = strings.TrimSpace(*u.Listen)
			resp.Pending = append(resp.Pending, "listen")
		}
		if u.WebPort != nil && *u.WebPort != cfg.Tailscale.WebPort {
			cfg.Tailscale.WebPort = *u.WebPort
			resp.Pending = append(resp.Pending, "webPort")
		}
		if u.UDPPort != nil && *u.UDPPort != cfg.Tailscale.UDPPort {
			cfg.Tailscale.UDPPort = *u.UDPPort
			resp.Pending = append(resp.Pending, "udpPort")
		}
		var (
			nodeHostChanged bool
			newHost         = cfg.Tailscale.Hostname
			newCtrl         = cfg.Tailscale.ControlURL
			nodeTagsChanged bool
			newTags         []string
		)
		if u.Hostname != nil || u.ControlURL != nil {
			if u.Hostname != nil && strings.TrimSpace(*u.Hostname) != "" {
				newHost = strings.TrimSpace(*u.Hostname)
			}
			if u.ControlURL != nil {
				newCtrl = strings.TrimSpace(*u.ControlURL)
			}
			if newHost != cfg.Tailscale.Hostname || newCtrl != cfg.Tailscale.ControlURL {
				nodeHostChanged = true
				cfg.Tailscale.Hostname = newHost
				cfg.Tailscale.ControlURL = newCtrl
			}
		}
		if u.Tags != nil {
			clean := make([]string, 0, len(*u.Tags))
			for _, t := range *u.Tags {
				if t = strings.TrimSpace(t); t != "" {
					clean = append(clean, t)
				}
			}
			if strings.Join(clean, ",") != strings.Join(cfg.Tailscale.Tags, ",") {
				nodeTagsChanged = true
				newTags = clean
				cfg.Tailscale.Tags = clean
			}
		}
		if u.UpdateURL != nil && strings.TrimSpace(*u.UpdateURL) != cfg.Update.URL {
			cfg.Update.URL = strings.TrimSpace(*u.UpdateURL)
			updateChanged = true
		}
		if u.UpdateAuto != nil && *u.UpdateAuto != cfg.Update.AutoCheck {
			cfg.Update.AutoCheck = *u.UpdateAuto
			updateChanged = true
		}
		if u.Language != nil {
			cfg.Language = strings.TrimSpace(*u.Language)
		}
		if u.StatusFile != nil {
			cfg.StatusFile = strings.TrimSpace(*u.StatusFile)
		}
		if err := cfg.Validate(); err != nil {
			return httpError{http.StatusBadRequest, err.Error()}
		}
		if nodeHostChanged && s.deps.Node != nil {
			if err := s.deps.Node.UpdateConfig(newHost, newCtrl); err != nil {
				return httpError{http.StatusConflict, err.Error()}
			}
			resp.Applied = append(resp.Applied, "tailscale")
		} else if nodeHostChanged {
			resp.Applied = append(resp.Applied, "tailscale")
		}
		if nodeTagsChanged && s.deps.Node != nil {
			if err := s.deps.Node.SetTags(newTags); err != nil {
				return httpError{http.StatusConflict, err.Error()}
			}
			resp.Applied = append(resp.Applied, "tags")
		} else if nodeTagsChanged {
			resp.Applied = append(resp.Applied, "tags")
		}
		return nil
	})
	if err != nil {
		var he httpError
		if errors.As(err, &he) {
			writeError(w, he.code, he.msg)
			return
		}
		writeError(w, http.StatusInternalServerError, i18n.Sprintf("保存配置失败: %v", err))
		return
	}

	if u.LogLevel != nil && s.deps.SetLogLevel != nil {
		if err := s.deps.SetLogLevel(saved.LogLevel); err == nil {
			resp.Applied = append(resp.Applied, "logLevel")
		}
	}
	if u.AllowedLogins != nil {
		resp.Applied = append(resp.Applied, "allowedLogins")
	}
	if u.Language != nil {
		i18n.SetLang(i18n.Resolve(saved.Language))
		resp.Applied = append(resp.Applied, "language")
	}
	if u.StatusFile != nil {
		resp.Applied = append(resp.Applied, "statusFile")
	}
	if updateChanged {
		if s.deps.Updater != nil {
			s.deps.Updater.SetConfig(saved.Update.URL, saved.Update.AutoCheck)
		}
		resp.Applied = append(resp.Applied, "update")
	}
	resp.RestartRequired = len(resp.Pending) > 0
	saved.Access.PasswordHash = ""
	saved.Proxy.URL = netproxy.Redact(saved.Proxy.URL)
	resp.Config = saved
	s.deps.Log.Info(i18n.T("设置已更新"), "applied", resp.Applied, "pending", resp.Pending, "by", requesterLabel(r))
	s.hub.Notify()
	writeJSON(w, http.StatusOK, resp)
}

// ProbeResult 是远端本机 TCP 探测的结果，用来区分“远端主机本身连不到目标设备”还是“Tailscale 子网路由/ACL 问题”。
type ProbeResult struct {
	Target     string  `json:"target"`
	OK         bool    `json:"ok"`
	LatencyMs  float64 `json:"latencyMs"`
	LocalAddr  string  `json:"localAddr,omitempty"`
	RemoteAddr string  `json:"remoteAddr,omitempty"`
	Err        string  `json:"err,omitempty"`
}

// POST /api/network/probe {"target": "192.168.0.1:502", "timeoutMs": 3000}
func (s *Server) handleNetworkProbe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Target    string `json:"target"`
		TimeoutMs int    `json:"timeoutMs"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, i18n.T("请求体格式错误"))
		return
	}
	target := strings.TrimSpace(req.Target)
	host, portStr, err := net.SplitHostPort(target)
	if err != nil || host == "" {
		writeError(w, http.StatusBadRequest, i18n.T("地址格式错误，请填写 IP:端口 或 主机:端口"))
		return
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		writeError(w, http.StatusBadRequest, i18n.Errorf("端口必须在 1 到 65535 之间: %d", port).Error())
		return
	}
	timeout := 3 * time.Second
	if req.TimeoutMs > 0 {
		ms := min(max(req.TimeoutMs, 200), 10000)
		timeout = time.Duration(ms) * time.Millisecond
	}

	d := net.Dialer{Timeout: timeout}
	start := time.Now()
	conn, dialErr := d.DialContext(r.Context(), "tcp", target)
	latencyMs := float64(time.Since(start).Microseconds()) / 1000
	res := ProbeResult{
		Target:    target,
		LatencyMs: latencyMs,
	}
	if dialErr != nil {
		res.Err = dialErr.Error()
	} else {
		res.OK = true
		if conn.LocalAddr() != nil {
			res.LocalAddr = conn.LocalAddr().String()
		}
		if conn.RemoteAddr() != nil {
			res.RemoteAddr = conn.RemoteAddr().String()
		}
		_ = conn.Close()
	}
	s.deps.Log.Info(i18n.T("网络探测"), "target", target, "ok", res.OK, "latencyMs", latencyMs, "by", requesterLabel(r))
	writeJSON(w, http.StatusOK, res)
}

// InterfaceInfo 是本机一个 IPv4 网段，供子网路由页一键填入。
type InterfaceInfo struct {
	Name   string `json:"name"`
	IP     string `json:"ip"`
	CIDR   string `json:"cidr"`
	Hidden bool   `json:"hidden"` // 虚拟网卡、tailscale 段等通常不该宣告的
}

// GET /api/network/interfaces
func (s *Server) handleInterfaces(w http.ResponseWriter, _ *http.Request) {
	ifaces, err := net.Interfaces()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := []InterfaceInfo{}
	cgnat := netip.MustParsePrefix("100.64.0.0/10")
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			ip, _ := netip.AddrFromSlice(ipn.IP.To4())
			ones, _ := ipn.Mask.Size()
			pfx := netip.PrefixFrom(ip, ones).Masked()
			info := InterfaceInfo{Name: ifc.Name, IP: ip.String(), CIDR: pfx.String()}
			lname := strings.ToLower(ifc.Name)
			if ip.IsLinkLocalUnicast() || cgnat.Contains(ip) ||
				strings.Contains(lname, "tailscale") || strings.Contains(lname, "virtualbox") ||
				strings.Contains(lname, "vmware") || strings.Contains(lname, "hyper-v") ||
				strings.Contains(lname, "wsl") || strings.Contains(lname, "docker") ||
				strings.Contains(lname, "vethernet") {
				info.Hidden = true
			}
			out = append(out, info)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"interfaces": out})
}
