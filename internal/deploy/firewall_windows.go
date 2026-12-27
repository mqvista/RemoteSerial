//go:build windows

package deploy

import (
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// 规则从注册表读：netsh 的输出随系统语言变化，而且状态要经常刷新，不宜每次都启动它。
const (
	firewallRule   = "RemoteSerial Agent (UDP)" // 几条规则同名，一起添加与删除
	firewallPolicy = `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy`
)

// FirewallOK 判断 Windows 防火墙会不会拦住连到本程序的连接：来自 tailnet 的（o.TailnetUDP 时包括 UDP），
// 以及直连端口（o.DirectPort 大于 0 时）。读不到时按不拦处理，不误报。
func FirewallOK(o Options) bool {
	if firewallOff() {
		return true
	}
	rules, err := firewallRules()
	return err != nil || firewallAllows(rules, o)
}

func firewallRules() ([]string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, firewallPolicy+`\FirewallRules`, registry.QUERY_VALUE)
	if err != nil {
		return nil, err
	}
	defer k.Close()
	names, err := k.ReadValueNames(0)
	if err != nil {
		return nil, err
	}
	rules := make([]string, 0, len(names))
	for _, n := range names {
		if v, _, err := k.GetStringValue(n); err == nil {
			rules = append(rules, v)
		}
	}
	return rules, nil
}

// firewallOff 三种网络的防火墙都已关闭。
func firewallOff() bool {
	for _, p := range []string{"DomainProfile", "StandardProfile", "PublicProfile"} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, firewallPolicy+`\`+p, registry.QUERY_VALUE)
		if err != nil {
			return false
		}
		on, _, err := k.GetIntegerValue("EnableFirewall")
		_ = k.Close()
		if err != nil || on != 0 {
			return false
		}
	}
	return true
}

// firewallAllows 在规则里找放行本程序的。规则形如
// v2.33|Action=Allow|Active=TRUE|Dir=In|Protocol=6|LPort=80|RA4=…|App=C:\…|Name=…|
// 拒绝规则优先于放行规则：程序第一次监听时 Windows 会询问，选了取消就留下一条。
func firewallAllows(rules []string, o Options) bool {
	tailnet, udp, direct := false, !o.TailnetUDP, o.DirectPort <= 0
	for _, r := range rules {
		var action, active, dir, proto, app, remote string
		var ports []string
		for f := range strings.SplitSeq(r, "|") {
			k, v, _ := strings.Cut(f, "=")
			switch k {
			case "Action":
				action = v
			case "Active":
				active = v
			case "Dir":
				dir = v
			case "Protocol":
				proto = v
			case "LPort":
				ports = append(ports, v)
			case "RA4":
				remote = v
			case "App":
				app = v
			}
		}
		if active != "TRUE" || dir != "In" || !sameExe(app, o.ExePath) {
			continue
		}
		tcp := proto == "6" || proto == ""
		if !tcp && (proto != "17" || !o.TailnetUDP) {
			continue
		}
		if action == "Block" {
			return false
		}
		if len(ports) == 0 && (remote == "" || strings.HasPrefix(remote, "100.64.0.0/")) {
			tailnet = tailnet || tcp
			udp = udp || proto != "6"
		}
		if tcp && remote == "" && (len(ports) == 0 || contains(ports, strconv.Itoa(o.DirectPort))) {
			direct = true
		}
	}
	return tailnet && udp && direct
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func sameExe(app, exe string) bool {
	if app == "" {
		return false
	}
	if v, err := registry.ExpandString(app); err == nil {
		app = v
	}
	return strings.EqualFold(app, exe)
}

func firewallAdd(o Options) error {
	// 先删旧的：Windows 询问时留下的拒绝规则会盖过下面放行的
	if err := firewallRemove(o); err != nil {
		return err
	}
	port := o.UDPPort
	if port <= 0 {
		port = 41641
	}
	rules := [][]string{
		{"protocol=UDP", fmt.Sprintf("localport=%d", port)},
		// 使用本机 Tailscale 时，管理界面、串口与转发的端口直接监听在它的地址上
		{"protocol=TCP", "remoteip=100.64.0.0/10,fd7a:115c:a1e0::/48"},
		{"protocol=UDP", "remoteip=100.64.0.0/10,fd7a:115c:a1e0::/48"},
	}
	if o.DirectPort > 0 {
		rules = append(rules, []string{"protocol=TCP", fmt.Sprintf("localport=%d", o.DirectPort)})
	}
	for _, r := range rules {
		args := append([]string{"advfirewall", "firewall", "add", "rule", "name=" + firewallRule, "dir=in", "action=allow",
			"program=" + o.ExePath, "enable=yes", "profile=any"}, r...)
		if out, err := runHidden("netsh", args...); err != nil {
			return fmt.Errorf("netsh failed to add the rule: %s", strings.TrimSpace(decodeConsole(out)))
		}
	}
	return nil
}

// firewallRemove 删除放行与拒绝本程序的入站规则，包括 Windows 询问时加的。没有可删的时 netsh 也报错，而且
// 文字随系统语言变化，所以不看它的结果，只看还有没有剩下。
func firewallRemove(o Options) error {
	_, _ = runHidden("netsh", "advfirewall", "firewall", "delete", "rule", "name="+firewallRule)
	out, err := runHidden("netsh", "advfirewall", "firewall", "delete", "rule", "name=all", "dir=in", "program="+o.ExePath)
	if rules, rerr := firewallRules(); err != nil && rerr == nil && mentions(rules, o.ExePath) {
		return fmt.Errorf("netsh failed to delete the rule: %s", strings.TrimSpace(decodeConsole(out)))
	}
	return nil
}

// mentions 判断有没有针对本程序的入站规则。
func mentions(rules []string, exe string) bool {
	for _, r := range rules {
		in, app := false, false
		for f := range strings.SplitSeq(r, "|") {
			k, v, _ := strings.Cut(f, "=")
			in = in || k == "Dir" && v == "In"
			app = app || k == "App" && sameExe(v, exe)
		}
		if in && app {
			return true
		}
	}
	return false
}
