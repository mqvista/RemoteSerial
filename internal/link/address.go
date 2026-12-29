package link

import (
	"encoding/hex"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/tailscale/tailcat"
	"tailscale.com/net/tsaddr"

	"rsagent/internal/msg"
)

// 通道。
const (
	ChannelTailscale = "tailscale"
	ChannelTailcat   = "tailcat"
	ChannelDirect    = "direct"
)

// Address 是解析后的远端地址。三种写法：
//
//	tc…                                      Tailcat 地址（含预共享密钥，整串都是秘密）
//	direct://主机:端口?fp=<SHA-256>&token=…   直连，fp 是证书指纹，缺一不可
//	ts://节点名[:端口]                        tailnet 中的另一台 rsagent，端口是它的管理界面端口
//
// 从 Tailscale 或浏览器里复制来的节点名、tailnet 地址与 http:// 网址也当作第三种。
type Address struct {
	Channel     string
	Host        string // Tailcat 为空
	Port        int
	Fingerprint string // 直连：64 位小写十六进制
	Token       string // 直连：保存时单独存放，不出现在 String 中
	Tailcat     string
}

// ParseAddress 解析用户粘贴的地址。
func ParseAddress(s string) (Address, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return Address{}, msg.AddressEmpty()
	case strings.HasPrefix(s, "direct://"):
		return parseDirect(s)
	case strings.HasPrefix(s, "ts://"):
		host, port, err := splitHostPort(strings.TrimSuffix(strings.TrimPrefix(s, "ts://"), "/"), 80)
		if err != nil {
			return Address{}, err
		}
		return Address{Channel: ChannelTailscale, Host: host, Port: port}, nil
	case strings.HasPrefix(s, "tc"):
		if _, err := tailcat.ParseAddr(tailcat.Addr(s)); err != nil {
			return Address{}, msg.AddressBadTailcat().With(err)
		}
		return Address{Channel: ChannelTailcat, Tailcat: s}, nil
	}
	return parseNode(strings.TrimSuffix(strings.TrimPrefix(s, "http://"), "/"))
}

// parseNode 解析没有写通道的节点名或地址。不在 tailnet 里的 IP 不接受：那是局域网地址，要用带指纹的直连地址。
func parseNode(s string) (Address, error) {
	host, port, err := splitHostPort(s, 80)
	if err != nil {
		return Address{}, msg.AddressUnknown()
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !tsaddr.IsTailscaleIP(ip) {
			return Address{}, msg.AddressUnknown()
		}
	} else if strings.ContainsFunc(host, func(r rune) bool {
		return !(r == '-' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}) {
		return Address{}, msg.AddressUnknown()
	}
	return Address{Channel: ChannelTailscale, Host: host, Port: port}, nil
}

func parseDirect(s string) (Address, error) {
	u, err := url.Parse(s)
	if err != nil {
		return Address{}, msg.AddressBadDirect().With(err)
	}
	host, port, err := splitHostPort(u.Host, DefaultPort)
	if err != nil {
		return Address{}, err
	}
	fp := NormalizeFingerprint(u.Query().Get("fp"))
	if fp == "" {
		return Address{}, msg.AddressNoFingerprint()
	}
	return Address{Channel: ChannelDirect, Host: host, Port: port, Fingerprint: fp, Token: strings.TrimSpace(u.Query().Get("token"))}, nil
}

func splitHostPort(s string, def int) (string, int, error) {
	host, ps, err := net.SplitHostPort(s)
	if err != nil {
		host, ps = strings.Trim(s, "[]"), strconv.Itoa(def)
	}
	port, perr := strconv.Atoi(ps)
	if host == "" || strings.ContainsAny(host, "/ ?#@") || perr != nil || port < 1 || port > 65535 {
		return "", 0, msg.AddressBadHostPort(s)
	}
	return host, port, nil
}

// String 返回可以显示与保存的写法，不含令牌。Tailcat 地址本身就是秘密，显示时用 Display。
func (a Address) String() string {
	switch a.Channel {
	case ChannelTailcat:
		return a.Tailcat
	case ChannelDirect:
		return "direct://" + net.JoinHostPort(a.Host, strconv.Itoa(a.Port)) + "?fp=" + a.Fingerprint
	default:
		return "ts://" + net.JoinHostPort(a.Host, strconv.Itoa(a.Port))
	}
}

// Display 返回给界面显示的简短写法，不含任何秘密。
func (a Address) Display() string {
	switch a.Channel {
	case ChannelTailcat:
		if ci, err := tailcat.ParseAddr(tailcat.Addr(a.Tailcat)); err == nil {
			return "tc " + ShortKey(ci.ServerPublic.String())
		}
		return "tc"
	default:
		return net.JoinHostPort(a.Host, strconv.Itoa(a.Port))
	}
}

// NormalizeFingerprint 去掉分隔符并转为小写；不是完整的 SHA-256 时返回空串。
func NormalizeFingerprint(s string) string {
	s = strings.ToLower(strings.NewReplacer(":", "", "-", "", " ", "").Replace(s))
	if b, err := hex.DecodeString(s); err != nil || len(b) != 32 {
		return ""
	}
	return s
}

// ShortKey 把公钥或指纹缩短成便于人核对的 XXXX-XXXX。
func ShortKey(s string) string {
	if i := strings.LastIndexByte(s, ':'); i >= 0 {
		s = s[i+1:]
	}
	if len(s) < 8 {
		return s
	}
	s = strings.ToUpper(s[:8])
	return s[:4] + "-" + s[4:]
}
