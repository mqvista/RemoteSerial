package web

import (
	"cmp"
	"errors"
	"net/http"
	"runtime"
	"slices"
	"strings"

	"rsagent/internal/config"
	"rsagent/internal/deploy"
	"rsagent/internal/msg"
	"rsagent/internal/usb"
)

// USB 设备的接口（R-015）。

func (s *Server) usbList() []usb.Status {
	if s.deps.USB == nil {
		return []usb.Status{}
	}
	return s.deps.USB.Status()
}

// withUSB 包装改动 USB 设备的接口，返回全部设备与改动的编号。
func (s *Server) withUSB(what string, run func(w http.ResponseWriter, r *http.Request) (id string, err error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.deps.USB == nil {
			fail(w, msg.UsbUnavailable())
			return
		}
		s.usbMu.Lock() // 保存与套用的先后要一致
		defer s.usbMu.Unlock()
		id, err := run(w, r)
		if err != nil {
			fail(w, err)
			return
		}
		s.deps.Log.Info("USB device "+what, "id", id, "by", requesterLabel(r))
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "usb": s.usbList()})
	}
}

func (s *Server) saveUSB(change func(*config.Config) error) error {
	saved, err := s.modify(change)
	if err == nil {
		s.deps.USB.Apply(saved.USB)
	}
	return err
}

func (s *Server) usbRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/usb", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"usb": s.usbList()})
	})
	api.HandleFunc("GET /api/usb/devices", func(w http.ResponseWriter, r *http.Request) {
		if s.deps.USB == nil {
			fail(w, msg.UsbUnavailable())
			return
		}
		list, err := s.deps.USB.Devices(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"devices": list})
	})
	api.HandleFunc("POST /api/usb", s.withUSB("shared", func(w http.ResponseWriter, r *http.Request) (string, error) {
		var req struct {
			Bus  string `json:"bus"`
			Name string `json:"name"`
		}
		if err := decode(w, r, &req); err != nil {
			return "", err
		}
		list, err := s.deps.USB.Devices(r.Context())
		if err != nil {
			return "", err
		}
		i := slices.IndexFunc(list, func(d usb.Device) bool { return d.Bus == req.Bus })
		if i < 0 {
			return "", msg.UsbNotPlugged()
		}
		d := list[i]
		u := config.USB{
			ID: randomID()[:16], Name: cmp.Or(strings.TrimSpace(req.Name), shorten(d.Name), d.VID+":"+d.PID),
			VID: d.VID, PID: d.PID, Serial: d.Serial, Bus: d.Bus, Enabled: true,
		}
		if runtime.GOOS == "windows" && !d.Bound {
			if err := s.bindUSB(deploy.ActionUSBBind, d.Bus); err != nil {
				return "", err
			}
			u.Bound = true
		}
		return u.ID, s.saveUSB(func(cfg *config.Config) error {
			cfg.USB = append(cfg.USB, u)
			return nil
		})
	}))
	api.HandleFunc("PATCH /api/usb/{id}", s.withUSB("changed", func(w http.ResponseWriter, r *http.Request) (string, error) {
		id := r.PathValue("id")
		var req struct {
			Name    *string `json:"name"`
			Enabled *bool   `json:"enabled"`
		}
		if err := decode(w, r, &req); err != nil {
			return id, err
		}
		return id, s.saveUSB(func(cfg *config.Config) error {
			i := slices.IndexFunc(cfg.USB, func(u config.USB) bool { return u.ID == id })
			if i < 0 {
				return msg.UsbNotFound()
			}
			u := &cfg.USB[i]
			set(&u.Name, req.Name)
			set(&u.Enabled, req.Enabled)
			u.Name = cmp.Or(strings.TrimSpace(u.Name), u.VID+":"+u.PID)
			return nil
		})
	}))
	api.HandleFunc("DELETE /api/usb/{id}", s.withUSB("removed", func(_ http.ResponseWriter, r *http.Request) (string, error) {
		id := r.PathValue("id")
		var old config.USB
		err := s.saveUSB(func(cfg *config.Config) error {
			i := slices.IndexFunc(cfg.USB, func(u config.USB) bool { return u.ID == id })
			if i < 0 {
				return msg.UsbNotFound()
			}
			old = cfg.USB[i]
			cfg.USB = slices.Delete(cfg.USB, i, i+1)
			return nil
		})
		if err != nil || !old.Bound {
			return id, err
		}
		// 已经不再共享；撤销允许要管理员授权，被取消时只是留着，本机以外的人接不进来
		if list, err := s.deps.USB.Devices(r.Context()); err == nil {
			for _, d := range list {
				if d.Bound && d.VID == old.VID && d.PID == old.PID && d.Serial == old.Serial && (old.Serial != "" || d.Bus == old.Bus) {
					if err := s.bindUSB(deploy.ActionUSBUnbind, d.Bus); err != nil {
						s.deps.Log.Warn("the USB device stays bound in usbipd-win", "id", id, "err", err)
					}
				}
			}
		}
		return id, nil
	}))
}

// bindUSB 让 usbipd-win 允许或不再允许共享一个设备，需要时请求管理员授权。
func (s *Server) bindUSB(action, bus string) error {
	o := s.deployOptions()
	o.USBBus = bus
	if res := deploy.Execute(o, action); !res.OK {
		p := res.Problem
		switch {
		case p == nil:
			return msg.UsbTakeOverFailed()
		case p.Code == "":
			return msg.UsbTakeOverFailed().With(errors.New(p.Detail))
		case p.Detail != "":
			return p.Msg.With(errors.New(p.Detail))
		}
		return p.Msg
	}
	return nil
}

// shorten 截到配置允许的长度。
func shorten(s string) string {
	r := []rune(s)
	return string(r[:min(len(r), 64)])
}
