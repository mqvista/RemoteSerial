package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/i18n"
	"rsagent/internal/link"
	"rsagent/internal/msg"
	"rsagent/internal/systs"
)

// sysJob 是一次在后台执行的系统 tailscale 操作（安装、启动、配置防火墙），输出供界面轮询显示。
type sysJob struct {
	mu       sync.Mutex
	Action   string       `json:"action"`
	Running  bool         `json:"running"`
	OK       bool         `json:"ok"`
	Problem  *msg.Payload `json:"problem,omitempty"`
	Error    string       `json:"error,omitempty"` // 与 Problem 相同，现成的文字，供 LuCI 使用
	Log      string       `json:"log"`
	Started  time.Time    `json:"started,omitzero"`
	Finished time.Time    `json:"finished,omitzero"`
}

const sysJobLogLimit = 64 << 10

// Write 追加输出，只保留末尾一段。
func (j *sysJob) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.Log += string(p)
	if len(j.Log) > sysJobLogLimit {
		j.Log = j.Log[len(j.Log)-sysJobLogLimit:]
	}
	return len(p), nil
}

func (j *sysJob) snapshot() sysJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	return sysJob{Action: j.Action, Running: j.Running, OK: j.OK, Error: j.Error, Problem: j.Problem, Log: j.Log, Started: j.Started, Finished: j.Finished}
}

var sysActions = map[string]func(context.Context, *sysJob) error{
	"install": func(ctx context.Context, j *sysJob) error { return systs.Install(ctx, j) },
	"start": func(ctx context.Context, j *sysJob) error {
		if err := systs.StartService(ctx, j); err != nil {
			return err
		}
		return systs.EnsureFirewall(ctx, j)
	},
	"firewall": func(ctx context.Context, j *sysJob) error { return systs.EnsureFirewall(ctx, j) },
	// tailscale 没有服务脚本时安装提供它的套件
	"service": func(ctx context.Context, j *sysJob) error { return systs.InstallService(ctx, j) },
}

// POST /api/tailscale/system/{action}：install | start | firewall | service，后台执行，用 GET .../system/job 查看进度。
func (s *Server) handleSystemAction(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	fn, ok := sysActions[action]
	if !ok {
		writeErr(w, http.StatusNotFound, msg.RequestUnknownAction())
		return
	}
	s.sysMu.Lock()
	if s.sysJob != nil && s.sysJob.snapshot().Running {
		s.sysMu.Unlock()
		writeErr(w, http.StatusConflict, msg.RequestBusy())
		return
	}
	job := &sysJob{Action: action, Running: true, Started: time.Now()}
	s.sysJob = job
	s.sysMu.Unlock()
	s.deps.Log.Info("starting system Tailscale operation", "action", action, "by", requesterLabel(r))

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		err := fn(ctx, job)
		job.mu.Lock()
		job.Running = false
		job.Finished = time.Now()
		job.OK = err == nil
		if err != nil {
			job.Error, job.Problem = i18n.Say(err), msg.ProblemOf(err)
		}
		job.mu.Unlock()
		if err != nil {
			s.deps.Log.Error("system Tailscale operation failed", "action", action, "err", err)
		} else {
			s.deps.Log.Info("system Tailscale operation finished", "action", action)
		}
		if s.deps.Node != nil {
			s.deps.Node.RefreshSystem()
		}
		s.hub.Notify()
	}()
	writeJSON(w, http.StatusAccepted, job.snapshot())
}

// GET /api/tailscale/system/job
func (s *Server) handleSystemJob(w http.ResponseWriter, _ *http.Request) {
	s.sysMu.Lock()
	job := s.sysJob
	s.sysMu.Unlock()
	if job == nil {
		writeJSON(w, http.StatusOK, sysJob{})
		return
	}
	writeJSON(w, http.StatusOK, job.snapshot())
}

// POST /api/tailscale/login-interactive：在浏览器中登录，认证链接随状态推送到界面。
func (s *Server) handleTailscaleLoginInteractive(w http.ResponseWriter, r *http.Request) {
	// 改动 tailscaled 的设置要做完：客户端中途离开（关掉页面）也不取消
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
	defer cancel()
	if err := s.deps.Node.LoginInteractive(ctx); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	s.deps.Log.Info("started browser login", "by", requesterLabel(r))
	writeJSON(w, http.StatusAccepted, s.deps.Node.Snapshot())
}

// GET /api/tailscale/local：本机已安装的 Tailscale 能不能用，只读。
func (s *Server) handleTailscaleLocal(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Node.ProbeLocal(r.Context()))
}

// PUT /api/tailscale/backend {"backend":"system"|"embedded"}：切换网络后端并保存。
func (s *Server) handleTailscaleBackend(w http.ResponseWriter, r *http.Request) {
	if channelOf(r) == link.ChannelTailscale {
		writeErr(w, http.StatusForbidden, msg.AccessCutsSelf())
		return
	}
	var req struct {
		Backend string `json:"backend"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, msg.RequestInvalid())
		return
	}
	req.Backend = strings.TrimSpace(req.Backend)
	if req.Backend != config.BackendSystem && req.Backend != config.BackendEmbedded {
		writeErr(w, http.StatusBadRequest, msg.TailscaleBadBackend(req.Backend))
		return
	}
	if err := s.deps.Node.SetBackend(context.WithoutCancel(r.Context()), req.Backend); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	if _, err := s.deps.Config.Modify(s.deps.Paths.ConfigFile, func(cfg *config.Config) error {
		cfg.Tailscale.Backend = req.Backend
		return nil
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, msg.ConfigSaveFailed().With(err))
		return
	}
	s.deps.Log.Info("switched network backend", "backend", req.Backend, "by", requesterLabel(r))
	s.hub.Notify()
	writeJSON(w, http.StatusOK, s.deps.Node.Snapshot())
}
