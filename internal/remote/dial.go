package remote

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/tailscale/tailcat"

	"rsagent/internal/link"
	"rsagent/internal/msg"
)

// dialer 建立到一台远端的安全连接，三个通道各一种实现。
type dialer interface {
	// dial 返回可以直接握手（link.Open）的连接。
	dial(ctx context.Context) (net.Conn, error)
	// trackPath 报告 c 所走的路径，直到 ctx 取消或不再变化。
	trackPath(ctx context.Context, c net.Conn, report func(Path))
	// reset 丢弃通道自身的状态，下次重新建立。
	reset()
	close()
}

func (m *Manager) newDialer(address string) dialer {
	a, err := link.ParseAddress(address)
	switch {
	case err != nil:
		return failed{err}
	case a.Channel == link.ChannelTailcat:
		return &tailcatDialer{m: m, addr: tailcat.Addr(a.Tailcat)}
	case a.Channel == link.ChannelDirect:
		return directDialer{m, a}
	default:
		return tailnetDialer{m, a}
	}
}

func hostPort(a link.Address) string { return net.JoinHostPort(a.Host, strconv.Itoa(a.Port)) }

// failed 用于保存的地址已无法识别的远端。
type failed struct{ err error }

func (d failed) dial(context.Context) (net.Conn, error)        { return nil, d.err }
func (failed) trackPath(context.Context, net.Conn, func(Path)) {}
func (failed) reset()                                          {}
func (failed) close()                                          {}

// directDialer：TLS，只认保存的证书指纹。
type directDialer struct {
	m    *Manager
	addr link.Address
}

// 与被控端相同的保活，约 25 秒内发现断网。
var directKeepAlive = net.KeepAliveConfig{Enable: true, Idle: 10 * time.Second, Interval: 5 * time.Second, Count: 3}

func (d directDialer) dial(ctx context.Context) (net.Conn, error) {
	cert, _, err := link.LoadCert(d.m.o.Dir)
	if err != nil {
		return nil, err
	}
	c, err := (&net.Dialer{KeepAliveConfig: directKeepAlive}).DialContext(ctx, "tcp", hostPort(d.addr))
	if err != nil {
		return nil, err
	}
	// 证书是自签的，不看签发者与有效期。指纹不符时握手失败，令牌不会发出去
	tc := tls.Client(c, &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
		// 表明自己是哪一台，对方据此批准
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &cert, nil },
		VerifyConnection: func(cs tls.ConnectionState) error {
			if sum := sha256.Sum256(cs.PeerCertificates[0].Raw); hex.EncodeToString(sum[:]) != d.addr.Fingerprint {
				return msg.RemoteFingerprintMismatch()
			}
			return nil
		},
	})
	if err := tc.HandshakeContext(ctx); err != nil {
		_ = c.Close()
		return nil, err
	}
	return tc, nil
}

func (directDialer) trackPath(_ context.Context, c net.Conn, report func(Path)) {
	report(Path{Addr: c.RemoteAddr().String()})
}
func (directDialer) reset() {}
func (directDialer) close() {}

// tailnetDialer：连到对方的管理端口再升级，对方按节点认证。
type tailnetDialer struct {
	m    *Manager
	addr link.Address
}

func (d tailnetDialer) dial(ctx context.Context) (net.Conn, error) {
	if d.m.o.DialTailnet == nil {
		return nil, msg.RemoteTailscaleOffline()
	}
	c, err := d.m.o.DialTailnet(ctx, "tcp", hostPort(d.addr))
	if err != nil {
		return nil, err
	}
	defer context.AfterFunc(ctx, func() { _ = c.Close() })()
	err = link.Upgrade(c, hostPort(d.addr))
	if e, ok := errors.AsType[*link.UpgradeError](err); ok {
		if e.Status == http.StatusForbidden || e.Status == http.StatusUnauthorized {
			return nil, msg.RemoteTailnetDenied()
		}
		return nil, msg.RemoteUnsupported().With(err)
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (tailnetDialer) trackPath(context.Context, net.Conn, func(Path)) {}
func (tailnetDialer) reset()                                          {}
func (tailnetDialer) close()                                          {}

// tailcatDialer 持有一条 Tailcat 隧道，第一次使用时建立。
type tailcatDialer struct {
	m    *Manager
	addr tailcat.Addr

	mu     sync.Mutex
	client *tailcat.Client
	closed bool
}

// get 返回当前的隧道；已停止时返回 nil。
func (d *tailcatDialer) get() *tailcat.Client {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil
	}
	if d.client == nil {
		link.ShortenKeepAlive()
		d.client = &tailcat.Client{
			Server: d.addr,
			Key:    d.m.key,
			Logf:   func(format string, args ...any) { d.m.o.Log.Debug("tailcat: " + fmt.Sprintf(format, args...)) },
		}
	}
	return d.client
}

func (d *tailcatDialer) dial(ctx context.Context) (net.Conn, error) {
	c := d.get()
	if c == nil {
		return nil, net.ErrClosed
	}
	return c.DialTCPPort(ctx, link.DefaultPort)
}

// 打洞：每次探测都会促使两端尝试直连，走中继时多试几次，之后只为更新显示。
const (
	pathProbeFast  = 5 * time.Second
	pathProbeSlow  = time.Minute
	pathProbeTries = 12
)

func (d *tailcatDialer) trackPath(ctx context.Context, _ net.Conn, report func(Path)) {
	c := d.get()
	if c == nil {
		return
	}
	for n := 0; ; n++ {
		pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		r, err := c.DiscoPing(pctx)
		cancel()
		every := pathProbeSlow
		if err == nil {
			report(Path{Addr: r.Endpoint, Relay: r.DERPRegionCode})
		}
		if (err != nil || r.Endpoint == "") && n < pathProbeTries {
			every = pathProbeFast
		}
		if !sleep(ctx, every) {
			return
		}
	}
}

func (d *tailcatDialer) reset() {
	d.mu.Lock()
	c := d.client
	d.client = nil
	d.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

func (d *tailcatDialer) close() {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	d.reset()
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
