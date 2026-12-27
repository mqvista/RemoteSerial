package access

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/envknob"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"

	"rsagent/internal/link"
	"rsagent/internal/secret"
)

// Tailcat：免账号的 WireGuard 隧道，经中继建立，能打洞就直连。对端由公钥认定。

const (
	tailcatStartTimeout = 25 * time.Second
	tailcatRetryMin     = 5 * time.Second
	tailcatRetryMax     = time.Minute
)

// identity 决定 Tailcat 地址：三项都不变，地址才不变。
type identity struct {
	Key          key.NodePrivate      `json:"key"`
	PresharedKey tailcat.PresharedKey `json:"psk"`
	Region       tailcfg.DERPRegionID `json:"region,omitempty"` // 第一次选定后固定
}

func newIdentity() identity {
	return identity{Key: key.NewNode(), PresharedKey: tailcat.NewPresharedKey()}
}

func (h *Host) identityPath() string { return filepath.Join(h.o.Dir, "tailcat.dat") }

func (h *Host) saveIdentity(id identity) error { return secret.WriteJSON(h.identityPath(), id) }

// loadIdentity 读不出已有的文件时返回错误，不擅自生成新的：那会让已发出的地址全部失效。
func (h *Host) loadIdentity() (identity, error) {
	var id identity
	if err := secret.ReadJSON(h.identityPath(), &id); err != nil {
		return id, err
	}
	if !id.Key.IsZero() {
		return id, nil
	}
	id = newIdentity()
	return id, h.saveIdentity(id)
}

// regionPicker 选定中继；saved 是上次用的，0 为没有。
type regionPicker func(ctx context.Context, mapURL string, saved tailcfg.DERPRegionID) (*tailcfg.DERPRegion, error)

// pickRegion 沿用上次的中继，地址才不变；它已从 DERP map 中撤下时改选延迟最低的。
func pickRegion(ctx context.Context, mapURL string, saved tailcfg.DERPRegionID) (*tailcfg.DERPRegion, error) {
	opts := []any{tailcat.ExpandForServer}
	if mapURL != "" {
		opts = append(opts, tailcat.DERPMapURL(mapURL))
	}
	dm, err := tailcat.FetchDERPMap(ctx, opts...)
	if err != nil {
		return nil, err
	}
	if r := dm.Regions[saved]; r != nil {
		return r, nil
	}
	best, err := tailcat.PickBestRegion(ctx, dm)
	if err != nil {
		return nil, err
	}
	if r := dm.Regions[best]; r != nil {
		return r, nil
	}
	return nil, errors.New("no reachable DERP region")
}

func (h *Host) setTailcat(st TailcatStatus, srv *tailcat.Server, addr string) {
	h.mu.Lock()
	h.tc, h.tcServer, h.tcAddr = st, srv, addr
	h.mu.Unlock()
	h.o.OnChange()
}

// runTailcat 保持隧道运行到 ctx 取消；没有网络等失败时逐步拉长间隔重试。
func (h *Host) runTailcat(ctx context.Context, mapURL string) {
	defer h.setTailcat(TailcatStatus{State: StateOff}, nil, "")
	shortenKeepAlive()
	wait := tailcatRetryMin
	for ctx.Err() == nil {
		h.setTailcat(TailcatStatus{State: StateStarting}, nil, "")
		online, err := h.serveTailcat(ctx, mapURL)
		if ctx.Err() != nil {
			return
		}
		if online {
			wait = tailcatRetryMin
		}
		h.o.Log.Warn("tailcat stopped, retrying", "in", wait, "err", err)
		h.setTailcat(TailcatStatus{State: StateError, Detail: fmt.Sprint(err)}, nil, "")
		sleep(ctx, wait)
		wait = min(2*wait, tailcatRetryMax)
	}
}

// serveTailcat 启动一次隧道并接受连接，直到 ctx 取消或出错；online 表示曾经就绪。
func (h *Host) serveTailcat(ctx context.Context, mapURL string) (online bool, err error) {
	id, err := h.loadIdentity()
	if err != nil {
		return false, err
	}
	start, cancel := context.WithTimeout(ctx, tailcatStartTimeout)
	defer cancel()
	region, err := h.pickRegion(start, mapURL, id.Region)
	if err != nil {
		return false, err
	}
	srv := &tailcat.Server{
		Key:          id.Key,
		PresharedKey: id.PresharedKey,
		Region:       region,
		Logf:         func(format string, args ...any) { h.o.Log.Debug("tailcat: " + fmt.Sprintf(format, args...)) },
		// 陌生的公钥也要放进隧道，才能告诉它「等待批准」；被拉黑的连隧道都不给。
		AllowClient: func(k key.NodePublic) bool { return !h.store.isBlocked(k.String()) },
	}
	defer srv.Close()
	ln, err := srv.Listen(start, "tcp", fmt.Sprintf(":%d", link.DefaultPort))
	if err != nil {
		return false, err
	}
	if id.Region != region.RegionID {
		id.Region = region.RegionID
		if err := h.saveIdentity(id); err != nil {
			return false, err
		}
	}
	name := region.RegionName
	if name == "" {
		name = region.RegionCode
	}
	pub := link.ShortKey(id.Key.Public().String())
	h.o.Log.Info("tailcat online", "key", pub, "region", name)
	h.setTailcat(TailcatStatus{State: StateOnline, Key: pub, Region: name}, srv, string(srv.TailcatAddr()))
	h.acceptLoop(ctx, ln, func(c net.Conn) {
		k, ok := srv.PeerKey(c.RemoteAddr())
		if !ok {
			_ = c.Close()
			return
		}
		h.handle(ctx, c, link.ChannelTailcat, k.String(), k.String(), nil)
	})
	// 隧道关闭前先断开连接，对端才收得到结束信号
	h.closeSessions(func(s *session) bool { return s.peer.Channel == link.ChannelTailcat })
	return true, errors.New("listener closed")
}

// forget 让隧道不再认识这个公钥。稍等片刻，先让拒绝的答复送达。
func (h *Host) forget(peerKey string) {
	var k key.NodePublic
	if k.UnmarshalText([]byte(peerKey)) != nil {
		return
	}
	time.AfterFunc(time.Second, func() {
		h.mu.Lock()
		srv := h.tcServer
		h.mu.Unlock()
		if srv != nil {
			srv.DisconnectClient(k)
		}
	})
}

type peerPath struct{ addr, relay string }

// tailcatPaths 返回各公钥当前走的路径：直连地址，或中继的名称。
func tailcatPaths(srv *tailcat.Server) map[string]peerPath {
	if srv == nil {
		return nil
	}
	out := map[string]peerPath{}
	if st := srv.Status(); st != nil {
		for k, p := range st.Peer {
			if p.CurAddr != "" {
				out[k.String()] = peerPath{addr: p.CurAddr}
			} else {
				out[k.String()] = peerPath{relay: p.Relay}
			}
		}
	}
	return out
}

// shortenKeepAlive 把隧道内 TCP 的保活从默认的两小时缩短到 30 秒。隧道里的连接不能逐条设置保活，
// 只有这个进程级开关；不缩短的话，断网的控制端会一直占着串口。用户自己设过环境变量时不改。
func shortenKeepAlive() {
	for name, v := range map[string]string{"TS_NETSTACK_KEEPALIVE_IDLE": "30s", "TS_NETSTACK_KEEPALIVE_INTERVAL": "10s"} {
		if os.Getenv(name) == "" {
			envknob.Setenv(name, v)
		}
	}
}
