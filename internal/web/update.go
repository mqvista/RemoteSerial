package web

import (
	"context"
	"net/http"
	"rsagent/internal/i18n"
	"rsagent/internal/msg"
	"time"

	"rsagent/internal/deploy"
)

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
func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if s.deps.Updater == nil {
		writeErr(w, http.StatusNotFound, msg.UpdateUnsupported())
		return
	}
	if st := s.deps.Updater.Status(); st.PackageManager != "" {
		if err := s.deps.Updater.ApplyPackages(); err != nil {
			writeErr(w, http.StatusConflict, err)
			return
		}
		s.deps.Log.Info("applying update", "version", st.Downloaded.Version, "manager", st.PackageManager, "by", requesterLabel(r))
		writeJSON(w, http.StatusAccepted, map[string]any{
			"result": deploy.Result{Action: deploy.ActionUpdateApply, OK: true, Time: time.Now(),
				Message: i18n.Sprintf("正在用 %s 安装新版本，rsagent 会自动重新启动，界面稍后自动恢复。", st.PackageManager)},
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

	if s.deps.Mode == "service" {
		if err := deploy.Run(opts, deploy.ActionUpdateApply); err != nil {
			s.deps.Log.Warn("applying the update failed", "err", err)
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		if s.deps.Restart != nil {
			// macOS：服务以用户身份运行，在本进程内重启
			go func() {
				time.Sleep(2 * time.Second)
				s.deps.Restart()
			}()
		} else if err := deploy.ExecuteDetached(opts, deploy.ActionServiceRestart); err != nil {
			writeErr(w, http.StatusInternalServerError, msg.UpdateRestartFailed().With(err))
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{
			"result": deploy.Result{Action: deploy.ActionUpdateApply, OK: true, Time: time.Now(),
				Message: i18n.T("程序已替换，服务将在几秒内重启到新版本。远端托盘程序会自动跟随更新并重启，界面稍后自动恢复。")},
		})
		return
	}

	res := deploy.Execute(opts, deploy.ActionUpdateApply)
	if !res.OK {
		s.deps.Log.Warn("applying the update failed", "msg", res.Message)
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": res.Message, "result": res})
		return
	}
	if s.deps.Restart != nil {
		res.Message = i18n.T("程序已替换，2 秒后自动重启到新版本，界面稍后自动恢复。")
		go func() {
			time.Sleep(2 * time.Second)
			s.deps.Restart()
		}()
	} else {
		res.Message = i18n.T("程序已替换，请重新启动 rsagent。")
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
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
