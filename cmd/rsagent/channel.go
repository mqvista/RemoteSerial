package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"rsagent/internal/access"
	"rsagent/internal/link"
	"rsagent/internal/tsnode"
	"rsagent/internal/web"
)

// channelCmd 开关三个通道，给出交给控制端的地址。
func (c *cli) channelCmd() *cobra.Command {
	enable := func(cmd *cobra.Command, name string, body func() map[string]any) *cobra.Command {
		cmd.Use, cmd.Args = name, cobra.NoArgs
		cmd.RunE = func(*cobra.Command, []string) error {
			b := body()
			b["enabled"] = true
			return c.setChannel(name, b)
		}
		return cmd
	}

	tailscale := &cobra.Command{Short: "Devices in your tailnet; uses the Tailscale on this computer when it is online"}
	enable(tailscale, link.ChannelTailscale, func() map[string]any { return map[string]any{} })

	var derpMap string
	tailcat := &cobra.Command{Short: "No account needed; direct or relayed"}
	tailcat.Flags().StringVar(&derpMap, "derp-map", "", "DERP map URL of your own relays; empty for the public ones")
	enable(tailcat, link.ChannelTailcat, func() map[string]any {
		b := map[string]any{}
		if tailcat.Flags().Changed("derp-map") {
			b["derpMapURL"] = derpMap
		}
		return b
	})

	var bind string
	var port int
	direct := &cobra.Command{Short: "TLS port on this computer"}
	direct.Flags().StringVar(&bind, "bind", "", "local IP to listen on; empty for all")
	direct.Flags().IntVar(&port, "port", 0, "TCP port (default 7891)")
	enable(direct, link.ChannelDirect, func() map[string]any {
		b := map[string]any{}
		if direct.Flags().Changed("bind") {
			b["bind"] = bind
		}
		if port != 0 {
			b["port"] = port
		}
		return b
	})

	names := []string{link.ChannelTailscale, link.ChannelTailcat, link.ChannelDirect}
	return group(&cobra.Command{Use: "channel", Short: "Let other rsagent computers connect to this one"},
		&cobra.Command{Use: "status", Short: "Show the channels", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return c.showChannels("GET", "/api/access", nil) }},
		group(&cobra.Command{Use: "enable", Short: "Turn a channel on or change its settings"}, tailscale, tailcat, direct),
		&cobra.Command{
			Use: "disable tailscale|tailcat|direct", Short: "Turn a channel off and disconnect everyone using it",
			Args: cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs), ValidArgs: names,
			RunE: func(_ *cobra.Command, args []string) error {
				return c.setChannel(args[0], map[string]any{"enabled": false})
			},
		},
		&cobra.Command{
			Use: "address tailcat|direct", Short: "Print the address to enter on the other computer",
			Long: "Print the address to enter on the other computer. A Tailcat address is a secret.",
			Args: cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs), ValidArgs: names[1:],
			RunE: func(_ *cobra.Command, args []string) error { return c.printAddresses(args[0]) },
		},
		&cobra.Command{
			Use: "reset-address", Short: "Replace the Tailcat address; the old one stops working", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				return c.showChannels("POST", "/api/access/channels/tailcat/reset", nil)
			},
		},
	)
}

func (c *cli) setChannel(name string, body map[string]any) error {
	return c.showChannels("PUT", "/api/access/channels", map[string]any{name: body})
}

// showChannels 发出请求并打印返回的通道状态。
func (c *cli) showChannels(method, path string, body any) error {
	api, err := c.client()
	if err != nil {
		return err
	}
	var v web.AccessView
	if err := api.do(method, path, body, &v); err != nil {
		return err
	}
	// 刚开启的通道要等监听或连上中继；一直连不上时原样显示「starting」
	for end := time.Now().Add(15 * time.Second); starting(v) && time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if err := api.do("GET", "/api/access", nil, &v); err != nil {
			return err
		}
	}
	var ts tsnode.Snapshot
	if err := api.do("GET", "/api/tailscale/status", nil, &ts); err != nil {
		return err
	}
	state := "off"
	if v.Channels.Tailscale.Enabled {
		state = strings.ToLower(string(ts.State))
	}
	return table("CHANNEL STATE LOCATION DETAIL", [][]string{
		{link.ChannelTailscale, state, ts.IP, ""},
		{link.ChannelTailcat, v.Tailcat.State, v.Tailcat.Region, v.Tailcat.Detail},
		{link.ChannelDirect, v.Direct.State, v.Direct.Listen, v.Direct.Detail},
	})
}

func starting(v web.AccessView) bool {
	return v.Tailcat.State == access.StateStarting || v.Direct.State == access.StateStarting
}

func (c *cli) printAddresses(channel string) error {
	api, err := c.client()
	if err != nil {
		return err
	}
	var v struct{ Addresses []string }
	if err := api.do("GET", "/api/access/channels/"+channel+"/address", nil, &v); err != nil {
		return err
	}
	for _, a := range v.Addresses {
		fmt.Println(a)
	}
	return nil
}
