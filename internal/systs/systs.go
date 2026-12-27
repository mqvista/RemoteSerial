// Package systs 检测本机已安装的 Tailscale：是否安装、是否在运行。在 OpenWrt 上还管理它的 tailscale 套件：
// 服务是否启用、防火墙区域，以及一键安装、启动和配置防火墙。
//
// 安装与启动只在 OpenWrt 上以 root 运行时提供；其他平台只做检测。
package systs

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rsagent/internal/msg"
	"rsagent/internal/platform"
)

// Info 是系统 tailscale 的检测结果。
type Info struct {
	Installed      bool   `json:"installed"`
	Binary         string `json:"binary,omitempty"`
	ServiceScript  bool   `json:"serviceScript"`  // /etc/init.d/tailscale 存在
	ServiceEnabled bool   `json:"serviceEnabled"` // 开机启动
	DaemonRunning  bool   `json:"daemonRunning"`  // 守护进程（Windows 上为服务）在运行
	Socket         string `json:"socket"`
	SocketOK       bool   `json:"socketOK"`               // LocalAPI 可连接，由 tsnode 填写
	Version        string `json:"version,omitempty"`      // tailscaled 版本，连接后由 tsnode 填写
	FirewallZone   *bool  `json:"firewallZone,omitempty"` // OpenWrt：tailscale0 已加入防火墙区域
	PkgManager     string `json:"pkgManager,omitempty"`   // opkg | apk
	InstallCommand string `json:"installCommand,omitempty"`
	CanManage      bool   `json:"canManage"` // 本程序可直接安装、启动（OpenWrt 且为 root）
	// 已安装 luci-app-tailscale-community：它每次应用设置都会用自己的子网路由列表覆盖现有设置
	LuciApp bool `json:"luciApp,omitempty"`
	// 已安装 tailscale 却没有服务脚本时，需要另外安装的套件与命令
	ServicePackage        string `json:"servicePackage,omitempty"`
	ServiceInstallCommand string `json:"serviceInstallCommand,omitempty"`
	FreeMB                int    `json:"freeMB,omitempty"` // 安装位置的剩余空间
	NeedMB                int    `json:"needMB,omitempty"` // 安装所需的大致空间
}

// 套件约 10MB 压缩、展开后二十多 MB，按 35MB 预留，留出套件索引与余量。
const needMB = 35

// ServicePackage 在部分厂商固件（如 Photonicat）上提供 tailscale 的服务脚本：
// 这些固件的 tailscale 套件只有程序，/etc/init.d/tailscale 由 LuCI 的 Tailscale 应用提供。
const ServicePackage = "luci-app-tailscale-community"

// 测试时替换。
var initScript = "/etc/init.d/tailscale"

// Runner 执行命令并把输出写到 out；测试时替换。
var Runner = func(ctx context.Context, out io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd.Run()
}

// output 执行命令并返回输出。
func output(ctx context.Context, name string, args ...string) (string, error) {
	var b strings.Builder
	err := Runner(ctx, &b, name, args...)
	return b.String(), err
}

// Detect 检测系统 tailscale。socket 是 LocalAPI 路径，只用于填写结果。
func Detect(socket string) Info {
	info := Info{Socket: socket}
	info.Binary, info.DaemonRunning = findDaemon()
	info.Installed = info.Binary != ""
	if !platform.OpenWrt() {
		return info
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := os.Stat(initScript); err == nil {
		info.ServiceScript = true
		info.ServiceEnabled = Runner(ctx, io.Discard, initScript, "enabled") == nil
	}
	zone := HasFirewallZone(ctx)
	info.FirewallZone = &zone
	info.PkgManager = platform.PkgManager()
	info.LuciApp = platform.PackageInstalled(ServicePackage) != ""
	info.InstallCommand = platform.InstallCommand(info.PkgManager, "tailscale")
	info.CanManage = os.Geteuid() == 0 && info.PkgManager != ""
	if !info.Installed {
		info.NeedMB = needMB
		info.FreeMB = freeMB(installRoot())
	} else if !info.ServiceScript {
		info.ServicePackage = ServicePackage
		info.ServiceInstallCommand = platform.InstallCommand(info.PkgManager, ServicePackage)
	}
	return info
}

// installRoot 是套件安装所在的可写分区：有 overlay 时为 /overlay。
func installRoot() string {
	if fi, err := os.Stat("/overlay"); err == nil && fi.IsDir() {
		return "/overlay"
	}
	return "/"
}

// processRunning 在 /proc 中查找进程名；没有 /proc 的系统返回 false。
func processRunning(name string) bool {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, e := range ents {
		if !e.IsDir() || e.Name()[0] < '0' || e.Name()[0] > '9' {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err == nil && strings.TrimSpace(string(b)) == name {
			return true
		}
	}
	return false
}

func requireManage() error {
	if !platform.OpenWrt() {
		return msg.TailscaleInstallElsewhere()
	}
	if os.Geteuid() != 0 {
		return msg.RequestNeedsRoot()
	}
	return nil
}

// Install 用套件管理器安装 tailscale，再启动服务并配置防火墙。进度写到 out。
func Install(ctx context.Context, out io.Writer) error {
	if err := requireManage(); err != nil {
		return err
	}
	mgr := platform.PkgManager()
	if mgr == "" {
		return msg.TailscaleNoPackageManager()
	}
	if free := freeMB(installRoot()); free > 0 && free < needMB {
		return msg.TailscaleNoSpace(installRoot(), free, needMB)
	}
	updateLists(ctx, out, mgr)
	if err := installPackage(ctx, out, mgr, "tailscale"); err != nil {
		return err
	}
	// 部分厂商固件的 tailscale 套件不带服务脚本，一并安装提供它的套件
	if _, err := os.Stat(initScript); err != nil {
		if err := installPackage(ctx, out, mgr, ServicePackage); err != nil {
			return err
		}
	}
	if err := StartService(ctx, out); err != nil {
		return err
	}
	return EnsureFirewall(ctx, out)
}

// updateLists 更新套件列表。部分套件源失败（如厂商源的签名不受信任、某些源不存在）时只给出警告：
// 其余的源仍然可用，是否装得上由后面的安装决定。
func updateLists(ctx context.Context, out io.Writer, mgr string) {
	step(out, "Updating package lists")
	var err error
	if mgr == "apk" {
		err = Runner(ctx, out, "apk", "update")
	} else {
		err = Runner(ctx, out, "opkg", "update")
	}
	if err != nil {
		step(out, "Some package feeds could not be updated; continuing (make sure the router is online)")
	}
}

func installPackage(ctx context.Context, out io.Writer, mgr, name string) error {
	step(out, fmt.Sprintf("Installing %s", name))
	if mgr != "apk" {
		if err := Runner(ctx, out, "opkg", "install", name); err != nil {
			return msg.TailscaleInstallFailed(name).With(err)
		}
		return nil
	}
	var buf strings.Builder
	err := Runner(ctx, io.MultiWriter(out, &buf), "apk", "add", name)
	// 部分厂商固件（如 Photonicat 一代）的套件源签名不受信任：与安装脚本一样改用 --allow-untrusted
	if err != nil && strings.Contains(strings.ToUpper(buf.String()), "UNTRUSTED") {
		step(out, "The package feed signature is untrusted (the firmware lacks the vendor's signing key); installing with --allow-untrusted")
		err = Runner(ctx, out, "apk", "add", "--allow-untrusted", name)
	}
	if err != nil {
		return msg.TailscaleInstallFailed(name).With(err)
	}
	return nil
}

// InstallService 为没有服务脚本的 tailscale 安装 ServicePackage，然后启动 tailscale 并配置防火墙。
func InstallService(ctx context.Context, out io.Writer) error {
	if err := requireManage(); err != nil {
		return err
	}
	mgr := platform.PkgManager()
	if mgr == "" {
		return msg.TailscaleNoPackageManager()
	}
	updateLists(ctx, out, mgr)
	if err := installPackage(ctx, out, mgr, ServicePackage); err != nil {
		return err
	}
	if _, err := os.Stat(initScript); err != nil {
		return fmt.Errorf("installed %s, but %s is still missing", ServicePackage, initScript)
	}
	if err := StartService(ctx, out); err != nil {
		return err
	}
	return EnsureFirewall(ctx, out)
}

// StartService 启用并启动系统 tailscale 服务。
func StartService(ctx context.Context, out io.Writer) error {
	if err := requireManage(); err != nil {
		return err
	}
	if _, err := os.Stat(initScript); err != nil {
		if Detect("").Installed {
			return msg.TailscaleNoService(ServicePackage)
		}
		return fmt.Errorf("%s not found; the tailscale package may be incompletely installed", initScript)
	}
	// luci-app-tailscale-community 用 tailscale.settings.service_enabled 控制服务，为 0 时它会把 tailscale 停掉
	if v, err := output(ctx, "uci", "-q", "get", "tailscale.settings.service_enabled"); err == nil && strings.TrimSpace(v) == "0" {
		step(out, "Enabling the service in the Tailscale settings (tailscale.settings.service_enabled)")
		if err := Runner(ctx, out, "uci", "set", "tailscale.settings.service_enabled=1"); err != nil {
			return msg.TailscaleServiceFailed().With(err)
		}
		if err := Runner(ctx, out, "uci", "commit", "tailscale"); err != nil {
			return msg.TailscaleServiceFailed().With(err)
		}
	}
	step(out, "Enabling tailscale at boot and starting it")
	if err := Runner(ctx, out, initScript, "enable"); err != nil {
		return msg.TailscaleServiceFailed().With(err)
	}
	if err := Runner(ctx, out, initScript, "start"); err != nil {
		return msg.TailscaleServiceFailed().With(err)
	}
	// 有的固件的服务脚本还要看自己的设置，start 成功也不一定真的启动：确认 tailscaled 起来了
	for i := 0; i < 10 && !processRunning("tailscaled"); i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if !processRunning("tailscaled") {
		if platform.PackageInstalled(ServicePackage) != "" {
			return msg.TailscaleEnableInLuci()
		}
		return msg.TailscaleSeeLog()
	}
	return nil
}

// HasFirewallZone 判断 tailscale0 是否已在某个防火墙区域中。
func HasFirewallZone(ctx context.Context) bool {
	s, err := output(ctx, "uci", "-q", "show", "firewall")
	if err != nil {
		return false
	}
	return strings.Contains(s, "'tailscale0'")
}

// 防火墙配置的 uci 节名，便于识别与卸载。
const (
	fwZone = "rsagent_ts"
	fwFwd  = "rsagent_ts_lan"
)

// FirewallCommands 返回把 tailscale0 加入新区域 "tailscale" 的 uci 命令：允许访问路由器本身
// （桥接与管理界面端口），并允许转发到 lan（子网路由）。hasLan 为 false 时不加转发。
func FirewallCommands(hasLan bool) [][]string {
	z := "firewall." + fwZone
	cmds := [][]string{
		{"uci", "set", z + "=zone"},
		{"uci", "set", z + ".name=tailscale"},
		{"uci", "add_list", z + ".device=tailscale0"},
		{"uci", "set", z + ".input=ACCEPT"},
		{"uci", "set", z + ".output=ACCEPT"},
		{"uci", "set", z + ".forward=ACCEPT"},
	}
	if hasLan {
		f := "firewall." + fwFwd
		cmds = append(cmds,
			[]string{"uci", "set", f + "=forwarding"},
			[]string{"uci", "set", f + ".src=tailscale"},
			[]string{"uci", "set", f + ".dest=lan"},
		)
	}
	return append(cmds, []string{"uci", "commit", "firewall"}, []string{"/etc/init.d/firewall", "reload"})
}

// EnsureFirewall 在 tailscale0 还不属于任何区域时新建区域。已有则不改动。
func EnsureFirewall(ctx context.Context, out io.Writer) error {
	if err := requireManage(); err != nil {
		return err
	}
	if HasFirewallZone(ctx) {
		step(out, "tailscale0 is already in a firewall zone; skipping")
		return nil
	}
	step(out, "Adding tailscale0 to a firewall zone")
	all, _ := output(ctx, "uci", "-q", "show", "firewall")
	hasLan := strings.Contains(all, ".name='lan'")
	for _, c := range FirewallCommands(hasLan) {
		if err := Runner(ctx, out, c[0], c[1:]...); err != nil {
			return msg.TailscaleFirewallFailed().With(err)
		}
	}
	return nil
}

func step(out io.Writer, msg string) {
	fmt.Fprintf(out, "==> %s\n", msg)
}

// consoleRule 是放行局域网访问 rsagent 管理界面的防火墙规则（uci 段名）。
const consoleRule = "rsagent_console"

// ConsoleFirewallCommands 返回同步管理界面防火墙规则的命令：允许局域网访问时放行 lan 区域到该端口，
// 否则删除规则。多数 OpenWrt 的 lan 区域本来就放行入站，规则主要是给收紧了 lan 区域的路由器用。
func ConsoleFirewallCommands(port int, lan bool) [][]string {
	r := "firewall." + consoleRule
	if !lan {
		return [][]string{{"uci", "-q", "delete", r}, {"uci", "commit", "firewall"}, {"/etc/init.d/firewall", "reload"}}
	}
	return [][]string{
		{"uci", "set", r + "=rule"},
		{"uci", "set", r + ".name=Allow-rsagent-console"},
		{"uci", "set", r + ".src=lan"},
		{"uci", "set", r + ".proto=tcp"},
		{"uci", "set", r + ".dest_port=" + strconv.Itoa(port)},
		{"uci", "set", r + ".target=ACCEPT"},
		{"uci", "commit", "firewall"},
		{"/etc/init.d/firewall", "reload"},
	}
}

// SyncConsoleFirewall 按当前设置写入或删除管理界面的防火墙规则，规则已经一致时不动防火墙。
// 不是 OpenWrt 或不是 root 时什么都不做。
func SyncConsoleFirewall(ctx context.Context, port int, lan bool) error {
	if !platform.OpenWrt() || os.Geteuid() != 0 {
		return nil
	}
	cur, _ := output(ctx, "uci", "-q", "get", "firewall."+consoleRule+".dest_port")
	cur = strings.TrimSpace(cur)
	if (lan && cur == strconv.Itoa(port)) || (!lan && cur == "") {
		return nil
	}
	for _, c := range ConsoleFirewallCommands(port, lan) {
		// 删除不存在的规则会失败，忽略
		if err := Runner(ctx, io.Discard, c[0], c[1:]...); err != nil && c[1] != "-q" {
			return msg.TailscaleFirewallFailed().With(err)
		}
	}
	return nil
}
