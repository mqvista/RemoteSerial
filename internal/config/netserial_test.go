package config

import (
	"errors"
	"testing"

	"rsagent/internal/msg"
)

func TestNetworkSerialAddress(t *testing.T) {
	for port, want := range map[string]error{
		"rfc2217://192.0.2.5:2217":                 nil,
		"socket://meter.example:4001":              nil,
		"rfc2217://[2001:db8::1]:2217":             nil,
		"rfc2217://192.0.2.5":                      msg.NetworkBadAddress(),
		"rfc2217://":                               msg.NetworkBadAddress(),
		"rfc2217://:2217":                          msg.NetworkBadAddress(),
		"socket://user@192.0.2.5:4001":             msg.NetworkBadAddress(),
		"rfc2217://192.0.2.5:0":                    msg.ConfigBadPort(""),
		"rfc2217://192.0.2.5:2217?ign_set_control": msg.ConfigBadPort(""),
	} {
		c := Default()
		c.Bridges = []Bridge{{ID: "n", Port: port, Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1, Mode: "raw", ClientPolicy: "reject", TCPPort: 2217}}
		if err := c.Validate(); !errors.Is(err, want) {
			t.Errorf("%s: got %v, want %v", port, err, want)
		}
	}
}
