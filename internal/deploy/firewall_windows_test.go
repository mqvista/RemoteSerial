package deploy

import "testing"

func TestFirewallAllows(t *testing.T) {
	const (
		exe     = `C:\Tools\rsagent.exe`
		head    = "v2.33|Active=TRUE|Dir=In|"
		app     = `|App=C:\tools\RSAGENT.exe|Name=x|`
		tailnet = head + "Action=Allow|Protocol=6|RA4=100.64.0.0/255.192.0.0" + app
		direct  = head + "Action=Allow|Protocol=6|LPort=7891" + app
		udp     = head + "Action=Allow|Protocol=17|LPort=41641" + app
		block   = head + "Action=Block|Protocol=6" + app
		all     = head + "Action=Allow|Protocol=6" + app
		other   = head + `Action=Allow|Protocol=6|App=C:\old\rsagent.exe|Name=x|`
		off     = "v2.33|Active=FALSE|Dir=In|Action=Allow|Protocol=6" + app
	)
	for _, c := range []struct {
		name  string
		rules []string
		port  int
		want  bool
	}{
		{"nothing", nil, 0, false},
		{"only UDP", []string{udp}, 0, false},
		{"tailnet", []string{udp, tailnet}, 0, true},
		{"tailnet without the direct port", []string{udp, tailnet}, 7891, false},
		{"both", []string{udp, tailnet, direct}, 7891, true},
		{"direct port changed", []string{tailnet, direct}, 9000, false},
		{"allowed when Windows asked", []string{all}, 7891, true},
		{"block wins", []string{tailnet, direct, block}, 7891, false},
		{"program moved", []string{other}, 0, false},
		{"rule turned off", []string{off}, 0, false},
	} {
		if got := firewallAllows(c.rules, exe, c.port); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func BenchmarkFirewallOK(b *testing.B) {
	for b.Loop() {
		FirewallOK(Options{ExePath: "x"})
	}
}
