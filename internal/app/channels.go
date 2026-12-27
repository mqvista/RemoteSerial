package app

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"runtime"

	"rsagent/internal/access"
	"rsagent/internal/bridge"
	"rsagent/internal/buildinfo"
	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/web"
)

// hostName 是发给对方显示的本机名。
func hostName() string {
	name, _ := os.Hostname()
	return name
}

// newAccess 把 Tailcat 与直连通道接到管理界面和串口桥接上。
func newAccess(paths config.Paths, log *slog.Logger, srv *web.Server, bridges *bridge.Manager, updateWay string, onChange func()) (*access.Host, error) {
	return access.New(access.Options{
		Dir: paths.RemoteDir,
		Log: log,
		Web: func(ctx context.Context, ln net.Listener) {
			if err := srv.Serve(ctx, ln, web.SourceRemote); err != nil && !errors.Is(err, net.ErrClosed) {
				log.Warn("remote admin listener stopped", "err", err)
			}
		},
		Serial: func(id string) (access.Device, bool) {
			b, ok := bridges.Get(id)
			return serialDevice{b}, ok
		},
		Info: func() link.Info {
			info := hostInfo(bridges)
			info.Update = updateWay
			return info
		},
		OnActive: bridges.SetHosted,
		OnChange: onChange,
	})
}

// hostInfo 是发给控制端的概况。停用的串口也列出，带上不能使用的原因。
func hostInfo(bridges *bridge.Manager) link.Info {
	info := link.Info{Name: hostName(), Version: buildinfo.Version, OS: runtime.GOOS, Devices: []link.Device{}}
	for _, st := range bridges.Status() {
		b, ok := bridges.Get(st.ID)
		if !ok {
			continue
		}
		info.Devices = append(info.Devices, link.Device{
			Kind: link.TargetSerial, ID: st.ID, Name: cmp.Or(st.Name, st.ID), Port: cmp.Or(st.ResolvedPort, st.Port),
			Params: st.Active, User: st.Client, Code: serialDevice{b}.Check(),
		})
	}
	return info
}

type serialDevice struct{ b *bridge.Bridge }

func (d serialDevice) Check() link.Code {
	switch err := d.b.Ready(); {
	case err == nil:
		return ""
	case errors.Is(err, bridge.ErrBusy):
		return link.CodeBusy
	default:
		return link.CodeDeviceStopped
	}
}

func (d serialDevice) Serve(c net.Conn, label string, control bool) {
	if d.b.ServeConn(c, label, control) != nil {
		_ = c.Close()
	}
}
