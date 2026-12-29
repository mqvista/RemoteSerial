package link

import (
	"errors"
	"io"
	"net"
	"strings"
	"testing"
)

func TestParseAddress(t *testing.T) {
	fp := strings.Repeat("ab", 32)
	for in, want := range map[string]Address{
		"ts://plant-3":                         {Channel: ChannelTailscale, Host: "plant-3", Port: 80},
		"ts://plant-3:7890/":                   {Channel: ChannelTailscale, Host: "plant-3", Port: 7890},
		"plant-3.example.ts.net":               {Channel: ChannelTailscale, Host: "plant-3.example.ts.net", Port: 80},
		"100.64.0.21":                          {Channel: ChannelTailscale, Host: "100.64.0.21", Port: 80},
		"fd7a:115c:a1e0::12":                   {Channel: ChannelTailscale, Host: "fd7a:115c:a1e0::12", Port: 80},
		"http://plant-3:7890/":                 {Channel: ChannelTailscale, Host: "plant-3", Port: 7890},
		"direct://192.0.2.5?fp=" + fp:          {Channel: ChannelDirect, Host: "192.0.2.5", Port: DefaultPort, Fingerprint: fp},
		"direct://[2001:db8::1]:9000?fp=" + fp: {Channel: ChannelDirect, Host: "2001:db8::1", Port: 9000, Fingerprint: fp},
		" direct://h:1?fp=" + strings.ToUpper(fp) + "&token=rst_x ": {Channel: ChannelDirect, Host: "h", Port: 1, Fingerprint: fp, Token: "rst_x"},
	} {
		got, err := ParseAddress(in)
		if err != nil || got != want {
			t.Errorf("%s: got %+v, %v", in, got, err)
		}
		if strings.Contains(got.String(), "rst_") {
			t.Errorf("%s: String leaks the token", in)
		}
		if again, err := ParseAddress(got.String()); err != nil || again.String() != got.String() {
			t.Errorf("%s: String does not round trip: %v", in, err)
		}
	}
	// 没有完整指纹的直连地址不能接受：那会在未确认对端时发出令牌
	for _, in := range []string{"", "direct://h:1", "direct://h:1?fp=abcd1234", "direct://h:99999?fp=" + fp, "tcnonsense", "192.0.2.5:7891", "192.168.1.5", "https://plant-3/", "plant 3", "usb://x", "ts://"} {
		if got, err := ParseAddress(in); err == nil {
			t.Errorf("%q accepted: %+v", in, got)
		}
	}
}

func TestHandshake(t *testing.T) {
	a, b := net.Pipe()
	go func() {
		var h Hello
		if ReadFrame(b, &h) != nil || h.ID != "b1" {
			b.Close()
			return
		}
		_ = WriteFrame(b, Reply{})
		_, _ = b.Write([]byte("data"))
	}()
	if err := Open(a, Hello{Target: TargetSerial, ID: "b1", Form: FormRaw}); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 4)
	if _, err := io.ReadFull(a, got); err != nil || string(got) != "data" {
		t.Fatalf("payload after the handshake: %q %v", got, err)
	}

	a, b = net.Pipe()
	go func() {
		var h Hello
		_ = ReadFrame(b, &h)
		_ = WriteFrame(b, Reply{Code: CodeTokenInvalid})
	}()
	var le *Error
	if err := Open(a, Hello{}); !errors.As(err, &le) || le.Code != CodeTokenInvalid || !le.Final() {
		t.Fatalf("got %v", err)
	}
	if ReadFrame(strings.NewReader("GET / HTTP/1.1\r\n"), &Reply{}) == nil {
		t.Fatal("foreign protocol accepted")
	}
}
