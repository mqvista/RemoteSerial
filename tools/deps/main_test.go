package main

import (
	"encoding/json"
	"io"
	"testing"
)

func mods(t *testing.T, s string) []module {
	t.Helper()
	var out []module
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestReleaseStopsWhenBehind(t *testing.T) {
	old := mods(t, `[{"Path":"tailscale.com","Version":"v1.0.0","Update":{"Version":"v1.0.2"}}]`)
	if !report(io.Discard, old, nil) {
		t.Error("a newer version was not reported")
	}
	// 点名保留的只对那一个版本有效，之后再出新版本仍要停下
	if !report(io.Discard, old, []string{"tailscale.com@v1.0.1"}) {
		t.Error("keeping an older release silenced a newer one")
	}
	if report(io.Discard, old, []string{"tailscale.com@v1.0.2"}) {
		t.Error("the named version still stops the release")
	}
}

func TestLdflags(t *testing.T) {
	got := ldflags(mods(t, `[{"Path":"tailscale.com","Version":"v1.0.0"},{"Path":"github.com/tailscale/tailcat","Version":"v0.8.0","Update":{"Version":"v0.9.0"}}]`))
	want := "-X tailscale.com/version.shortStamp=1.0.0 -X tailscale.com/version.longStamp=1.0.0 -X rsagent/internal/buildinfo.tailcatLatest=v0.9.0"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
