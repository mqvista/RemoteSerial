package main

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"rsagent/internal/link"
	"rsagent/internal/remote"
)

// remoteCmd 使用其他电脑上的串口与转发的端口。<remote> 与 <device> 可以写编号或名称。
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
	var raw, virtual bool
	var open *cobra.Command
	open = on("open <remote> <device>|web", "Open a remote serial port, forwarded port or admin page on a local port, or attach a remote USB device", cobra.ExactArgs(2), func(a *apiClient, r remote.Status, args []string) error {
		f, err := findForward(r, args[0])
		if err != nil {
			return err
		}
		for _, x := range r.Forwards { // 两种方式各自开关，不互相影响
			if x.Target == f.Target && x.Device == f.Device {
				f.Port, f.Form, f.Enabled, f.Virtual = x.Port, x.Form, x.Enabled, x.Virtual
			}
		}
		if f.Target == link.TargetUSB {
			if virtual || raw || open.Flags().Changed("port") {
				return errors.New("a USB device takes no options")
			}
			return openVirtual(a, r, f)
		}
		if virtual {
			return openVirtual(a, r, f)
		}
		if f.Target == link.TargetForward && raw {
			return errors.New("--raw is only for serial ports")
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
	open.Flags().BoolVar(&virtual, "virtual", false, "create a virtual serial port instead of a local port; needs the driver (rsagent deploy usbip-install), on macOS only for DTR and RTS")
	open.Flags().BoolVar(&raw, "raw", false, "plain TCP instead of RFC 2217; the baud rate then stays as set on the remote")
	open.MarkFlagsMutuallyExclusive("virtual", "port")
	open.MarkFlagsMutuallyExclusive("virtual", "raw")

	return group(&cobra.Command{Use: "remote", Short: "Use serial ports, USB devices and forwarded ports of other computers"},
		&cobra.Command{Use: "list", Short: "Show the saved remotes, their devices and local ports", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return c.remoteList() }},
		&cobra.Command{
			Use: "add [name]", Short: "Save a remote and connect; the address is read from stdin",
			Long: `Save a remote and connect. The address, and the token of a direct address, are read
from stdin because they are secrets; leave the token empty to ask for approval. On the remote, "rsagent channel address" prints the address.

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
		on("update <remote>", "Update rsagent on the remote; it returns to the previous version if it does not come back", cobra.ExactArgs(1), func(a *apiClient, r remote.Status, _ []string) error {
			return updateRemote(a, r)
		}),
		open,
		on("close <remote> <device>|web", "Close a local port, remove the virtual serial port or detach the USB device", cobra.ExactArgs(2), func(a *apiClient, r remote.Status, args []string) error {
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

// updateRemote 开始升级并等到结果。
func updateRemote(a *apiClient, r remote.Status) error {
	if _, err := a.call("POST", remotePath(r)+"/update", nil); err != nil {
		return err
	}
	shown := ""
	for ; ; time.Sleep(time.Second) {
		now, err := findRemote(a, r.ID)
		if err != nil {
			return err
		}
		u := now.Update
		if u == nil {
			return errors.New("the update was interrupted; see rsagent remote list")
		}
		if u.Phase != shown {
			shown = u.Phase
			fmt.Println(strings.TrimSpace(u.Phase + " " + u.Version))
		}
		switch u.Phase {
		case remote.PhaseDone:
			return nil
		case remote.PhaseFailed:
			return errors.New(u.Problem.In("en"))
		}
	}
}

// openVirtual 开启虚拟串口并等到系统分配串口名，或接上 USB 设备。
func openVirtual(a *apiClient, r remote.Status, f remote.Forward) error {
	if f.Target != link.TargetSerial && f.Target != link.TargetUSB {
		return errors.New("only serial ports can be virtual")
	}
	if f.Virtual = true; f.Target == link.TargetSerial {
		f.Form = cmp.Or(f.Form, link.FormControl)
	}
	if _, err := a.call("PUT", remotePath(r)+"/forwards", f); err != nil {
		return err
	}
	start := time.Now()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		now, err := findRemote(a, r.ID)
		if err != nil {
			return err
		}
		for _, x := range now.Forwards {
			if x.Target != f.Target || x.Device != f.Device {
				continue
			}
			if x.VirtualPort != "" {
				fmt.Println(x.VirtualPort)
				return nil
			}
			if f.Target == link.TargetUSB && x.VirtualOpen {
				fmt.Println("attached")
				return nil
			}
			// 刚断开的 USB 设备要一两秒才归还，其间显示为使用中
			returning := f.Target == link.TargetUSB && x.VirtualProblem != nil && x.VirtualProblem.Code == "link."+string(link.CodeBusy) && time.Since(start) < 8*time.Second
			if x.VirtualProblem != nil && !returning {
				return errors.New(x.VirtualProblem.In("en"))
			}
		}
	}
	return errors.New("the system did not create the device in time; see rsagent remote list")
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
		if f.Target != link.TargetWeb {
			byID[f.Device] = remote.Forward{Target: f.Target, Device: f.Device, Name: f.Name, Form: f.Form}
		}
	}
	if r.Info != nil {
		for _, d := range r.Info.Devices {
			if d.Kind == link.TargetSerial {
				byID[d.ID] = remote.Forward{Target: link.TargetSerial, Device: d.ID, Name: d.Name}
			}
		}
		for _, d := range r.Info.USB {
			byID[d.ID] = remote.Forward{Target: link.TargetUSB, Device: d.ID, Name: d.Name}
		}
		for _, d := range r.Info.Forwards {
			byID[d.ID] = remote.Forward{Target: link.TargetForward, Device: d.ID, Name: d.Name, Form: d.Protocol}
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
	return one(hit, "device", ref)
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

// forwardURL 是串口软件、浏览器或其他程序中填写的地址。
func forwardURL(f remote.Forward, port int) string {
	addr := "127.0.0.1:" + strconv.Itoa(port)
	switch {
	case f.Target == link.TargetWeb:
		return "http://" + addr + "/"
	case f.Target == link.TargetForward:
		return f.Form + "://" + addr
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
		// 可以不填：由对方批准
		if fi, err := os.Stdin.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			fmt.Fprint(os.Stderr, "token (optional): ")
		}
		line, _ := in.ReadString('\n')
		token = strings.TrimSpace(line)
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
			virtual := f.VirtualPort
			if f.Target == link.TargetUSB && f.VirtualOpen {
				virtual = "attached"
			}
			if f.VirtualProblem != nil {
				virtual = f.VirtualProblem.In("en")
			}
			if virtual != "" {
				k := f.Target + "/" + f.Device
				local[k] = strings.TrimSpace(virtual + "  " + local[k])
			}
		}
		if r.Info != nil {
			for _, d := range r.Info.Devices {
				k := d.Kind + "/" + d.ID
				ports = append(ports, []string{r.Name, d.ID, d.Name, d.Port, string(d.Code), local[k]})
				delete(local, k)
			}
			for _, d := range r.Info.USB {
				k := link.TargetUSB + "/" + d.ID
				ports = append(ports, []string{r.Name, d.ID, d.Name, "usb " + d.Device, string(d.Code), local[k]})
				delete(local, k)
			}
			for _, d := range r.Info.Forwards {
				k := link.TargetForward + "/" + d.ID
				ports = append(ports, []string{r.Name, d.ID, d.Name, d.Protocol + "://" + d.Target, string(d.Code), local[k]})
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
