package app

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"runtime"
	"sync"
	"time"

	"rsagent/internal/access"
	"rsagent/internal/bridge"
	"rsagent/internal/buildinfo"
	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/tsnode"
	"rsagent/internal/web"
)

// hostName 是发给对方显示的本机名。
func hostName() string {
	name, _ := os.Hostname()
	return name
}

// newAccess 把 Tailcat 与直连通道接到管理界面和串口桥接上。
func newAccess(paths config.Paths, log *slog.Logger, srv *web.Server, bridges *bridge.Manager, updateWay string, onTailnet func(bool), onChange func()) (*access.Host, error) {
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
		OnActive:  bridges.SetHosted,
		OnTailnet: onTailnet,
		OnChange:  onChange,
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

// admitSerial 认证直接连到串口端口的 tailnet 连接。host 为空时（启动中，或信任名单读不出来）只按设置判断。
func admitSerial(node *tsnode.Node, host func() *access.Host, cfg *config.Config, log *slog.Logger) bridge.AdmitFunc {
	return func(ctx context.Context, c net.Conn, serial string) (net.Conn, string, bool) {
		remote := c.RemoteAddr().String()
		wctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		id, err := node.WhoIs(wctx, remote)
		if err != nil {
			log.Warn("WhoIs failed, connection refused", "serial", serial, "remote", remote, "err", err)
			_ = c.Close()
			return nil, "", false
		}
		label := id.Node
		if id.LoginName != "" && len(id.Tags) == 0 {
			label = id.LoginName + "@" + id.Node
		}
		label += " (" + remote + ")"
		h, code := host(), link.Code("")
		if h == nil {
			if s := cfg.Snapshot(); !access.TailnetOpen(s.Channels, s.Access.AllowedLogins, id) {
				code = link.CodeRejected
			}
		} else if s, why := h.Raw(c, id, serial); why == "" {
			c = s
		} else {
			code = why
		}
		if code == "" {
			return c, label, true
		}
		log.Warn("connection refused", "channel", link.ChannelTailscale, "serial", serial, "remote", label, "code", code)
		reason := "access denied"
		if code == link.CodePairingRequired {
			reason = "waiting for approval"
		}
		_, _ = c.Write([]byte("rsagent: " + reason + "\r\n"))
		_ = c.Close()
		return nil, "", false
	}
}

// tailnetIn 决定 tailnet 侧要不要监听：节点在线，并且开启了「允许连入」。
type tailnetIn struct {
	open, close func()

	mu             sync.Mutex
	on, up, active bool
}

func (t *tailnetIn) update(change func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	change()
	want := t.on && t.up
	if want == t.active {
		return
	}
	if t.active = want; want {
		t.open()
	} else {
		t.close()
	}
}

func (t *tailnetIn) allow(on bool) { t.update(func() { t.on = on }) }
func (t *tailnetIn) stopped()      { t.update(func() { t.up = false }) }

// started 在节点上线时调用。节点重启后旧的监听已失效，先停一次。
func (t *tailnetIn) started() {
	t.stopped()
	t.update(func() { t.up = true })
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
