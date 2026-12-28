package web

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/deploy"
	"rsagent/internal/msg"
)

func (s *Server) deployOptions() deploy.Options {
	exe, err := os.Executable()
	if err == nil {
		if p, err := filepath.EvalSymlinks(exe); err == nil {
			exe = p
		}
	}
	cfg := s.deps.Config.Snapshot()
	o := deploy.Options{
		ExePath: exe,
		DataDir: s.deps.Paths.DataDir,
		Listen:  cfg.Listen,
		UDPPort: cfg.Tailscale.UDPPort,
		Log:     s.deps.Log,
	}
	if cfg.Channels.Direct.Enabled {
		o.DirectPort = cfg.Channels.Direct.Port
	}
	o.TailnetUDP = cfg.Tailscale.EffectiveBackend() == config.BackendSystem && slices.ContainsFunc(cfg.Forwards, func(f config.Forward) bool { return f.Enabled && f.Protocol == "udp" })
	return o
}

// firewallBlocks 判断防火墙是否会拦住已开放的连接：本机 Tailscale 或直连在用，却没有放行规则。
// 内置节点经自己的 UDP 连接收发，没有规则也能连，不算。结果留几秒，状态推送很频繁。
func (s *Server) firewallBlocks(system bool) bool {
	o := s.deployOptions()
	if !system && o.DirectPort == 0 {
		return false
	}
	s.firewall.Lock()
	defer s.firewall.Unlock()
	if now := time.Now(); now.Sub(s.firewall.at) > 3*time.Second || s.firewall.port != o.DirectPort || s.firewall.udp != o.TailnetUDP {
		s.firewall.at, s.firewall.port, s.firewall.udp, s.firewall.blocks = now, o.DirectPort, o.TailnetUDP, !deploy.FirewallOK(o)
	}
	return s.firewall.blocks
}

type deployStatusResponse struct {
	deploy.Status
	Mode     string `json:"mode"`
	HasShell bool   `json:"hasShell"`
}

// GET /api/deploy/status
func (s *Server) handleDeployStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, deployStatusResponse{
		Status:   deploy.GetStatus(s.deployOptions()),
		Mode:     s.deps.Mode,
		HasShell: s.deps.ShowUI != nil,
	})
}

// POST /api/deploy/{action}
func (s *Server) handleDeployAction(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	if !deploy.ValidAction(action) {
		writeErr(w, http.StatusNotFound, msg.RequestUnknownAction())
		return
	}
	opts := s.deployOptions()
	by := requesterLabel(r)
	switch action {
	case deploy.ActionUpdateApply, deploy.ActionUSBBind, deploy.ActionUSBUnbind: // 各有自己的接口
		writeErr(w, http.StatusBadRequest, msg.RequestUnknownAction())
		return
	}

	// macOS 的服务是后台守护进程，弹不出管理员授权框；需要提权的动作由本机窗口
	// （菜单栏程序，在用户的图形会话里）直接执行，见 shell_darwin.go。
	if s.deps.Mode == "service" && runtime.GOOS == "darwin" && deploy.NeedsElevation(opts, action) {
		writeErr(w, http.StatusConflict, msg.DeployNeedsWindow())
		return
	}

	if s.deps.Mode == "service" {
		switch action {
		case deploy.ActionTaskInstall, deploy.ActionTaskRemove, deploy.ActionWebView2Install:
			// 服务跑在 SYSTEM 账户与会话 0，计划任务会注册到错误的用户，安装器界面也看不见。
			writeErr(w, http.StatusConflict, msg.DeployNeedsSession(action))
			return
		case deploy.ActionServiceRemove, deploy.ActionServiceStop, deploy.ActionServiceRestart:
			// 动作会结束本进程，交给独立子进程执行，先回复界面。
			s.deps.Log.Info("service action handed off to a subprocess", "action", action, "by", by)
			if err := deploy.ExecuteDetached(opts, action); err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]any{
				"result": deploy.Result{Action: action, OK: true, Time: time.Now()},
				"status": deploy.GetStatus(opts),
			})
			return
		}
	}

	s.deps.Log.Info("running deploy action", "action", action, "by", by)
	var res deploy.Result
	if d := s.driverFor(action); d != nil {
		res = d.install(
			func(ctx context.Context, progress func(received, total int64)) error {
				return deploy.FetchDriver(ctx, opts, action, progress)
			},
			func() deploy.Result { return deploy.Execute(opts, action) },
			s.hub.Notify)
	} else {
		res = deploy.Execute(opts, action)
	}
	if res.OK {
		s.deps.Log.Info("deploy action finished", "action", action)
	} else {
		s.deps.Log.Warn("deploy action failed", "action", action, "err", res.Problem.In("en"))
	}

	s.firewall.Lock()
	s.firewall.at = time.Time{}
	s.firewall.Unlock()
	s.hub.Notify()

	st := deploy.GetStatus(opts) // 可能要几秒，先查完再让位，回应才来得及送到

	// 服务起来后，本进程的 core 让位给服务；壳继续运行并自动连上服务。
	if res.OK && (action == deploy.ActionServiceInstall || action == deploy.ActionServiceStart) &&
		s.deps.Mode == "standalone" && s.deps.Handoff != nil {
		go func() {
			time.Sleep(2 * time.Second)
			s.deps.Handoff()
		}()
	}
	code := http.StatusOK
	if !res.OK {
		code = http.StatusBadRequest
	}
	writeJSON(w, code, map[string]any{"result": res, "status": st})
}
