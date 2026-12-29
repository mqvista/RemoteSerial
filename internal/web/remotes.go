package web

import (
	"net/http"
	"slices"
	"strings"

	"rsagent/internal/msg"
	"rsagent/internal/remote"
)

// 控制端的接口：已保存的远端与它们在本机的端口。

// SetRemotes 接上控制端。在开始监听之前调用；不调用时相应接口返回不可用。
func (s *Server) SetRemotes(m *remote.Manager) { s.remotes = m }

func (s *Server) remoteList() []remote.Status {
	if s.remotes == nil {
		return []remote.Status{}
	}
	return s.remotes.Status()
}

// withRemotes 包装需要控制端的接口。run 返回的内容写给对方，nil 时返回全部远端的状态。
func (s *Server) withRemotes(run func(w http.ResponseWriter, r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.remotes == nil {
			fail(w, msg.RemoteUnavailable())
			return
		}
		out, err := run(w, r)
		if err != nil {
			fail(w, err)
			return
		}
		if out == nil {
			out = map[string]any{"remotes": s.remotes.Status(), "publicKey": s.remotes.PublicKey()}
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// viaRemote 把请求转给远端的同名接口。path 中以冒号开头的段取自本机的路径。
func (s *Server) viaRemote(path ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.remotes == nil {
			fail(w, msg.RemoteUnavailable())
			return
		}
		to := slices.Clone(path)
		for i, p := range to {
			if name, ok := strings.CutPrefix(p, ":"); ok {
				to[i] = r.PathValue(name)
			}
		}
		s.remotes.Proxy(w, r, r.PathValue("id"), to, fail)
	}
}

func (s *Server) remoteRoutes(api *http.ServeMux) {
	// 远端串口的监看、状态与常用设置（R-016），内容与本机的同名接口相同
	api.HandleFunc("GET /ws/remotes/{id}/term/{bridge}", s.viaRemote("ws", "term", ":bridge"))
	api.HandleFunc("GET /api/remotes/{id}/bridges", s.viaRemote("api", "bridges"))
	api.HandleFunc("PATCH /api/remotes/{id}/bridges/{bridge}", s.viaRemote("api", "bridges", ":bridge"))
	for _, action := range []string{"start", "stop", "kick"} {
		api.HandleFunc("POST /api/remotes/{id}/bridges/{bridge}/"+action, s.viaRemote("api", "bridges", ":bridge", action))
	}
	api.HandleFunc("GET /api/remotes/{id}/serial/ports", s.viaRemote("api", "serial", "ports"))
	api.HandleFunc("GET /api/remotes", s.withRemotes(func(http.ResponseWriter, *http.Request) (any, error) { return nil, nil }))
	api.HandleFunc("POST /api/remotes", s.withRemotes(func(w http.ResponseWriter, r *http.Request) (any, error) {
		var req struct {
			Name    string `json:"name"`
			Address string `json:"address"`
			Token   string `json:"token"`
		}
		if err := decode(w, r, &req); err != nil {
			return nil, err
		}
		id, err := s.remotes.Add(req.Name, req.Address, req.Token)
		return map[string]string{"id": id}, err
	}))
	// 每个字段都是可选的，只更新提供的项
	api.HandleFunc("PATCH /api/remotes/{id}", s.withRemotes(func(w http.ResponseWriter, r *http.Request) (any, error) {
		var req struct {
			Name    *string `json:"name"`
			Address string  `json:"address"`
			Token   string  `json:"token"`
			Enabled *bool   `json:"enabled"`
		}
		if err := decode(w, r, &req); err != nil {
			return nil, err
		}
		id := r.PathValue("id")
		if req.Name != nil || req.Address != "" || req.Token != "" {
			if err := s.remotes.Update(id, req.Name, req.Address, req.Token); err != nil {
				return nil, err
			}
		}
		if req.Enabled != nil {
			return nil, s.remotes.SetEnabled(id, *req.Enabled)
		}
		return nil, nil
	}))
	api.HandleFunc("DELETE /api/remotes/{id}", s.withRemotes(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.remotes.Remove(r.PathValue("id"))
	}))
	api.HandleFunc("POST /api/remotes/{id}/retry", s.withRemotes(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.remotes.Retry(r.PathValue("id"))
	}))
	api.HandleFunc("POST /api/remotes/{id}/update", s.withRemotes(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.remotes.StartUpdate(r.PathValue("id"))
	}))
	api.HandleFunc("PUT /api/remotes/{id}/forwards", s.withRemotes(func(w http.ResponseWriter, r *http.Request) (any, error) {
		var f remote.Forward
		if err := decode(w, r, &f); err != nil {
			return nil, err
		}
		port, err := s.remotes.SetForward(r.PathValue("id"), f)
		return map[string]int{"port": port}, err
	}))
	api.HandleFunc("DELETE /api/remotes/{id}/forwards", s.withRemotes(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q := r.URL.Query()
		return nil, s.remotes.RemoveForward(r.PathValue("id"), q.Get("target"), q.Get("device"))
	}))
}
