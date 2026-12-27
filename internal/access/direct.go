package access

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strconv"
	"sync"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/link"
)

// 直连：自签证书的 TLS 端口。控制端固定证书指纹来认被控端；被控端按控制端的证书认设备，或认令牌。

const directRetry = 5 * time.Second

// directKeepAlive 约 25 秒内发现失联的控制端，不让它一直占着串口。
var directKeepAlive = net.KeepAliveConfig{Enable: true, Idle: 10 * time.Second, Interval: 5 * time.Second, Count: 3}

func (h *Host) setDirect(s DirectStatus) {
	h.mu.Lock()
	h.di = s
	h.mu.Unlock()
	h.o.OnChange()
}

// runDirect 监听到 ctx 取消；端口被占用等失败时定时重试。
func (h *Host) runDirect(ctx context.Context, cfg config.DirectChannel) {
	defer h.setDirect(DirectStatus{State: StateOff})
	addr := net.JoinHostPort(cfg.Bind, strconv.Itoa(cfg.Port))
	for ctx.Err() == nil {
		cert, fp, err := link.LoadCert(h.o.Dir)
		var ln net.Listener
		if err == nil {
			ln, err = (&net.ListenConfig{KeepAliveConfig: directKeepAlive}).Listen(ctx, "tcp", addr)
		}
		if err != nil {
			h.o.Log.Warn("direct channel failed to listen", "addr", addr, "err", err)
			h.setDirect(DirectStatus{State: StateError, Detail: err.Error(), Fingerprint: fp})
			sleep(ctx, directRetry)
			continue
		}
		h.o.Log.Info("direct channel listening", "addr", ln.Addr().String())
		h.setDirect(DirectStatus{State: StateOnline, Listen: ln.Addr().String(), Fingerprint: fp})
		// 要求证书但不看签发者：TLS 握手已证明对方持有私钥，认得它就够了。旧版本的控制端没有证书，只能用令牌
		conf := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert}
		h.acceptLoop(ctx, ln, func(c net.Conn) {
			tc := tls.Server(c, conf)
			host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
			h.handle(ctx, tc, link.ChannelDirect, "", host, func(ctx context.Context) (string, error) {
				if err := tc.HandshakeContext(ctx); err != nil {
					return "", err
				}
				if certs := tc.ConnectionState().PeerCertificates; len(certs) > 0 {
					return link.CertKey(certs[0].Raw), nil
				}
				return "", nil
			})
		})
	}
}

// acceptLoop 为每条连接运行 serve，直到 ctx 取消或监听失效；返回时全部 serve 都已结束。
func (h *Host) acceptLoop(ctx context.Context, ln net.Listener, serve func(net.Conn)) {
	var wg sync.WaitGroup
	defer wg.Wait()
	defer ln.Close()
	defer context.AfterFunc(ctx, func() { _ = ln.Close() })()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			h.o.Log.Warn("accept failed", "err", err)
			if !sleep(ctx, 200*time.Millisecond) {
				return
			}
			continue
		}
		wg.Go(func() { serve(c) })
	}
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
