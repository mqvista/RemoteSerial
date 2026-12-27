package deploy

import (
	"testing"
)

func TestFirewallAllows(t *testing.T) {
	const (
		exe        = `C:\Tools\rsagent.exe`
		head       = "v2.33|Active=TRUE|Dir=In|"
		app        = `|App=C:\tools\RSAGENT.exe|Name=x|`
		tailnet    = head + "Action=Allow|Protocol=6|RA4=100.64.0.0/255.192.0.0" + app
		direct     = head + "Action=Allow|Protocol=6|LPort=7891" + app
		udp        = head + "Action=Allow|Protocol=17|LPort=41641" + app
		block      = head + "Action=Block|Protocol=6" + app
		tailnetUDP = head + "Action=Allow|Protocol=17|RA4=100.64.0.0/255.192.0.0" + app
		blockUDP   = head + "Action=Block|Protocol=17" + app
		all        = head + "Action=Allow|Protocol=6" + app
		other      = head + `Action=Allow|Protocol=6|App=C:\old\rsagent.exe|Name=x|`
		off        = "v2.33|Active=FALSE|Dir=In|Action=Allow|Protocol=6" + app
	)
	for _, c := range []struct {
		name  string
		rules []string
		port  int
		udp   bool
		want  bool
	}{
		{"nothing", nil, 0, false, false},
		{"only UDP", []string{udp}, 0, false, false},
		{"tailnet", []string{udp, tailnet}, 0, false, true},
		{"tailnet without the direct port", []string{udp, tailnet}, 7891, false, false},
		{"both", []string{udp, tailnet, direct}, 7891, false, true},
		{"direct port changed", []string{tailnet, direct}, 9000, false, false},
		{"allowed when Windows asked", []string{all}, 7891, false, true},
		{"block wins", []string{tailnet, direct, block}, 7891, false, false},
		{"program moved", []string{other}, 0, false, false},
		{"rule turned off", []string{off}, 0, false, false},
		{"forwarded UDP not allowed", []string{udp, tailnet}, 0, true, false},
		{"forwarded UDP", []string{tailnet, tailnetUDP}, 0, true, true},
		{"UDP blocked but not needed", []string{tailnet, blockUDP}, 0, false, true},
		{"UDP blocked", []string{tailnet, tailnetUDP, blockUDP}, 0, true, false},
	} {
		if got := firewallAllows(c.rules, Options{ExePath: exe, DirectPort: c.port, TailnetUDP: c.udp}); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// 移除后只要还有本程序的入站规则，就算没有移除，包括 Windows 询问时加的拒绝规则。
func TestFirewallMentions(t *testing.T) {
	const exe = `C:\Tools\rsagent.exe`
	for rule, want := range map[string]bool{
		`v2.10|Action=Block|Active=TRUE|Dir=In|Protocol=6|App=C:\tools\rsagent.exe|Name=rsagent.exe|`:  true,
		`v2.10|Action=Allow|Active=TRUE|Dir=Out|Protocol=6|App=C:\tools\rsagent.exe|Name=rsagent.exe|`: false,
		`v2.10|Action=Allow|Active=TRUE|Dir=In|Protocol=6|App=C:\old\rsagent.exe|Name=rsagent.exe|`:    false,
	} {
		if got := mentions([]string{rule}, exe); got != want {
			t.Errorf("%s: %v", rule, got)
		}
	}
}

func BenchmarkFirewallOK(b *testing.B) {
	for b.Loop() {
		FirewallOK(Options{ExePath: "x"})
	}
}
