package app

import (
	"context"
	"errors"
	"log/slog"
	"net"

	"rsagent/internal/access"
	"rsagent/internal/bridge"
	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/web"
)

// newAccess 把 Tailcat 与直连通道接到管理界面和串口桥接上。
func newAccess(paths config.Paths, log *slog.Logger, srv *web.Server, bridges *bridge.Manager, onChange func()) (*access.Host, error) {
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
		OnActive: bridges.SetHosted,
		OnChange: onChange,
	})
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
