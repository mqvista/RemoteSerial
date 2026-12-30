package web

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"rsagent/internal/bridge"
	"rsagent/internal/config"
	"rsagent/internal/i18n"
	"rsagent/internal/msg"
)

// GET /api/serial/ports
func (s *Server) handleSerialPorts(w http.ResponseWriter, _ *http.Request) {
	ports, err := bridge.ListPorts()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, msg.SerialListFailed().With(err))
		return
	}
	if s.deps.Bridges != nil {
		used := s.deps.Bridges.UsedPorts()
		for i := range ports {
			ports[i].UsedBy = used[ports[i].Name]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ports": ports})
}

type bridgeView struct {
	Config config.Bridge  `json:"config"`
	Status *bridge.Status `json:"status,omitempty"`
}

// GET /api/bridges
func (s *Server) handleBridgesGet(w http.ResponseWriter, _ *http.Request) {
	// patch 说明可以逐个修改；控制端据此判断远端的版本够不够新
	writeJSON(w, http.StatusOK, map[string]any{"bridges": s.bridgeViews(), "patch": true})
}

func (s *Server) bridgeViews() []bridgeView {
	statuses := map[string]bridge.Status{}
	if s.deps.Bridges != nil {
		for _, st := range s.deps.Bridges.Status() {
			statuses[st.ID] = st
		}
	}
	cfg := s.deps.Config.Snapshot()
	out := make([]bridgeView, 0, len(cfg.Bridges))
	for _, c := range cfg.Bridges {
		v := bridgeView{Config: c}
		if st, ok := statuses[c.ID]; ok {
			stCopy := st
			v.Status = &stCopy
		}
		out = append(out, v)
	}
	return out
}

// PUT /api/bridges {"bridges": [...]}：整体替换桥接配置。
func (s *Server) handleBridgesPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Bridges []config.Bridge `json:"bridges"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, msg.RequestInvalid().With(err))
		return
	}
	for i := range req.Bridges {
		normalizeBridge(&req.Bridges[i])
	}
	saved, err := s.deps.Config.Modify(s.deps.Paths.ConfigFile, func(cfg *config.Config) error {
		cfg.Bridges = req.Bridges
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
	if s.deps.Bridges != nil {
		s.deps.Bridges.Apply(saved.Bridges)
	}
	s.deps.Log.Info("bridge config updated", "count", len(saved.Bridges), "by", requesterLabel(r))
	writeJSON(w, http.StatusOK, map[string]any{"bridges": s.bridgeViews()})
}

// PATCH /api/bridges/{id}：只改提供的字段，其他串口与没有提供的字段不动，供控制端使用（R-016）。
func (s *Server) handleBridgePatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name         *string  `json:"name"`
		Baud         *int     `json:"baud"`
		DataBits     *int     `json:"dataBits"`
		Parity       *string  `json:"parity"`
		StopBits     *float64 `json:"stopBits"`
		ClientPolicy *string  `json:"clientPolicy"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	d.DisallowUnknownFields() // 不认识的字段悄悄略过，会让人以为已经改了
	if err := d.Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, msg.RequestInvalid().With(err))
		return
	}
	id := r.PathValue("id")
	saved, err := s.deps.Config.Modify(s.deps.Paths.ConfigFile, func(cfg *config.Config) error {
		i := slices.IndexFunc(cfg.Bridges, func(b config.Bridge) bool { return b.ID == id })
		if i < 0 {
			return httpError{http.StatusNotFound, msg.SerialNotFound()}
		}
		b := &cfg.Bridges[i]
		set(&b.Name, req.Name)
		set(&b.Baud, req.Baud)
		set(&b.DataBits, req.DataBits)
		set(&b.Parity, req.Parity)
		set(&b.StopBits, req.StopBits)
		set(&b.ClientPolicy, req.ClientPolicy)
		normalizeBridge(b)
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
	if s.deps.Bridges != nil {
		s.deps.Bridges.Apply(saved.Bridges)
	}
	s.deps.Log.Info("serial port settings updated", "id", id, "by", requesterLabel(r))
	writeJSON(w, http.StatusOK, map[string]any{"bridges": s.bridgeViews(), "patch": true})
}

// POST /api/bridges/{id}/start | stop | kick
func (s *Server) handleBridgeAction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	action := r.PathValue("action")
	if s.deps.Bridges == nil {
		writeErr(w, http.StatusServiceUnavailable, msg.SerialUnavailable())
		return
	}
	found := false
	for _, b := range s.deps.Config.Snapshot().Bridges {
		if b.ID == id {
			found = true
			break
		}
	}
	if !found {
		writeErr(w, http.StatusNotFound, msg.SerialNotFound())
		return
	}
	var err error
	switch action {
	case "start", "stop":
		enabled := action == "start"
		if _, serr := s.deps.Config.Modify(s.deps.Paths.ConfigFile, func(cfg *config.Config) error {
			for i := range cfg.Bridges {
				if cfg.Bridges[i].ID == id {
					cfg.Bridges[i].Enabled = enabled
					return nil
				}
			}
			return httpError{http.StatusNotFound, msg.SerialNotFound()}
		}); serr != nil {
			s.deps.Log.Error("failed to save config", "err", serr)
		}
		err = s.deps.Bridges.SetEnabled(id, enabled)
		if enabled {
			s.deps.Log.Info("bridge started", "id", id, "by", requesterLabel(r))
		} else {
			s.deps.Log.Info("bridge stopped", "id", id, "by", requesterLabel(r))
		}
	case "kick":
		err = s.deps.Bridges.Kick(id)
	default:
		writeErr(w, http.StatusNotFound, msg.RequestUnknownAction())
		return
	}
	resp := map[string]any{"bridges": s.bridgeViews()}
	if err != nil {
		resp["warning"], resp["problem"] = i18n.Say(err), msg.ProblemOf(err)
	}
	writeJSON(w, http.StatusOK, resp)
}

func normalizeBridge(b *config.Bridge) {
	b.ID = strings.TrimSpace(b.ID)
	b.Name = strings.TrimSpace(b.Name)
	b.Port = strings.TrimSpace(b.Port)
	for _, scheme := range []string{config.NetScheme, config.RawScheme} {
		if n := len(scheme); len(b.Port) >= n && strings.EqualFold(b.Port[:n], scheme) {
			b.Port, b.Match = scheme+strings.ToLower(strings.TrimSpace(strings.TrimSuffix(b.Port[n:], "/"))), nil
		}
	}
	b.Virtual = b.Virtual && b.Network()
	b.Parity = strings.ToUpper(strings.TrimSpace(b.Parity))
	if b.Parity == "" {
		b.Parity = "N"
	}
	if b.DataBits == 0 {
		b.DataBits = 8
	}
	if b.StopBits == 0 {
		b.StopBits = 1
	}
	if b.Mode == "" {
		b.Mode = "raw"
	}
	if b.ClientPolicy == "" {
		b.ClientPolicy = "replace"
	}
	if b.Match != nil && b.Match.VID == "" && b.Match.PID == "" && b.Match.Serial == "" {
		b.Match = nil
	}
}
