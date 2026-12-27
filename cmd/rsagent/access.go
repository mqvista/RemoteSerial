package main

import (
	"cmp"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"rsagent/internal/access"
	"rsagent/internal/web"
)

// accessCmd 管理谁可以连到这台电脑：待批准、已授权、令牌与当前接入。
func (c *cli) accessCmd() *cobra.Command {
	// act 对一个编号执行操作
	act := func(use, short, method, path string) *cobra.Command {
		return &cobra.Command{Use: use + " <id>", Short: short, Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
			return c.accessDo(method, fmt.Sprintf(path, url.PathEscape(args[0])))
		}}
	}
	approve := act("approve", "Approve a request", "POST", "/api/access/pending/%s/"+access.DecideApprove)
	once := approve.Flags().Bool("once", false, "only until the device disconnects")
	approve.RunE = func(_ *cobra.Command, args []string) error {
		decision := access.DecideApprove
		if *once {
			decision = access.DecideOnce
		}
		return c.accessDo("POST", "/api/access/pending/"+url.PathEscape(args[0])+"/"+decision)
	}
	return group(&cobra.Command{Use: "access", Short: "Decide who may connect to this computer"},
		&cobra.Command{Use: "list", Short: "Show requests, authorizations and connections", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return c.accessList() }},
		&cobra.Command{
			Use: "new-devices [approve|allow]", Short: "Show or set whether new devices need approval, on every channel",
			Args: cobra.MatchAll(cobra.MaximumNArgs(1), cobra.OnlyValidArgs), ValidArgs: []string{"approve", "allow"},
			RunE: func(_ *cobra.Command, args []string) error { return c.newDevices(args) },
		},
		approve,
		act("reject", "Decline a request; it can be repeated after a minute", "POST", "/api/access/pending/%s/"+access.DecideReject),
		act("block", "Decline a request and block the device", "POST", "/api/access/pending/%s/"+access.DecideBlock),
		act("revoke", "Remove an authorization, token or block and disconnect it", "DELETE", "/api/access/grants/%s"),
		act("disconnect", "Disconnect a device for a minute", "POST", "/api/access/peers/%s/disconnect"),
		&cobra.Command{
			Use: "token <name>", Short: "Create a token and print it once", Args: cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error { return c.newToken(args[0]) },
		},
	)
}

func (c *cli) accessDo(method, path string) error {
	api, err := c.client()
	if err != nil {
		return err
	}
	_, err = api.call(method, path, nil)
	return err
}

// newDevices 显示或设置新设备要不要批准。
func (c *cli) newDevices(args []string) error {
	api, err := c.client()
	if err != nil {
		return err
	}
	var v web.AccessView
	if len(args) == 0 {
		err = api.do("GET", "/api/access", nil, &v)
	} else {
		err = api.do("PUT", "/api/access/channels", map[string]bool{"open": args[0] == "allow"}, &v)
	}
	if err != nil {
		return err
	}
	if v.Channels.Open {
		fmt.Println("allow")
	} else {
		fmt.Println("approve")
	}
	return nil
}

func (c *cli) newToken(name string) error {
	api, err := c.client()
	if err != nil {
		return err
	}
	var v struct{ Token string }
	if err := api.do("POST", "/api/access/tokens", map[string]string{"name": name}, &v); err != nil {
		return err
	}
	fmt.Println(v.Token)
	fmt.Fprintln(os.Stderr, "Store it now; it is not shown again.")
	return nil
}

func (c *cli) accessList() error {
	api, err := c.client()
	if err != nil {
		return err
	}
	var v web.AccessView
	if err := api.do("GET", "/api/access", nil, &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, p := range v.Pending {
		rows = append(rows, []string{p.ID, "request", p.Name, strings.TrimSpace(p.Channel + " " + p.Key), ago(p.Since)})
	}
	for _, g := range v.Grants {
		kind := g.Kind
		if g.Blocked {
			kind = "blocked"
		} else if g.Once {
			kind = "once"
		}
		rows = append(rows, []string{g.ID, kind, g.Name, strings.TrimSpace(g.Channel + " " + g.Key), ago(g.LastSeen)})
	}
	for _, s := range v.Sessions {
		rows = append(rows, []string{s.ID, "connected", s.Name, s.Channel + " " + s.Target + " " + cmp.Or(s.Device, s.Remote, s.Relay), ago(s.Since)})
	}
	return table("ID KIND NAME DETAIL SEEN", rows)
}

func ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return time.Since(t).Round(time.Second).String() + " ago"
}
