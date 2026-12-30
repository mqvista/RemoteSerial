package app

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"time"

	"tailscale.com/net/tsaddr"

	"rsagent/internal/access"
	"rsagent/internal/bridge"
	"rsagent/internal/buildinfo"
	"rsagent/internal/config"
	"rsagent/internal/forward"
	"rsagent/internal/link"
	"rsagent/internal/msg"
	"rsagent/internal/tsnode"
	"rsagent/internal/usb"
	"rsagent/internal/web"
)

// hostName 是发给对方显示的本机名。
func hostName() string {
	name, _ := os.Hostname()
	return name
}

// newAccess 把 Tailcat 与直连通道接到管理界面和串口桥接上。
func newAccess(paths config.Paths, log *slog.Logger, srv *web.Server, bridges *bridge.Manager, forwards *forward.Manager, usbs *usb.Manager, updateWay string, onTailnet func(bool), onChange func()) (*access.Host, error) {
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
		Forward: func(id string) (access.Forward, bool) { return forwards.Get(id) },
		USB:     func(id string) (access.Forward, bool) { return usbs.Get(id) },
		Info: func() link.Info {
			info := hostInfo(bridges)
			info.Forwards = forwards.Info()
			info.USB = usbs.Info()
			info.Update = updateWay
			return info
		},
		OnActive: func(on bool) {
			bridges.SetHosted(on)
			forwards.SetHosted(on)
		},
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
			Params: st.Active, User: st.Client, Code: deviceCode(b),
		})
	}
	return info
}

// deviceCode 是显示给控制端的原因。设备拔掉后桥接默认仍接受连接、等它插回，只看能不能接入会显示成空闲。
func deviceCode(b *bridge.Bridge) link.Code {
	switch err := b.Unavailable(); {
	case errors.Is(err, bridge.ErrUnplugged):
		return link.CodeDeviceAbsent
	case err != nil:
		return link.CodeDeviceFailed
	}
	return serialDevice{b}.Check()
}

// admitTailnet 认证直接连到串口端口或转发端口的 tailnet 连接，target 是两者之一（link.TargetSerial 等）。
// host 为空时（启动中，或信任名单读不出来）只按设置判断。
func admitTailnet(node *tsnode.Node, host func() *access.Host, cfg *config.Config, log *slog.Logger, target string) func(context.Context, net.Conn, string) (net.Conn, string, bool) {
	return func(ctx context.Context, c net.Conn, device string) (net.Conn, string, bool) {
		remote := c.RemoteAddr().String()
		wctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		id, err := node.WhoIs(wctx, remote)
		if err != nil {
			log.Warn("WhoIs failed, connection refused", target, device, "remote", remote, "err", err)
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
			if !access.TailnetOpen(cfg.Snapshot().Channels) {
				code = link.CodeRejected
			}
		} else if s, why := h.Raw(c, id, target, device); why == "" {
			c = s
		} else {
			code = why
		}
		if code == "" {
			return c, label, true
		}
		log.Warn("connection refused", "channel", link.ChannelTailscale, target, device, "remote", label, "code", code)
		if target == link.TargetSerial { // 其他协议的程序会把这行字当成数据
			reason := "access denied"
			if code == link.CodePairingRequired {
				reason = "waiting for approval"
			}
			_, _ = c.Write([]byte("rsagent: " + reason + "\r\n"))
		}
		_ = c.Close()
		return nil, "", false
	}
}

// ownAdmin 判断一个地址是不是本程序的管理端口，端口转发不能通到那里（R-014）。
func ownAdmin(cfg *config.Config) func(netip.AddrPort) bool {
	return func(a netip.AddrPort) bool {
		c := cfg.Snapshot()
		return ownPort(a, []int{c.ConsolePort()}, []int{c.Tailscale.WebPort})
	}
}

// ownPort 判断 a 是不是本机的地址，并且端口在 local 或 tailnet 中。tailnet 是只监听在 tailnet 地址上的，
// 本机其他地址的同一端口是别的程序。
func ownPort(a netip.AddrPort, local, tailnet []int) bool {
	ip := a.Addr().Unmap().WithZone("")
	if port := int(a.Port()); !slices.Contains(local, port) && (!slices.Contains(tailnet, port) || !tsaddr.IsTailscaleIP(ip)) {
		return false
	}
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	addrs, _ := net.InterfaceAddrs()
	return slices.ContainsFunc(addrs, func(x net.Addr) bool {
		p, err := netip.ParsePrefix(x.String())
		return err == nil && p.Addr().Unmap().WithZone("") == ip
	})
}

// dialSerial 连接网络串口（R-017），在解析出地址之后拦下通往本程序自己的：管理端口把从本机来的请求都当作
// 本机使用者；连到自己给出的串口，数据会无休止地循环。
func dialSerial(node *tsnode.Node, cfg *config.Config) bridge.DialFunc {
	check := func(_, address string, _ syscall.RawConn) error {
		a, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		c := cfg.Snapshot()
		local, tailnet := []int{c.ConsolePort()}, []int{c.Tailscale.WebPort}
		for _, b := range c.Bridges {
			local, tailnet = append(local, b.LocalPort), append(tailnet, b.TCPPort)
		}
		if ownPort(a, local, tailnet) {
			return msg.SerialOwnPort()
		}
		return nil
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return node.DialAny(ctx, &net.Dialer{Control: check}, network, addr)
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
	case errors.Is(err, bridge.ErrUnplugged):
		return link.CodeDeviceAbsent
	default:
		return link.CodeDeviceStopped
	}
}

func (d serialDevice) Serve(c net.Conn, label string, control bool) {
	if d.b.ServeConn(c, label, control) != nil {
		_ = c.Close()
	}
}
