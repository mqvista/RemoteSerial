package web

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/i18n"
	"rsagent/internal/msg"
	"rsagent/internal/platform"
	"rsagent/internal/systs"
)

// ConsoleInfo 是本机管理界面的端口与访问设置。
type ConsoleInfo struct {
	Port        int          `json:"port"`
	LAN         bool         `json:"lan"`
	Listen      string       `json:"listen"`
	Bind        string       `json:"bind"`
	WebPort     int          `json:"webPort"` // tailnet 侧端口
	PasswordSet bool         `json:"passwordSet"`
	Live        bool         `json:"live"`              // 修改立即生效；false 表示需要重启
	Problem     *msg.Payload `json:"problem,omitempty"` // 已保存，但有一步没有做成
	Warning     string       `json:"warning,omitempty"` // 与 Problem 相同，现成的文字，供 LuCI 使用
}

func (s *Server) consoleInfo() ConsoleInfo {
	c := s.deps.Config.Snapshot()
	return ConsoleInfo{
		Port:        c.ConsolePort(),
		LAN:         c.Access.LAN,
		Listen:      c.Listen,
		Bind:        c.ConsoleBind(),
		WebPort:     c.Tailscale.WebPort,
		PasswordSet: c.Access.PasswordHash != "",
		Live:        s.deps.Console != nil,
	}
}

// GET /api/console
func (s *Server) handleConsoleGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.consoleInfo())
}

// reservedPorts 是 OpenWrt 上常被系统服务占用的端口（ssh、dns、LuCI）。
var reservedPorts = map[int]string{22: "SSH", 53: "DNS", 80: "LuCI (HTTP)", 443: "LuCI (HTTPS)"}

// checkConsolePort 检查新端口：范围、系统服务、桥接端口。是否已被占用由实际监听判断。
func (s *Server) checkConsolePort(port int) error {
	if port < 1 || port > 65535 {
		return msg.ConfigBadPort(port)
	}
	if name, ok := reservedPorts[port]; ok && platform.OpenWrt() {
		return msg.ConfigPortReserved(port, name)
	}
	for _, b := range s.deps.Config.Snapshot().Bridges {
		if b.TCPPort == port || b.LocalPort == port {
			name := b.Name
			if name == "" {
				name = b.ID
			}
			return msg.ConfigPortUsed(port, name)
		}
	}
	for _, f := range s.deps.Config.Snapshot().Forwards {
		if f.Protocol == "tcp" && f.Port == port {
			return msg.ConfigPortUsed(port, f.Name)
		}
	}
	return nil
}

// PUT /api/console {"port": 7890, "lan": true}
//
// 先在新地址开始监听，成功后才关闭旧的；失败时保持原样并返回错误，不会把自己锁在门外。
func (s *Server) handleConsolePut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Port *int  `json:"port"`
		LAN  *bool `json:"lan"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, msg.RequestInvalid())
		return
	}
	cur := s.deps.Config.Snapshot()
	oldPort := cur.ConsolePort()
	port, lan := oldPort, cur.Access.LAN
	if req.Port != nil {
		port = *req.Port
	}
	if req.LAN != nil {
		lan = *req.LAN
	}
	if !lan && SourceOf(r) == SourceLAN {
		writeErr(w, http.StatusForbidden, msg.AccessCutsSelf())
		return
	}
	if port != oldPort {
		if err := s.checkConsolePort(port); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if port == oldPort && lan == cur.Access.LAN {
		writeJSON(w, http.StatusOK, s.consoleInfo())
		return
	}

	_, err := s.deps.Config.Modify("", func(cfg *config.Config) error {
		host, _, _ := net.SplitHostPort(cfg.Listen)
		cfg.Listen = net.JoinHostPort(host, strconv.Itoa(port))
		cfg.Access.LAN = lan
		// OpenWrt 上两侧共用一个端口：原来相同就一起改
		if cfg.Tailscale.WebPort == oldPort {
			cfg.Tailscale.WebPort = port
		}
		if err := cfg.Validate(); err != nil {
			return httpError{http.StatusBadRequest, err}
		}
		if s.deps.Console != nil {
			if err := s.deps.Console.Apply(cfg.ConsoleBind(), cfg.Tailscale.WebPort); err != nil {
				return httpError{http.StatusConflict, msg.ConfigListenFailed(port).With(err)}
			}
		}
		return nil
	})
	if err != nil {
		var he httpError
		if errors.As(err, &he) {
			writeErr(w, he.code, he.err)
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.deps.Config.Save(s.deps.Paths.ConfigFile); err != nil {
		s.deps.Log.Error("failed to save config", "err", err)
	}
	info := s.consoleInfo()
	fctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	if err := systs.SyncConsoleFirewall(fctx, port, lan); err != nil {
		s.deps.Log.Warn("failed to sync the admin UI firewall rule", "err", err)
		info.Warning, info.Problem = i18n.Say(err), msg.ProblemOf(err)
	}
	cancel()
	s.deps.Log.Info("changed admin UI port and LAN access", "port", port, "lan", lan, "live", info.Live, "by", requesterLabel(r))
	s.hub.Notify()
	writeJSON(w, http.StatusOK, info)
}
