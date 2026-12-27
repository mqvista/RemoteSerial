package access

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"math/big"
	"net"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/secret"
)

// 直连：自签证书的 TLS 端口。控制端固定证书指纹来认被控端，被控端用令牌来认控制端。

const directRetry = 5 * time.Second

// directKeepAlive 约 25 秒内发现失联的控制端，不让它一直占着串口。
var directKeepAlive = net.KeepAliveConfig{Enable: true, Idle: 10 * time.Second, Interval: 5 * time.Second, Count: 3}

type savedCert struct {
	Cert []byte `json:"cert"` // DER
	Key  []byte `json:"key"`  // PKCS #8
}

// directCert 读出证书，第一次使用时生成。证书一直不变，换掉会让全部控制端认不出这台机器。
func directCert(dir string) (tls.Certificate, string, error) {
	path := filepath.Join(dir, "direct.dat")
	var s savedCert
	if err := secret.ReadJSON(path, &s); err != nil {
		return tls.Certificate{}, "", err
	}
	if len(s.Cert) == 0 {
		var err error
		if s, err = newCert(); err != nil {
			return tls.Certificate{}, "", err
		}
		if err := secret.WriteJSON(path, s); err != nil {
			return tls.Certificate{}, "", err
		}
	}
	key, err := x509.ParsePKCS8PrivateKey(s.Key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	sum := sha256.Sum256(s.Cert)
	return tls.Certificate{Certificate: [][]byte{s.Cert}, PrivateKey: key}, hex.EncodeToString(sum[:]), nil
}

func newCert() (savedCert, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return savedCert{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return savedCert{}, err
	}
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "rsagent"},
		NotBefore:    time.Now().Add(-24 * time.Hour),
		NotAfter:     time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), // 只认指纹，不看有效期
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return savedCert{}, err
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	return savedCert{Cert: der, Key: pk}, err
}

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
		cert, fp, err := directCert(h.o.Dir)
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
		conf := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
		h.acceptLoop(ctx, ln, func(c net.Conn) {
			tc := tls.Server(c, conf)
			host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
			h.handle(ctx, tc, link.ChannelDirect, "", host, tc.HandshakeContext)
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
