package web

import (
	"cmp"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"rsagent/internal/config"
	"rsagent/internal/forward"
	"rsagent/internal/msg"
)

// 端口转发的接口（R-014）。

func (s *Server) forwardList() []forward.Status {
	if s.deps.Forwards == nil {
		return []forward.Status{}
	}
	return s.deps.Forwards.Status()
}

// forwardUpdate 的每个字段都是可选的，只更新提供的项。
type forwardUpdate struct {
	Name     *string `json:"name"`
	Protocol *string `json:"protocol"`
	Target   *string `json:"target"`
	Port     *int    `json:"port"` // 0 表示选一个没有用过的
	Enabled  *bool   `json:"enabled"`

	own bool // Target 是本程序的管理端口
}

func (s *Server) forwardRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/forwards", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"forwards": s.forwardList()})
	})
	api.HandleFunc("POST /api/forwards", func(w http.ResponseWriter, r *http.Request) {
		// 编号不重用：控制端按它保存本机端口，不能通到后来新增的另一个目标
		f := config.Forward{ID: randomID()[:16], Protocol: "tcp", Enabled: true}
		s.changeForwards(w, r, "added", f.ID, func(cfg *config.Config, u forwardUpdate) error {
			set(&f.Protocol, u.Protocol)
			f.Protocol = strings.ToLower(strings.TrimSpace(f.Protocol))
			if err := updateForward(cfg, &f, u); err != nil {
				return err
			}
			cfg.Forwards = append(cfg.Forwards, f)
			return nil
		})
	})
	api.HandleFunc("PATCH /api/forwards/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s.changeForwards(w, r, "changed", id, func(cfg *config.Config, u forwardUpdate) error {
			i := slices.IndexFunc(cfg.Forwards, func(f config.Forward) bool { return f.ID == id })
			if i < 0 {
				return msg.ForwardNotFound()
			}
			f := &cfg.Forwards[i]
			if u.Protocol != nil && *u.Protocol != f.Protocol {
				return msg.ForwardProtocolFixed()
			}
			return updateForward(cfg, f, u)
		})
	})
	api.HandleFunc("DELETE /api/forwards/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s.changeForwards(w, r, "removed", id, func(cfg *config.Config, _ forwardUpdate) error {
			n := len(cfg.Forwards)
			if cfg.Forwards = slices.DeleteFunc(cfg.Forwards, func(f config.Forward) bool { return f.ID == id }); len(cfg.Forwards) == n {
				return msg.ForwardNotFound()
			}
			return nil
		})
	})
}

func updateForward(cfg *config.Config, f *config.Forward, u forwardUpdate) error {
	set(&f.Name, u.Name)
	set(&f.Target, u.Target)
	set(&f.Port, u.Port)
	set(&f.Enabled, u.Enabled)
	f.Target = strings.TrimSpace(f.Target)
	f.Name = cmp.Or(strings.TrimSpace(f.Name), f.Target)
	if f.Port == 0 {
		f.Port = cfg.FreePort(f.Protocol)
	}
	if u.own && f.Protocol == "tcp" {
		return msg.ForwardOwnPort()
	}
	return nil
}

// changeForwards 改动、保存并套用，返回全部转发与改动的编号。
func (s *Server) changeForwards(w http.ResponseWriter, r *http.Request, what, id string, change func(*config.Config, forwardUpdate) error) {
	var u forwardUpdate
	if r.Method != http.MethodDelete {
		if err := decode(w, r, &u); err != nil {
			fail(w, err)
			return
		}
	}
	if s.deps.Forwards == nil {
		fail(w, msg.ForwardUnavailable())
		return
	}
	if u.Target != nil {
		// Own 要读配置，所以在 modify 之外先问。写成主机名的在连接时检查
		a, err := netip.ParseAddrPort(strings.TrimSpace(*u.Target))
		u.own = err == nil && s.deps.Forwards.Own(a)
	}
	s.forwardsMu.Lock() // 保存与套用的先后要一致
	defer s.forwardsMu.Unlock()
	saved, err := s.modify(func(cfg *config.Config) error { return change(cfg, u) })
	if err != nil {
		fail(w, err)
		return
	}
	s.deps.Forwards.Apply(saved.Forwards)
	s.deps.Log.Info("port forwarding "+what, "id", id, "by", requesterLabel(r))
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "forwards": s.forwardList()})
}
