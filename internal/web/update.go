package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"rsagent/internal/buildinfo"
	"rsagent/internal/deploy"
	"rsagent/internal/i18n"
	"rsagent/internal/link"
	"rsagent/internal/msg"
	"rsagent/internal/update"
)

// applying 是正在进行的升级，界面据此盖住整页。每一步都有期限：控制端中途离开时不会一直盖着。
type applying struct {
	mu      sync.Mutex
	version string
	percent int
	until   time.Time
}

func (a *applying) set(version string, percent int, within time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.version, a.percent, a.until = version, percent, time.Now().Add(within)
}

func (a *applying) get() (string, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if time.Now().After(a.until) {
		return "", 0
	}
	return a.version, a.percent
}

// receiving 在收文件时更新进度。
type receiving struct {
	io.Reader
	s           *Server
	version     string
	done, total int64
	at          time.Time
}

func (r *receiving) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	r.done += int64(n)
	if now := time.Now(); r.total > 0 && now.Sub(r.at) > 200*time.Millisecond {
		r.at = now
		r.s.applying.set(r.version, int(min(max(r.done*100/r.total, 1), 100)), 30*time.Second)
		r.s.hub.Notify()
	}
	return n, err
}

// GET /api/update/status
func (s *Server) handleUpdateStatus(w http.ResponseWriter, _ *http.Request) {
	if s.deps.Updater == nil {
		writeErr(w, http.StatusNotFound, msg.UpdateUnsupported())
		return
	}
	writeJSON(w, http.StatusOK, s.deps.Updater.Status())
}

// POST /api/update/check
func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if s.deps.Updater == nil {
		writeErr(w, http.StatusNotFound, msg.UpdateUnsupported())
		return
	}
	st, err := s.deps.Updater.Check(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "status": st})
		return
	}
	s.deps.Log.Info("checking for updates", "current", st.Current, "latest", st.Latest.Version, "available", st.Available, "by", requesterLabel(r))
	writeJSON(w, http.StatusOK, st)
}

// POST /api/update/download：后台下载，进度在 status 里。
func (s *Server) handleUpdateDownload(w http.ResponseWriter, r *http.Request) {
	if s.deps.Updater == nil {
		writeErr(w, http.StatusNotFound, msg.UpdateUnsupported())
		return
	}
	// 下载不绑定请求的 context，请求结束后继续。
	if err := s.deps.Updater.StartDownload(context.Background()); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	s.deps.Log.Info("starting update download", "by", requesterLabel(r))
	writeJSON(w, http.StatusAccepted, s.deps.Updater.Status())
}

// POST /api/update/cancel
func (s *Server) handleUpdateCancel(w http.ResponseWriter, _ *http.Request) {
	if s.deps.Updater == nil {
		writeErr(w, http.StatusNotFound, msg.UpdateUnsupported())
		return
	}
	s.deps.Updater.CancelDownload()
	writeJSON(w, http.StatusOK, s.deps.Updater.Status())
}

// DELETE /api/update/downloaded：删除已下载的程序。
func (s *Server) handleUpdateClear(w http.ResponseWriter, _ *http.Request) {
	if s.deps.Updater == nil {
		writeErr(w, http.StatusNotFound, msg.UpdateUnsupported())
		return
	}
	s.deps.Updater.ClearPending()
	writeJSON(w, http.StatusOK, s.deps.Updater.Status())
}

// POST /api/update/apply：用已下载的程序替换当前程序并重启。
//
// 单进程模式：需要时提权替换文件，然后本进程重启。
// 服务模式：服务进程以 SYSTEM 运行，直接替换；重启服务交给独立子进程，
// 远端托盘程序发现 core 版本变化后会自行替换并重启。
//
// confirmWithin 大于 0 时为远程升级（R-012）：新版本要在这么多秒内得到确认，否则自动换回。
func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if s.deps.Updater == nil {
		writeErr(w, http.StatusNotFound, msg.UpdateUnsupported())
		return
	}
	var req struct {
		ConfirmWithin int `json:"confirmWithin"`
	}
	if r.ContentLength > 0 {
		if err := decode(w, r, &req); err != nil {
			fail(w, err)
			return
		}
	}
	if st := s.deps.Updater.Status(); st.PackageManager != "" {
		if err := s.deps.Updater.ApplyPackages(); err != nil {
			writeErr(w, http.StatusConflict, err)
			return
		}
		s.deps.Log.Info("applying update", "version", st.Downloaded.Version, "manager", st.PackageManager, "by", requesterLabel(r))
		writeJSON(w, http.StatusAccepted, map[string]any{
			"result": deploy.Result{Action: deploy.ActionUpdateApply, OK: true, Time: time.Now()},
		})
		return
	}
	st := s.deps.Updater.Status()
	if st.Downloaded == nil {
		writeErr(w, http.StatusBadRequest, msg.UpdateNotDownloaded())
		return
	}
	if st.Downloading {
		writeErr(w, http.StatusConflict, msg.UpdateDownloading())
		return
	}
	opts := s.deployOptions()
	by := requesterLabel(r)
	s.deps.Log.Info("applying update", "version", st.Downloaded.Version, "mode", s.deps.Mode, "by", by)
	s.applying.set(st.Downloaded.Version, 0, 2*time.Minute)
	s.hub.Notify()
	replaced := false
	defer func() {
		if !replaced {
			s.applying.set("", 0, 0)
			s.hub.Notify()
		}
	}()

	if req.ConfirmWithin > 0 {
		service := s.deps.Mode == "service"
		if deploy.UpdateWay(opts, s.deps.Restart != nil, service) == link.UpdateBlocked {
			writeErr(w, http.StatusConflict, msg.UpdateNeedsPerson())
			return
		}
		within := time.Duration(min(max(req.ConfirmWithin, 20), 3600)) * time.Second
		if err := deploy.BeginTrial(opts, service, s.deps.Paths.ConfigFile, st.Current, within); err != nil {
			s.deps.Log.Error("cannot prepare the rollback, the update was not applied", "err", err)
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}

	if s.deps.Mode == "service" {
		if err := deploy.Run(opts, deploy.ActionUpdateApply); err != nil {
			update.CancelTrial(opts.DataDir)
			s.deps.Log.Warn("applying the update failed", "err", err)
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		replaced = true
		if s.deps.Restart != nil {
			// macOS：服务以用户身份运行，在本进程内重启
			go func() {
				time.Sleep(2 * time.Second)
				s.deps.Restart()
			}()
		} else if err := deploy.ExecuteDetached(opts, deploy.ActionServiceRestart); err != nil {
			replaced = false
			writeErr(w, http.StatusInternalServerError, msg.UpdateRestartFailed().With(err))
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{
			"result": deploy.Result{Action: deploy.ActionUpdateApply, OK: true, Time: time.Now()},
		})
		return
	}

	res := deploy.Execute(opts, deploy.ActionUpdateApply)
	if !res.OK {
		update.CancelTrial(opts.DataDir)
		s.deps.Log.Warn("applying the update failed", "err", res.Problem.In("en"))
		writeJSON(w, http.StatusBadRequest, errorBody{Error: res.Problem.In(string(i18n.Current())), Payload: *res.Problem})
		return
	}
	replaced = s.deps.Restart != nil
	if s.deps.Restart != nil {
		go func() {
			time.Sleep(2 * time.Second)
			s.deps.Restart()
		}()
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res, "restarting": s.deps.Restart != nil})
}

// POST /api/ui/quit：退出本进程（托盘与本进程内的 core）。只接受本机来源，供安装程序和命令行使用。
func (s *Server) handleUIQuit(w http.ResponseWriter, r *http.Request) {
	if SourceOf(r) != SourceLocal {
		writeErr(w, http.StatusForbidden, msg.RequestLocalOnly())
		return
	}
	if s.deps.Quit == nil {
		writeErr(w, http.StatusNotFound, msg.AppCannotQuit())
		return
	}
	s.deps.Log.Info("quit request received", "mode", s.deps.Mode)
	writeJSON(w, http.StatusOK, map[string]string{"result": "quitting"})
	go func() {
		time.Sleep(300 * time.Millisecond)
		s.deps.Quit()
	}()
}

// POST /api/update/auto：一键更新（套件安装时使用，LuCI 页面调用）：在后台依次检查、下载、交给套件管理器安装。
// 立即返回，进度看 GET /api/update/status 的 checking / downloading / installing。
func (s *Server) handleUpdateAuto(w http.ResponseWriter, r *http.Request) {
	if s.deps.Updater == nil {
		writeErr(w, http.StatusNotFound, msg.UpdateUnsupported())
		return
	}
	u := s.deps.Updater
	st := u.Status()
	if st.PackageManager == "" {
		writeErr(w, http.StatusConflict, msg.UpdateNotPackage())
		return
	}
	if st.Checking || st.Downloading || st.Installing {
		writeErr(w, http.StatusConflict, msg.UpdateInProgress())
		return
	}
	by := requesterLabel(r)
	s.deps.Log.Info("starting one-click update", "by", by)
	go func() {
		ctx := context.Background()
		st, err := u.Check(ctx)
		if err != nil || !st.Available {
			return
		}
		if st.Downloaded == nil || st.Downloaded.Version != st.Latest.Version {
			if err := u.StartDownload(ctx); err != nil {
				return
			}
			for u.Status().Downloading {
				time.Sleep(500 * time.Millisecond)
			}
		}
		if d := u.Status().Downloaded; d == nil || d.Version != st.Latest.Version {
			return
		}
		if err := u.ApplyPackages(); err != nil {
			u.SetError(err)
			s.deps.Log.Warn("applying the update failed", "err", err)
		}
	}()
	writeJSON(w, http.StatusAccepted, st)
}

// POST /api/update/offer：控制端送来发布清单，返回本机需要的文件（R-012）。
func (s *Server) handleUpdateOffer(w http.ResponseWriter, r *http.Request) {
	if s.deps.Updater == nil {
		fail(w, msg.UpdateUnsupported())
		return
	}
	var m update.Manifest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&m); err != nil {
		writeErr(w, http.StatusBadRequest, msg.UpdateBadManifest().With(err))
		return
	}
	files, err := s.deps.Updater.Offer(m)
	if err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	s.deps.Log.Info("update offered", "version", m.Version, "files", len(files), "by", requesterLabel(r))
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

// PUT /api/update/file/{sha256}：收下一个安装文件。
func (s *Server) handleUpdateFile(w http.ResponseWriter, r *http.Request) {
	if s.deps.Updater == nil {
		fail(w, msg.UpdateUnsupported())
		return
	}
	version := ""
	if l := s.deps.Updater.Status().Latest; l != nil {
		version = l.Version
	}
	err := s.deps.Updater.Receive(r.PathValue("sha256"), &receiving{Reader: r.Body, s: s, version: version, total: r.ContentLength})
	defer s.hub.Notify()
	if err != nil {
		s.applying.set("", 0, 0)
		writeErr(w, http.StatusConflict, err)
		return
	}
	s.applying.set(version, 0, 30*time.Second)
	writeJSON(w, http.StatusOK, s.deps.Updater.Status())
}

// POST /api/update/confirm：确认新版本运行正常，不再换回。
func (s *Server) handleUpdateConfirm(w http.ResponseWriter, r *http.Request) {
	if err := update.ConfirmTrial(s.deps.Paths.DataDir, buildinfo.Version); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	s.deps.Log.Info("the new version is confirmed", "version", buildinfo.Version, "by", requesterLabel(r))
	s.hub.Notify()
	w.WriteHeader(http.StatusNoContent)
}
