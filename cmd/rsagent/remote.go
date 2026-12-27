package main

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"rsagent/internal/link"
	"rsagent/internal/remote"
)

// remoteCmd 使用其他电脑上的串口。<remote> 与 <device> 可以写编号或名称。
func (c *cli) remoteCmd() *cobra.Command {
	// on 找到 args[0] 指的远端后执行 run
	on := func(use, short string, args cobra.PositionalArgs, run func(a *apiClient, r remote.Status, args []string) error) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: args, RunE: func(_ *cobra.Command, args []string) error {
			api, err := c.client()
			if err != nil {
				return err
			}
			r, err := findRemote(api, args[0])
			if err != nil {
				return err
			}
			return run(api, r, args[1:])
		}}
	}
	patch := func(use, short string, body any) *cobra.Command {
		return on(use+" <remote>", short, cobra.ExactArgs(1), func(a *apiClient, r remote.Status, _ []string) error {
			_, err := a.call("PATCH", remotePath(r), body)
			return err
		})
	}

	var name string
	var address, token bool
	var edit *cobra.Command
	edit = on("edit <remote>", "Change the name, address or token", cobra.ExactArgs(1), func(a *apiClient, r remote.Status, _ []string) error {
		body := map[string]string{}
		if edit.Flags().Changed("name") {
			body["name"] = name
		}
		in := bufio.NewReader(os.Stdin)
		for _, x := range []struct {
			key  string
			want bool
		}{{"address", address}, {"token", token}} {
			if !x.want {
				continue
			}
			v, err := ask(in, x.key)
			if err != nil {
				return err
			}
			if v == "" {
				return fmt.Errorf("write the %s to stdin", x.key)
			}
			body[x.key] = v
		}
		_, err := a.call("PATCH", remotePath(r), body)
		return err
	})
	edit.Flags().StringVar(&name, "name", "", "new name; empty uses the name the remote reports")
	edit.Flags().BoolVar(&address, "address", false, "read a new address from stdin")
	edit.Flags().BoolVar(&token, "token", false, "read a new token from stdin, after the address if both are given")
	edit.MarkFlagsOneRequired("name", "address", "token")

	var port int
	var raw bool
	open := on("open <remote> <device>|web", "Open a remote serial port or admin page on a local port", cobra.ExactArgs(2), func(a *apiClient, r remote.Status, args []string) error {
		f, err := findForward(r, args[0])
		if err != nil {
			return err
		}
		f.Port, f.Enabled = port, true
		if f.Target == link.TargetSerial {
			f.Form = link.FormControl
			if raw {
				f.Form = link.FormRaw
			}
		}
		var v struct{ Port int }
		if err := a.do("PUT", remotePath(r)+"/forwards", f, &v); err != nil {
			return err
		}
		fmt.Println(forwardURL(f, v.Port))
		return nil
	})
	open.Flags().IntVar(&port, "port", 0, "local port; 0 picks a free one")
	open.Flags().BoolVar(&raw, "raw", false, "plain TCP instead of RFC 2217; the baud rate then stays as set on the remote")

	return group(&cobra.Command{Use: "remote", Short: "Use serial ports of other computers"},
		&cobra.Command{Use: "list", Short: "Show the saved remotes, their serial ports and local ports", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return c.remoteList() }},
		&cobra.Command{
			Use: "add [name]", Short: "Save a remote and connect; the address is read from stdin",
			Long: `Save a remote and connect. The address, and the token of a direct address, are read
from stdin because they are secrets. On the remote, "rsagent channel address" prints the address.

  tc...                          Tailcat
  direct://host:port?fp=...      direct, followed by a line with the token
  ts://node[:port]               another rsagent on your tailnet`,
			Args: cobra.MaximumNArgs(1),
			RunE: func(_ *cobra.Command, args []string) error { return c.remoteAdd(strings.Join(args, "")) },
		},
		edit,
		patch("enable", "Connect", map[string]bool{"enabled": true}),
		patch("disable", "Disconnect and close its local ports", map[string]bool{"enabled": false}),
		on("retry <remote>", "Reconnect now", cobra.ExactArgs(1), func(a *apiClient, r remote.Status, _ []string) error {
			_, err := a.call("POST", remotePath(r)+"/retry", nil)
			return err
		}),
		on("remove <remote>", "Forget a remote", cobra.ExactArgs(1), func(a *apiClient, r remote.Status, _ []string) error {
			_, err := a.call("DELETE", remotePath(r), nil)
			return err
		}),
		open,
		on("close <remote> <device>|web", "Close a local port", cobra.ExactArgs(2), func(a *apiClient, r remote.Status, args []string) error {
			f, err := findForward(r, args[0])
			if err != nil {
				return err
			}
			q := url.Values{"target": {f.Target}, "device": {f.Device}}
			_, err = a.call("DELETE", remotePath(r)+"/forwards?"+q.Encode(), nil)
			return err
		}),
	)
}

func remotePath(r remote.Status) string { return "/api/remotes/" + url.PathEscape(r.ID) }

func remotes(a *apiClient) ([]remote.Status, error) {
	var v struct{ Remotes []remote.Status }
	err := a.do("GET", "/api/remotes", nil, &v)
	return v.Remotes, err
}

func findRemote(a *apiClient, ref string) (remote.Status, error) {
	all, err := remotes(a)
	if err != nil {
		return remote.Status{}, err
	}
	var hit []remote.Status
	for _, r := range all {
		if r.ID == ref {
			return r, nil
		}
		if strings.EqualFold(r.Name, ref) {
			hit = append(hit, r)
		}
	}
	return one(hit, "remote", ref)
}

// findForward 找到远端的一个设备或它的管理界面。远端不在线时从已有的本机端口里找。
func findForward(r remote.Status, ref string) (remote.Forward, error) {
	if ref == link.TargetWeb {
		return remote.Forward{Target: link.TargetWeb}, nil
	}
	byID := map[string]remote.Forward{}
	for _, f := range r.Forwards {
		if f.Target == link.TargetSerial {
			byID[f.Device] = remote.Forward{Target: f.Target, Device: f.Device, Name: f.Name}
		}
	}
	if r.Info != nil {
		for _, d := range r.Info.Devices {
			if d.Kind == link.TargetSerial {
				byID[d.ID] = remote.Forward{Target: link.TargetSerial, Device: d.ID, Name: d.Name}
			}
		}
	}
	if f, ok := byID[ref]; ok {
		return f, nil
	}
	var hit []remote.Forward
	for _, f := range byID {
		if strings.EqualFold(f.Name, ref) {
			hit = append(hit, f)
		}
	}
	return one(hit, "serial port", ref)
}

// one 要求按名称恰好找到一个。
func one[T any](hit []T, what, ref string) (T, error) {
	var none T
	switch len(hit) {
	case 1:
		return hit[0], nil
	case 0:
		return none, fmt.Errorf("no %s %q; see rsagent remote list", what, ref)
	}
	return none, fmt.Errorf("more than one %s is called %q; use its ID", what, ref)
}

// forwardURL 是串口软件或浏览器中填写的地址。
func forwardURL(f remote.Forward, port int) string {
	addr := "127.0.0.1:" + strconv.Itoa(port)
	switch {
	case f.Target == link.TargetWeb:
		return "http://" + addr + "/"
	case f.Form == link.FormControl:
		return "rfc2217://" + addr
	}
	return "socket://" + addr
}

func (c *cli) remoteAdd(name string) error {
	in := bufio.NewReader(os.Stdin)
	address, err := ask(in, "address")
	if err != nil {
		return err
	}
	token := ""
	if a, err := link.ParseAddress(address); err != nil {
		return err
	} else if a.Channel == link.ChannelDirect && a.Token == "" {
		if token, err = ask(in, "token"); err != nil {
			return err
		}
	}
	api, err := c.client()
	if err != nil {
		return err
	}
	var v struct{ ID string }
	if err := api.do("POST", "/api/remotes", map[string]string{"name": name, "address": address, "token": token}, &v); err != nil {
		return err
	}
	fmt.Println(v.ID)
	return nil
}

func (c *cli) remoteList() error {
	api, err := c.client()
	if err != nil {
		return err
	}
	all, err := remotes(api)
	if err != nil {
		return err
	}
	rows, ports := [][]string{}, [][]string{}
	for _, r := range all {
		problem := ""
		if r.Problem != nil {
			problem = (&apiError{Payload: *r.Problem}).english()
		}
		rows = append(rows, []string{r.ID, r.Name, r.Channel, r.Address, r.State, problem})
		local := map[string]string{}
		for _, f := range r.Forwards {
			switch {
			case f.Listening:
				local[f.Target+"/"+f.Device] = forwardURL(f.Forward, f.Port)
			case f.Problem != nil:
				local[f.Target+"/"+f.Device] = (&apiError{Payload: *f.Problem}).english()
			case f.Enabled:
				local[f.Target+"/"+f.Device] = "closed"
			}
		}
		if r.Info != nil {
			for _, d := range r.Info.Devices {
				k := d.Kind + "/" + d.ID
				ports = append(ports, []string{r.Name, d.ID, d.Name, d.Port, string(d.Code), local[k]})
				delete(local, k)
			}
		}
		for _, f := range r.Forwards { // 管理界面，以及远端不在线时仍保留的本机端口
			if u := local[f.Target+"/"+f.Device]; u != "" {
				ports = append(ports, []string{r.Name, f.Device, f.Name, f.Target, "", u})
			}
		}
	}
	if err := table("ID NAME CHANNEL ADDRESS STATE PROBLEM", rows); err != nil || len(ports) == 0 {
		return err
	}
	fmt.Println()
	return table("REMOTE DEVICE NAME PORT UNAVAILABLE LOCAL", ports)
}
