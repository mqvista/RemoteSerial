package tsnode

import "testing"

func TestPeerIP(t *testing.T) {
	peers := []Peer{{Name: "plant-3.example.ts.net", IP: "100.64.0.3"}, {Name: "plant.example.ts.net", IP: "100.64.0.1"}}
	for host, want := range map[string]string{
		"plant": "100.64.0.1", "Plant-3": "100.64.0.3", "plant-3.example.ts.net.": "100.64.0.3", "plan": "", "other.example.ts.net": "",
	} {
		if got := peerIP(peers, host); got != want {
			t.Errorf("%s: got %q, want %q", host, got, want)
		}
	}
}
