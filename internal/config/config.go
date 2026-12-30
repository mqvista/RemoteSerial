// Package config 定义 rsagent 的配置文件结构与读写。
//
// 配置文件为 JSON，位于数据目录下的 config.json。缺失时生成默认配置。
// 写入采用临时文件加重命名，避免写到一半断电留下半截文件。
package config

import (
	"cmp"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"rsagent/internal/fsutil"
	"rsagent/internal/msg"
	"slices"
	"strconv"
	"strings"
	"sync"

	"tailscale.com/paths"

	"rsagent/internal/platform"
)

// CurrentVersion 是当前配置文件格式版本，用于日后迁移。
const CurrentVersion = 1

// Config 是配置文件的根结构。运行时可能被多个 HTTP 请求和后台循环并发读写，
// 请通过 Snapshot() 读取、通过 Modify() 修改。
type Config struct {
	mu sync.RWMutex

	Version   int       `json:"version"`
	Listen    string    `json:"listen"`             // 本机引导/控制监听地址，webview 窗口访问此地址
	LogLevel  string    `json:"logLevel"`           // debug | info | warn | error
	Language  string    `json:"language,omitempty"` // en | zh-TW；空为跟随系统
	Tailscale Tailscale `json:"tailscale"`
	Access    Access    `json:"access"`
	Update    Update    `json:"update"`
	Bridges   []Bridge  `json:"bridges"`
	Forwards  []Forward `json:"forwards"`
	USB       []USB     `json:"usb"`
	Proxy     Proxy     `json:"proxy"`
	Channels  Channels  `json:"channels"` // Tailscale 之外的接入通道
	// StatusFile 非空时每 2 秒把精简状态写到这个文件（JSON），供外部显示（如 Photonicat 小屏幕）读取
	StatusFile string `json:"statusFile,omitempty"`
}

// DefaultUpdateURL 是发布清单的默认地址，指向 GitHub Releases 最新版本。
const DefaultUpdateURL = "https://github.com/mqvista/RemoteSerial/releases/latest/download/manifest.json"

// Update 是自更新设置。
type Update struct {
	URL       string `json:"url"`       // 发布清单地址，私有仓库或内网可改为自建地址
	AutoCheck bool   `json:"autoCheck"` // 启动后和每天自动检查一次，只提示不自动安装
}

// Proxy 是前置代理：部分网络要经代理才能检查更新、连上 Tailscale。
type Proxy struct {
	URL       string `json:"url,omitempty"`       // http://[用户:密码@]主机:端口，或 socks5://…
	Update    bool   `json:"update,omitempty"`    // 检查与下载更新、安装套件时使用
	Tailscale bool   `json:"tailscale,omitempty"` // Tailscale 连接控制服务器与中继服务器时使用
}

// Channels 是谁能经哪个通道连入（R-013）。Open 为新设备不需授权，对全部通道有效，没有例外；各通道的
// Enabled 为允许经它连入。密钥、证书与信任名单不在配置里，见 internal/access。
type Channels struct {
	Open      bool             `json:"open,omitempty"`
	Tailscale TailscaleChannel `json:"tailscale"`
	Tailcat   TailcatChannel   `json:"tailcat"`
	Direct    DirectChannel    `json:"direct"`
}

// TailscaleChannel 只管连入；节点的登录与参数在 Tailscale 里。
type TailscaleChannel struct {
	Enabled bool `json:"enabled"`
}

// TailcatChannel 是免账号的 Tailcat 通道。
type TailcatChannel struct {
	Enabled    bool   `json:"enabled"`
	DERPMapURL string `json:"derpMapURL,omitempty"` // 自建中继的 DERP map；空为 Tailcat 的公共中继
}

// DirectChannel 是直连 TLS 端口。
type DirectChannel struct {
	Enabled bool   `json:"enabled"`
	Bind    string `json:"bind,omitempty"` // 绑定的本机 IP，空为所有地址
	Port    int    `json:"port"`
}

// DefaultDirectPort 是直连的默认端口。
const DefaultDirectPort = 7891

// ParseProxyURL 解析代理地址，只接受 http、https、socks5、socks5h。
func ParseProxyURL(s string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil {
		return nil, msg.ProxyBadAddress().With(err)
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, msg.ProxyBadScheme(s)
	}
	if u.Hostname() == "" {
		return nil, msg.ProxyNoHost(s)
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return nil, msg.ProxyBadPort(p)
		}
	}
	return u, nil
}

// 网络后端。
const (
	BackendEmbedded = "embedded" // 内嵌 tsnet 节点
	BackendSystem   = "system"   // 使用本机已安装的 Tailscale（OpenWrt 默认）
)

// Tailscale 是 Tailscale 节点的参数。auth key 不落盘，不在此结构中。
type Tailscale struct {
	Backend         string   `json:"backend,omitempty"`      // embedded | system；空为平台默认（OpenWrt 为 system）
	SystemSocket    string   `json:"systemSocket,omitempty"` // system 后端的 LocalAPI socket，空为默认路径
	Hostname        string   `json:"hostname"`               // tailnet 中的节点名
	ControlURL      string   `json:"controlURL"`             // 空为官方控制服务器；Headscale 填其地址
	UDPPort         int      `json:"udpPort"`                // WireGuard 监听端口，固定便于加防火墙规则
	WebPort         int      `json:"webPort"`                // tailnet 侧管理界面端口
	AdvertiseRoutes []string `json:"advertiseRoutes"`        // 子网路由 CIDR 列表
	Tags            []string `json:"tags"`                   // 入网申请的 tag；每次启动都要带上，否则控制服务器会要求重新认证
}

// EffectiveBackend 返回实际使用的网络后端。
func (t Tailscale) EffectiveBackend() string {
	if t.Backend != "" {
		return t.Backend
	}
	if platform.OpenWrt() {
		return BackendSystem
	}
	return BackendEmbedded
}

// Socket 返回 system 后端使用的 LocalAPI 地址：Unix socket，Windows 上为命名管道。
func (t Tailscale) Socket() string {
	if t.SystemSocket != "" {
		return t.SystemSocket
	}
	return paths.DefaultTailscaledSocket()
}

// DefaultWebPort 是 tailnet 侧管理界面的默认端口。OpenWrt 上 80 端口被 LuCI（uhttpd）占用，
// 且系统 tailscale 与本机共用地址，改用与本机管理界面相同的 7890。
func DefaultWebPort() int {
	if platform.OpenWrt() {
		return 7890
	}
	return 80
}

// Access 是管理界面的访问控制。
type Access struct {
	// LAN 为 true 时本机管理界面监听所有地址，局域网可以访问（需登录：LuCI 一次性令牌或密码）。
	LAN bool `json:"lan,omitempty"`
	// PasswordHash 是局域网登录密码的 bcrypt 哈希，空表示未设置。GET /api/settings 不返回它。
	PasswordHash string `json:"passwordHash,omitempty"`
	// Names 是使用者自己为这台机器设置的域名。从 tailnet 打开管理界面时只接受已知的名字，防止别的网站
	// 把域名解析到这里，借使用者的浏览器操作。IP、节点名与 *.ts.net 不必列出。
	Names []string `json:"names,omitempty"`
}

var hostName = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_.-]{0,251}[a-z0-9])?$`)

// ConsolePort 返回本机管理界面的端口。
func (c *Config) ConsolePort() int {
	_, p, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// ConsoleBind 返回本机管理界面实际要绑定的地址：允许局域网访问时绑定所有地址。
func (c *Config) ConsoleBind() string {
	if c.Access.LAN {
		return net.JoinHostPort("", strconv.Itoa(c.ConsolePort()))
	}
	return c.Listen
}

// Bridge 是一个串口到 TCP 的桥接定义。
type Bridge struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Port           string     `json:"port"`            // 串口名，如 COM3 或 /dev/ttyUSB0；网络串口见 NetScheme
	Match          *PortMatch `json:"match,omitempty"` // 可选，按 USB 标识匹配，COM 号漂移时兜底
	Baud           int        `json:"baud"`
	DataBits       int        `json:"dataBits"`
	Parity         string     `json:"parity"`   // N | E | O | M | S
	StopBits       float64    `json:"stopBits"` // 1 | 1.5 | 2
	Mode           string     `json:"mode"`     // raw | rfc2217
	TCPPort        int        `json:"tcpPort"`
	LocalPort      int        `json:"localPort,omitempty"` // 可选：同时在 127.0.0.1 监听，供远端本机工具使用
	ClientPolicy   string     `json:"clientPolicy"`        // reject | replace
	IdleTimeoutSec int        `json:"idleTimeoutSec"`
	Enabled        bool       `json:"enabled"`
	// DisconnectOnUnplug：设备拔出时断开客户端；设备不在时拒绝新连接
	DisconnectOnUnplug bool `json:"disconnectOnUnplug,omitempty"`
	// OpenOnConnect：有客户端连上才打开串口，客户端断开即关闭，平时让给其他程序使用
	OpenOnConnect bool `json:"openOnConnect,omitempty"`
	// Virtual：网络串口另在本机给出虚拟串口（R-011、R-017）；本机的串口没有
	Virtual bool `json:"virtual,omitempty"`
}

// 网络串口的 Port 的开头，其后是主机:端口，写法与 pyserial 相同（R-017）。
const (
	NetScheme = "rfc2217://"
	RawScheme = "socket://" // 只传原始数据，没有参数与控制线
)

// NetAddress 返回网络串口的主机:端口，raw 表示只传原始数据；本机的串口返回空。
func (b Bridge) NetAddress() (addr string, raw bool) {
	if addr, ok := strings.CutPrefix(b.Port, NetScheme); ok {
		return addr, false
	}
	if addr, ok := strings.CutPrefix(b.Port, RawScheme); ok {
		return addr, true
	}
	return "", false
}

// Network 报告是不是网络串口。
func (b Bridge) Network() bool {
	return strings.HasPrefix(b.Port, NetScheme) || strings.HasPrefix(b.Port, RawScheme)
}

// Forward 是一条端口转发：把一个端口转发到这台电脑能访问的地址（R-014）。
type Forward struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"` // tcp | udp，新增后不改
	Target   string `json:"target"`   // 主机:端口
	Port     int    `json:"port"`     // tailnet 侧的端口
	Enabled  bool   `json:"enabled"`
}

// USB 是一个共享的 USB 设备（R-015）。有序列号的按厂商号、产品号与序列号认，没有的再加上插口。
type USB struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	VID     string `json:"vid"`
	PID     string `json:"pid"`
	Serial  string `json:"serial,omitempty"`
	Bus     string `json:"bus"` // 新增时所在的插口
	Enabled bool   `json:"enabled"`
	Bound   bool   `json:"bound,omitempty"` // Windows：由 rsagent 向 usbipd-win 允许的，删除时撤销
}

// MaxUSB 限制个数，理由同 MaxForwards。
const MaxUSB = 32

const (
	// MaxForwards 限制条数：清单要放得进发给控制端的一帧。
	MaxForwards    = 64
	maxForwardName = 64
)

// PortMatch 按 USB VID/PID/序列号匹配串口。
type PortMatch struct {
	VID    string `json:"vid"`
	PID    string `json:"pid"`
	Serial string `json:"serial"`
}

// normalize 把为 nil 的列表换成空列表：配置文件里写成 null 时，界面拿到的也是 []。
func (c *Config) normalize() {
	if c.Tailscale.AdvertiseRoutes == nil {
		c.Tailscale.AdvertiseRoutes = []string{}
	}
	if c.Tailscale.Tags == nil {
		c.Tailscale.Tags = []string{}
	}
	if c.Bridges == nil {
		c.Bridges = []Bridge{}
	}
	if c.Forwards == nil {
		c.Forwards = []Forward{}
	}
	if c.USB == nil {
		c.USB = []USB{}
	}
}

// PeekLanguage 只读取配置里的语言设置，文件不存在或无法解析时返回空串，不会创建文件。
func PeekLanguage(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var v struct {
		Language string `json:"language"`
	}
	_ = json.Unmarshal(data, &v)
	return v.Language
}

// Default 返回默认配置。
func Default() *Config {
	host, _ := os.Hostname()
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		host = "agent"
	}
	return &Config{
		Version:  CurrentVersion,
		Listen:   "127.0.0.1:7890",
		LogLevel: "info",
		Tailscale: Tailscale{
			Hostname:        "rs-" + host,
			ControlURL:      "",
			UDPPort:         41641,
			WebPort:         DefaultWebPort(),
			AdvertiseRoutes: []string{},
			Tags:            []string{},
		},
		Update:   Update{URL: DefaultUpdateURL, AutoCheck: true},
		Bridges:  []Bridge{},
		Forwards: []Forward{},
		USB:      []USB{},
		// OpenWrt 上 Tailscale 是主要的连入方式，装好即用；其他系统由使用者打开
		Channels: Channels{Tailscale: TailscaleChannel{Enabled: platform.OpenWrt()}, Direct: DirectChannel{Port: DefaultDirectPort}},
	}
}

// Load 读取配置文件。文件不存在时写入默认配置并返回 created=true。
func Load(path string) (cfg *Config, created bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg = Default()
		if err := cfg.Save(path); err != nil {
			return nil, false, msg.ConfigSaveFailed().With(err)
		}
		return cfg, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	cfg = Default()
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, false, msg.ConfigParseFailed(path).With(err)
	}
	if cfg.Version > CurrentVersion {
		return nil, false, msg.ConfigTooNew(cfg.Version, CurrentVersion)
	}
	cfg.Version = CurrentVersion
	cfg.normalize()
	// 有「允许连入」之前，tailnet 节点在线就能连入，升级后仍然开着。要不要授权也照旧：没有通道设置的旧配置
	// 只有 Tailscale 一个入口，允许清单为空就是不需授权；填过清单的本来就有限制，改为需要授权
	var old struct {
		Channels *struct {
			Tailscale *TailscaleChannel `json:"tailscale"`
		} `json:"channels"`
		Access struct {
			AllowedLogins []string `json:"allowedLogins"`
		} `json:"access"`
	}
	_ = json.Unmarshal(data, &old)
	if old.Channels == nil || old.Channels.Tailscale == nil {
		cfg.Channels.Tailscale.Enabled = true
	}
	if old.Channels == nil {
		cfg.Channels.Open = len(old.Access.AllowedLogins) == 0
	}
	if cfg.Update.URL == "" {
		cfg.Update.URL = DefaultUpdateURL
	}
	if err := cfg.Validate(); err != nil {
		return nil, false, msg.ConfigInvalid().With(err)
	}
	return cfg, false, nil
}

// cloneLocked 返回深拷贝副本（不含锁）。调用方须持有读锁或写锁。
func (c *Config) cloneLocked() *Config {
	cp := &Config{
		Version:    c.Version,
		Listen:     c.Listen,
		LogLevel:   c.LogLevel,
		Language:   c.Language,
		Tailscale:  c.Tailscale,
		Access:     c.Access,
		Update:     c.Update,
		Proxy:      c.Proxy,
		Channels:   c.Channels,
		StatusFile: c.StatusFile,
	}
	cp.Tailscale.AdvertiseRoutes = append([]string{}, c.Tailscale.AdvertiseRoutes...)
	cp.Tailscale.Tags = append([]string{}, c.Tailscale.Tags...)
	cp.Access.Names = slices.Clone(c.Access.Names)
	cp.Bridges = make([]Bridge, len(c.Bridges))
	for i, b := range c.Bridges {
		if b.Match != nil {
			m := *b.Match
			b.Match = &m
		}
		cp.Bridges[i] = b
	}
	cp.Forwards = append([]Forward{}, c.Forwards...)
	cp.USB = append([]USB{}, c.USB...)
	return cp
}

// copyFieldsLocked 把 src 的所有配置字段写回 c（不动锁）。调用方须持有 c 的写锁。
func (c *Config) copyFieldsLocked(src *Config) {
	c.Version = src.Version
	c.Listen = src.Listen
	c.LogLevel = src.LogLevel
	c.Language = src.Language
	c.Tailscale = src.Tailscale
	c.Access = src.Access
	c.Update = src.Update
	c.Bridges = src.Bridges
	c.Forwards = src.Forwards
	c.USB = src.USB
	c.Proxy = src.Proxy
	c.Channels = src.Channels
	c.StatusFile = src.StatusFile
}

// Snapshot 返回当前配置的并发安全深拷贝。
func (c *Config) Snapshot() *Config {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cloneLocked()
}

// Modify 在副本上执行修改、校验并原子落盘；全部成功后才替换内存中的配置，
// 避免并发读取看到未校验的中间状态，也不会在失败时留下脏数据。
// path 为空时只校验并更新内存，不写文件。
func (c *Config) Modify(path string, fn func(*Config) error) (*Config, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	next := c.cloneLocked()
	if err := fn(next); err != nil {
		return nil, err
	}
	next.normalize()
	if err := next.Validate(); err != nil {
		return nil, err
	}
	if path != "" {
		if err := next.saveUnlocked(path); err != nil {
			return nil, err
		}
	}
	c.copyFieldsLocked(next)
	return next.cloneLocked(), nil
}

// Save 原子写入配置文件。
func (c *Config) Save(path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.saveUnlocked(path)
}

func (c *Config) saveUnlocked(path string) error {
	c.normalize()
	if err := c.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFile(path, append(data, '\n'), 0o644, 0o755)
}

// Validate 检查配置自洽性。
func (c *Config) Validate() error {
	if c.Listen == "" {
		return msg.ConfigBadValue("listen", "")
	}
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return msg.ConfigBadListen().With(err)
	}
	switch strings.ToLower(c.LogLevel) {
	case "debug", "info", "warn", "error":
	default:
		return msg.ConfigBadValue("logLevel", c.LogLevel)
	}
	if c.Language != "" && c.Language != "en" && c.Language != "zh-TW" {
		return msg.ConfigBadValue("language", c.Language)
	}
	if c.Tailscale.Hostname == "" {
		return msg.ConfigHostnameRequired()
	}
	switch c.Tailscale.Backend {
	case "", BackendEmbedded, BackendSystem:
	default:
		return msg.TailscaleBadBackend(c.Tailscale.Backend)
	}
	if c.Tailscale.UDPPort < 0 || c.Tailscale.UDPPort > 65535 {
		return msg.ConfigBadValue("tailscale.udpPort", c.Tailscale.UDPPort)
	}
	if c.Tailscale.WebPort < 1 || c.Tailscale.WebPort > 65535 {
		return msg.ConfigBadValue("tailscale.webPort", c.Tailscale.WebPort)
	}
	for _, r := range c.Tailscale.AdvertiseRoutes {
		if _, _, err := net.ParseCIDR(r); err != nil {
			return msg.TailscaleBadRoute(r)
		}
	}
	for _, t := range c.Tailscale.Tags {
		if !strings.HasPrefix(t, "tag:") || len(t) <= 4 {
			return msg.TailscaleBadTag(t)
		}
	}
	for _, n := range c.Access.Names {
		if !hostName.MatchString(n) {
			return msg.ConfigBadValue("names", n)
		}
	}
	if c.StatusFile != "" && !filepath.IsAbs(c.StatusFile) {
		return msg.ConfigBadValue("statusFile", c.StatusFile)
	}
	if c.Proxy.URL != "" {
		if _, err := ParseProxyURL(c.Proxy.URL); err != nil {
			return err
		}
	} else if c.Proxy.Update || c.Proxy.Tailscale {
		return msg.ProxyAddressRequired()
	}
	if d := c.Channels.Direct; d.Port < 1 || d.Port > 65535 {
		return msg.ConfigBadPort(d.Port)
	} else if d.Bind != "" && net.ParseIP(d.Bind) == nil {
		return msg.ChannelBadBind(d.Bind)
	}
	if u := c.Channels.Tailcat.DERPMapURL; u != "" && !strings.HasPrefix(u, "https://") {
		return msg.ChannelBadDerpMap(u)
	}
	if u := c.Update.URL; u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return msg.UpdateBadUrl(u)
	}

	ids := map[string]bool{}
	ports := map[int]string{}
	localPorts := map[int]string{}
	for i, b := range c.Bridges {
		if b.ID == "" {
			return msg.SerialIdRequired(i)
		}
		if ids[b.ID] {
			return msg.SerialDuplicateId(b.ID)
		}
		ids[b.ID] = true
		if b.Port == "" && b.Match == nil {
			return msg.SerialNoPort(b.ID)
		}
		if b.Network() {
			if err := b.validateNetwork(); err != nil {
				return err
			}
		}
		if b.Baud <= 0 {
			return msg.SerialBadValue(b.ID, "baud", b.Baud)
		}
		if b.DataBits < 5 || b.DataBits > 8 {
			return msg.SerialBadValue(b.ID, "dataBits", b.DataBits)
		}
		switch strings.ToUpper(b.Parity) {
		case "N", "E", "O", "M", "S":
		default:
			return msg.SerialBadValue(b.ID, "parity", b.Parity)
		}
		switch b.StopBits {
		case 1, 1.5, 2:
		default:
			return msg.SerialBadValue(b.ID, "stopBits", b.StopBits)
		}
		switch b.Mode {
		case "raw", "rfc2217":
		default:
			return msg.SerialBadValue(b.ID, "mode", b.Mode)
		}
		switch b.ClientPolicy {
		case "reject", "replace":
		default:
			return msg.SerialBadValue(b.ID, "clientPolicy", b.ClientPolicy)
		}
		if b.TCPPort < 1 || b.TCPPort > 65535 {
			return msg.SerialBadValue(b.ID, "tcpPort", b.TCPPort)
		}
		if other, dup := ports[b.TCPPort]; dup {
			return msg.SerialPortConflict(b.ID, other, b.TCPPort)
		}
		ports[b.TCPPort] = b.ID
		if b.LocalPort < 0 || b.LocalPort > 65535 {
			return msg.SerialBadValue(b.ID, "localPort", b.LocalPort)
		}
		if b.LocalPort > 0 {
			if other, dup := localPorts[b.LocalPort]; dup {
				return msg.SerialPortConflict(b.ID, other, b.LocalPort)
			}
			localPorts[b.LocalPort] = b.ID
		}
		if b.IdleTimeoutSec < 0 {
			return msg.SerialBadIdleTimeout(b.ID)
		}
	}
	if err := c.validateUSB(); err != nil {
		return err
	}
	return c.validateForwards()
}

func (b Bridge) validateNetwork() error {
	addr, _ := b.NetAddress()
	host, p, err := net.SplitHostPort(addr)
	if err != nil || host == "" || len(host) > 253 || strings.ContainsAny(host, "/@?# ") {
		return msg.NetworkBadAddress()
	}
	if port, err := strconv.Atoi(p); err != nil || port < 1 || port > 65535 {
		return msg.ConfigBadPort(p)
	}
	if b.Match != nil {
		return msg.SerialBadValue(b.ID, "match", b.Match.VID+":"+b.Match.PID)
	}
	return nil
}

var usbID = regexp.MustCompile(`^[0-9a-f]{4}$`)

func (c *Config) validateUSB() error {
	if len(c.USB) > MaxUSB {
		return msg.UsbTooMany(MaxUSB)
	}
	ids, devices := map[string]bool{}, map[string]string{}
	for _, u := range c.USB {
		if u.ID == "" || ids[u.ID] {
			return msg.ConfigBadValue("usb.id", u.ID)
		}
		ids[u.ID] = true
		if !usbID.MatchString(u.VID) || !usbID.MatchString(u.PID) {
			return msg.ConfigBadValue("usb.vid", u.VID+":"+u.PID)
		}
		if len([]rune(u.Name)) > maxForwardName {
			return msg.ConfigBadValue("name", u.Name)
		}
		if u.Serial == "" && u.Bus == "" {
			return msg.ConfigBadValue("usb.bus", u.Bus)
		}
		k := u.VID + ":" + u.PID + "/s" + u.Serial
		if u.Serial == "" {
			k = u.VID + ":" + u.PID + "/b" + u.Bus
		}
		if other, dup := devices[k]; dup {
			return msg.UsbDuplicate(other)
		}
		devices[k] = cmp.Or(u.Name, u.ID)
	}
	return nil
}

func (c *Config) validateForwards() error {
	if len(c.Forwards) > MaxForwards {
		return msg.ForwardTooMany(MaxForwards)
	}
	type port struct {
		protocol string
		number   int
	}
	used := map[port]string{{"tcp", c.Tailscale.WebPort}: "RemoteSerial"}
	for _, b := range c.Bridges {
		used[port{"tcp", b.TCPPort}] = cmp.Or(b.Name, b.ID)
	}
	ids := map[string]bool{}
	for _, f := range c.Forwards {
		if f.ID == "" || ids[f.ID] {
			return msg.ConfigBadValue("forwards.id", f.ID)
		}
		ids[f.ID] = true
		if f.Protocol != "tcp" && f.Protocol != "udp" {
			return msg.ForwardBadProtocol(f.Protocol)
		}
		if len([]rune(f.Name)) > maxForwardName {
			return msg.ConfigBadValue("name", f.Name)
		}
		host, p, err := net.SplitHostPort(f.Target)
		if err != nil || host == "" || len(host) > 253 {
			return msg.NetworkBadAddress()
		}
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return msg.ConfigBadPort(p)
		}
		if f.Port < 1 || f.Port > 65535 {
			return msg.ConfigBadPort(f.Port)
		}
		k := port{f.Protocol, f.Port}
		if other, dup := used[k]; dup {
			return msg.ConfigPortUsed(f.Port, other)
		}
		used[k] = cmp.Or(f.Name, f.Target)
	}
	return nil
}

// 网络端口默认从这一段里选，与 ACL 模板放行的一致。
const (
	firstPort = 2217
	lastPort  = 2299
)

// FreePort 返回下一个没有用过的网络端口，没有时返回 0。
func (c *Config) FreePort(protocol string) int {
	for p := firstPort; p <= lastPort; p++ {
		used := protocol == "tcp" && (p == c.Tailscale.WebPort || slices.ContainsFunc(c.Bridges, func(b Bridge) bool { return b.TCPPort == p }))
		if !used && !slices.ContainsFunc(c.Forwards, func(f Forward) bool { return f.Protocol == protocol && f.Port == p }) {
			return p
		}
	}
	return 0
}
