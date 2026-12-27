package link

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"math/big"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"rsagent/internal/secret"
)

// 直连用的自签证书。一台电脑只有一张，被控与控制都用它表明身份。

type savedCert struct {
	Cert []byte `json:"cert"` // DER
	Key  []byte `json:"key"`  // PKCS #8
}

var certMu sync.Mutex // 被控端与控制端可能同时第一次用到

// LoadCert 读出证书与它的指纹，第一次使用时生成。证书一直不变，换掉会让所有对端认不出这台电脑。
func LoadCert(dir string) (tls.Certificate, string, error) {
	certMu.Lock()
	defer certMu.Unlock()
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
	return tls.Certificate{Certificate: [][]byte{s.Cert}, PrivateKey: key}, fingerprint(s.Cert), nil
}

func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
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
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return savedCert{}, err
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	return savedCert{Cert: der, Key: pk}, err
}

// 设备身份的写法：信任名单里 Tailcat 直接存公钥，另两个通道带前缀，由此也能看出是哪个通道。
const (
	directKeyPrefix  = "tls:"
	tailnetKeyPrefix = "ts:"
)

// CertKey 是直连控制端的身份，由它的证书得出。
func CertKey(der []byte) string { return directKeyPrefix + fingerprint(der) }

// TailnetKey 是 tailnet 设备的身份。节点编号不随改名变化。
func TailnetKey(nodeID string) string { return tailnetKeyPrefix + nodeID }

// ChannelOfKey 返回一个身份属于哪个通道。
func ChannelOfKey(key string) string {
	switch {
	case strings.HasPrefix(key, directKeyPrefix):
		return ChannelDirect
	case strings.HasPrefix(key, tailnetKeyPrefix):
		return ChannelTailscale
	}
	return ChannelTailcat
}

// KeyLabel 是给人核对的简短写法。tailnet 的设备由 tailnet 认定，不需要核对，为空。
func KeyLabel(key string) string {
	if ChannelOfKey(key) == ChannelTailscale {
		return ""
	}
	return ShortKey(key)
}
