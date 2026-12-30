package main

// rsagent ctl：给 LuCI 的 rpcd 插件用的机器接口。总是在 stdout 输出一个 JSON 对象，出错时为
// {"error": "..."} 并以 1 退出。通过本机 127.0.0.1 API 操作正在运行的 rsagent。

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"
	"github.com/spf13/cobra"

	"rsagent/internal/app"
	"rsagent/internal/config"
	"rsagent/internal/deploy"
	"rsagent/internal/photonicat"
	"rsagent/internal/platform"
	"rsagent/internal/systs"
)

func inCtl(cmd *cobra.Command) bool {
	for ; cmd != nil; cmd = cmd.Parent() {
		if cmd.Name() == "ctl" && cmd.HasParent() && !cmd.Parent().HasParent() {
			return true
		}
	}
	return false
}

func printCtl(out any) {
	if raw, ok := out.(json.RawMessage); ok {
		os.Stdout.Write(append(bytes.TrimSpace(raw), '\n'))
		return
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(out)
}

func (c *cli) ctlCmd() *cobra.Command {
	// op 把一个返回结果的函数包装成命令，结果输出为 JSON
	op := func(use, short string, args cobra.PositionalArgs, run func(a *apiClient, args []string) (any, error)) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: args, RunE: func(_ *cobra.Command, args []string) error {
			a, err := c.client()
			if err != nil {
				return err
			}
			out, err := run(a, args)
			if err != nil {
				return err
			}
			printCtl(out)
			return nil
		}}
	}
	// pass 是原样转给 API 的命令
	pass := func(use, short, method, path string) *cobra.Command {
		return op(use, short, cobra.NoArgs, func(a *apiClient, _ []string) (any, error) { return a.call(method, path, nil) })
	}

	var add bridgeAdd
	bridgeAddCmd := op("bridge-add", "Add a bridge", cobra.NoArgs, func(a *apiClient, _ []string) (any, error) { return ctlBridgeAdd(a, add) })
	f := bridgeAddCmd.Flags()
	f.StringVar(&add.device, "device", "", "serial port, e.g. /dev/ttyUSB0, rfc2217://host:port or socket://host:port")
	f.StringVar(&add.name, "name", "", "name; empty uses the device name")
	f.IntVar(&add.baud, "baud", 115200, "baud rate")
	f.StringVar(&add.mode, "mode", "rfc2217", "rfc2217 | raw")
	f.IntVar(&add.tcpPort, "tcp-port", 0, "TCP port; 0 picks a free one")
	f.BoolVar(&add.matchUSB, "match-usb", false, "follow the USB device when its port name changes")

	var fwd forwardAdd
	forwardAddCmd := op("forward-add", "Forward a port to an address this device can reach", cobra.NoArgs, func(a *apiClient, _ []string) (any, error) {
		return a.call("POST", "/api/forwards", map[string]any{"name": fwd.name, "protocol": fwd.protocol, "target": fwd.target, "port": fwd.port})
	})
	f = forwardAddCmd.Flags()
	f.StringVar(&fwd.target, "target", "", "address to forward to, e.g. 192.168.10.5:502")
	f.StringVar(&fwd.name, "name", "", "name; empty uses the target")
	f.StringVar(&fwd.protocol, "protocol", "tcp", "tcp | udp")
	f.IntVar(&fwd.port, "port", 0, "network port; 0 picks a free one")
	_ = forwardAddCmd.MarkFlagRequired("target")

	var usbBus, usbName string
	usbAddCmd := op("usb-add", "Share a USB device; usb-devices lists the ones that are connected", cobra.NoArgs, func(a *apiClient, _ []string) (any, error) {
		return a.call("POST", "/api/usb", map[string]any{"bus": usbBus, "name": usbName})
	})
	usbAddCmd.Flags().StringVar(&usbBus, "bus", "", "USB port of the device, e.g. 1-1.4")
	usbAddCmd.Flags().StringVar(&usbName, "name", "", "name; empty uses the one the device reports")
	_ = usbAddCmd.MarkFlagRequired("bus")

	var port int
	var lan string
	console := op("console", "Show or change the console port and LAN access", cobra.NoArgs, func(a *apiClient, _ []string) (any, error) {
		return ctlConsole(a, port, lan)
	})
	console.Flags().IntVar(&port, "port", 0, "console port")
	console.Flags().StringVar(&lan, "lan", "", "true | false")

	var clearPassword bool
	password := op("password", "Set the LAN password from stdin, or clear it", cobra.NoArgs, func(a *apiClient, _ []string) (any, error) {
		return ctlPassword(a, clearPassword)
	})
	password.Flags().BoolVar(&clearPassword, "clear", false, "remove the password")

	var tags string
	authKey := op("tailscale-authkey", "Log in with an auth key or OAuth client secret read from stdin", cobra.NoArgs, func(a *apiClient, _ []string) (any, error) {
		return ctlAuthKey(a, app.SplitTags(tags))
	})
	authKey.Flags().StringVar(&tags, "tags", "", "tags to request, comma-separated")

	var setProxy bool
	proxy := op("proxy", "Show the proxy settings, or set them", cobra.NoArgs, func(a *apiClient, _ []string) (any, error) {
		return ctlProxy(a, setProxy)
	})
	proxy.Flags().BoolVar(&setProxy, "set", false, `read {"url":"http://host:port","update":true,"tailscale":false} from stdin`)

	return group(&cobra.Command{Use: "ctl", Short: "JSON interface for LuCI"},
		op("status", "Service, console, Tailscale and bridges in one object", cobra.NoArgs, func(a *apiClient, _ []string) (any, error) {
			return ctlStatus(a), nil
		}),
		op("service start|stop|restart|enable|disable", "Control the OpenWrt service", cobra.ExactArgs(1), func(_ *apiClient, args []string) (any, error) {
			return ctlService(args[0])
		}),
		op("bridge <id> start|stop", "Start or stop a bridge", cobra.ExactArgs(2), func(a *apiClient, args []string) (any, error) {
			if args[1] != "start" && args[1] != "stop" {
				return nil, fmt.Errorf("unknown bridge action %q", args[1])
			}
			return a.call("POST", "/api/bridges/"+url.PathEscape(args[0])+"/"+args[1], nil)
		}),
		pass("ports", "Serial ports on this device", "GET", "/api/serial/ports"),
		bridgeAddCmd,
		op("bridge-remove <id>", "Remove a bridge", cobra.ExactArgs(1), func(a *apiClient, args []string) (any, error) {
			return ctlBridgeRemove(a, args[0])
		}),
		pass("forwards", "Forwarded ports", "GET", "/api/forwards"),
		forwardAddCmd,
		op("forward <id> start|stop", "Start or stop a forwarded port", cobra.ExactArgs(2), func(a *apiClient, args []string) (any, error) {
			if args[1] != "start" && args[1] != "stop" {
				return nil, fmt.Errorf("unknown forward action %q", args[1])
			}
			return a.call("PATCH", "/api/forwards/"+url.PathEscape(args[0]), map[string]bool{"enabled": args[1] == "start"})
		}),
		op("forward-remove <id>", "Remove a forwarded port", cobra.ExactArgs(1), func(a *apiClient, args []string) (any, error) {
			return a.call("DELETE", "/api/forwards/"+url.PathEscape(args[0]), nil)
		}),
		pass("usb", "Shared USB devices", "GET", "/api/usb"),
		pass("usb-devices", "Connected USB devices that can be shared", "GET", "/api/usb/devices"),
		usbAddCmd,
		op("usb-share <id> start|stop", "Start or stop sharing a USB device", cobra.ExactArgs(2), func(a *apiClient, args []string) (any, error) {
			if args[1] != "start" && args[1] != "stop" {
				return nil, fmt.Errorf("unknown usb action %q", args[1])
			}
			return a.call("PATCH", "/api/usb/"+url.PathEscape(args[0]), map[string]bool{"enabled": args[1] == "start"})
		}),
		op("usb-remove <id>", "Remove a shared USB device", cobra.ExactArgs(1), func(a *apiClient, args []string) (any, error) {
			return a.call("DELETE", "/api/usb/"+url.PathEscape(args[0]), nil)
		}),
		console,
		pass("token", "One-time console login token, valid for 60 s", "POST", "/api/session/token"),
		password,
		op("tailscale install|start|firewall|service", "Start a system Tailscale job; see tailscale-job", cobra.ExactArgs(1), func(a *apiClient, args []string) (any, error) {
			switch args[0] {
			case "install", "start", "firewall", "service":
				return a.call("POST", "/api/tailscale/system/"+args[0], nil)
			}
			return nil, fmt.Errorf("unknown tailscale action %q", args[0])
		}),
		pass("tailscale-job", "Progress of the last system Tailscale job", "GET", "/api/tailscale/system/job"),
		pass("tailscale-login", "Start a browser login; the result has authURL", "POST", "/api/tailscale/login-interactive"),
		authKey,
		op("screen install|remove", "RemoteSerial page on the Photonicat 2 screen", cobra.ExactArgs(1), func(_ *apiClient, args []string) (any, error) {
			if args[0] != "install" && args[0] != "remove" {
				return nil, fmt.Errorf("unknown screen action %q", args[0])
			}
			var log bytes.Buffer
			if err := c.setScreen(&log, args[0] == "install"); err != nil {
				return nil, err
			}
			return map[string]any{"ok": true, "log": log.String(), "screen": photonicat.Status()}, nil
		}),
		op("lang <code>", "Use LuCI's current language when rsagent follows the system language", cobra.ExactArgs(1), func(a *apiClient, args []string) (any, error) {
			return a.call("POST", "/api/language/follow", map[string]string{"lang": args[0]})
		}),
		pass("update", "Check, download and install in one step (package installs)", "POST", "/api/update/auto"),
		pass("update-check", "Check for a new version", "POST", "/api/update/check"),
		proxy,
	)
}

func ctlConsole(a *apiClient, port int, lan string) (any, error) {
	body := map[string]any{}
	if port != 0 {
		body["port"] = port
	}
	if lan != "" {
		v, err := strconv.ParseBool(lan)
		if err != nil {
			return nil, errors.New("--lan must be true or false")
		}
		body["lan"] = v
	}
	if len(body) == 0 {
		if raw, err := a.call("GET", "/api/console", nil); !errors.Is(err, errAPIDown) {
			return raw, err
		}
		return ctlConsoleOffline(a.cfg), nil
	}
	raw, err := a.call("PUT", "/api/console", body)
	if errors.Is(err, errAPIDown) {
		return ctlConsoleSetOffline(a.cfg, a.paths.ConfigFile, body)
	}
	return raw, err
}

// readSecret 从标准输入读一行。密码与密钥不放在命令行参数里，那里 ps 看得到。
func readSecret(what string) (string, error) {
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if line = strings.TrimRight(line, "\r\n"); line == "" {
		return "", fmt.Errorf("write the %s to stdin", what)
	}
	return line, nil
}

func ctlPassword(a *apiClient, clear bool) (any, error) {
	pw := ""
	if !clear {
		var err error
		if pw, err = readSecret("new password"); err != nil {
			return nil, fmt.Errorf("%w, or use --clear to remove it", err)
		}
	}
	return a.call("PUT", "/api/session/password", map[string]string{"password": pw})
}

func ctlProxy(a *apiClient, set bool) (any, error) {
	if !set {
		return a.call("GET", "/api/proxy", nil)
	}
	// 地址里可能有密码，从标准输入读
	var body struct {
		URL       string `json:"url"`
		Update    bool   `json:"update"`
		Tailscale bool   `json:"tailscale"`
	}
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 16<<10)).Decode(&body); err != nil {
		return nil, fmt.Errorf("write the proxy settings to stdin as JSON: %v", err)
	}
	return a.call("PUT", "/api/proxy", body)
}

func ctlAuthKey(a *apiClient, tags []string) (any, error) {
	key, err := readSecret("auth key")
	if err != nil {
		return nil, err
	}
	key = strings.TrimSpace(key)
	if len(tags) == 0 {
		tags = a.cfg.Tailscale.Tags
	}
	if strings.HasPrefix(key, "tskey-client-") && len(tags) == 0 {
		return nil, errors.New("an OAuth client secret needs at least one tag, e.g. tag:serial-agent")
	}
	return a.call("POST", "/api/tailscale/login", map[string]any{
		"authKey":    key,
		"controlURL": a.cfg.Tailscale.ControlURL,
		"tags":       tags,
	})
}

func ctlStatus(c *apiClient) any {
	out := map[string]any{"platform": platform.Name()}
	if platform.OpenWrt() {
		out["service"] = deploy.OpenWrtServiceStatus()
		if photonicat.Available() {
			out["photonicat"] = photonicat.Status()
		}
	}
	st, err := c.call("GET", "/api/status", nil)
	out["running"] = err == nil
	if err != nil {
		out["console"] = ctlConsoleOffline(c.cfg)
		// rsagent 停止时也检查系统 Tailscale，LuCI 照样能提示未安装
		if c.cfg.Tailscale.EffectiveBackend() == config.BackendSystem {
			out["tailscale"] = systs.Detect(c.cfg.Tailscale.Socket())
		}
		if !errors.Is(err, errAPIDown) {
			out["error"] = err.Error()
		}
		return out
	}
	out["status"] = st
	// 登录链接的二维码（PNG data URL），LuCI 没有二维码库，直接显示这张图
	var ts struct {
		Tailscale struct {
			AuthURL string `json:"authURL"`
		} `json:"tailscale"`
	}
	if json.Unmarshal(st, &ts) == nil && ts.Tailscale.AuthURL != "" {
		if q := qrDataURL(ts.Tailscale.AuthURL); q != "" {
			out["authQR"] = q
		}
	}
	if ports, err := c.call("GET", "/api/serial/ports", nil); err == nil {
		var p struct {
			Ports json.RawMessage `json:"ports"`
		}
		if json.Unmarshal(ports, &p) == nil {
			out["ports"] = p.Ports
		}
	}
	if con, err := c.call("GET", "/api/console", nil); err == nil {
		out["console"] = con
	}
	if upd, err := c.call("GET", "/api/update/status", nil); err == nil {
		out["update"] = upd
	}
	return out
}

// qrDataURL 把 s 编成二维码 PNG 的 data URL；失败返回空。
func qrDataURL(s string) string {
	png, err := qrcode.Encode(s, qrcode.Medium, 256)
	if err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}

func ctlConsoleOffline(cfg *config.Config) map[string]any {
	return map[string]any{
		"port":        cfg.ConsolePort(),
		"lan":         cfg.Access.LAN,
		"listen":      cfg.Listen,
		"bind":        cfg.ConsoleBind(),
		"webPort":     cfg.Tailscale.WebPort,
		"passwordSet": cfg.Access.PasswordHash != "",
		"live":        false,
	}
}

// ctlConsoleSetOffline 在 rsagent 未运行时直接改配置文件，下次启动生效。
func ctlConsoleSetOffline(cfg *config.Config, file string, body map[string]any) (any, error) {
	oldPort := cfg.ConsolePort()
	port := oldPort
	if p, ok := body["port"].(int); ok {
		port = p
	}
	if v, ok := body["lan"].(bool); ok {
		cfg.Access.LAN = v
	}
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("port must be between 1 and 65535: %d", port)
	}
	host, _, _ := net.SplitHostPort(cfg.Listen)
	cfg.Listen = net.JoinHostPort(host, strconv.Itoa(port))
	if cfg.Tailscale.WebPort == oldPort {
		cfg.Tailscale.WebPort = port
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := cfg.Save(file); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res := ctlConsoleOffline(cfg)
	if err := systs.SyncConsoleFirewall(ctx, port, cfg.Access.LAN); err != nil {
		res["warning"] = err.Error()
	}
	return res, nil
}

func ctlService(op string) (any, error) {
	switch op {
	case "start", "stop", "restart", "enable", "disable":
	default:
		return nil, fmt.Errorf("unknown service action %q", op)
	}
	if !platform.OpenWrt() {
		return nil, errors.New("rsagent ctl service is only available on OpenWrt; use rsagent service")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if b, err := exec.CommandContext(ctx, deploy.ProcdInitScript, op).CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(b))
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s %s: %s", deploy.ProcdInitScript, op, msg)
	}
	return map[string]any{"ok": true, "service": deploy.OpenWrtServiceStatus()}, nil
}

type ctlPort struct {
	Name         string `json:"name"`
	IsUSB        bool   `json:"isUSB"`
	VID          string `json:"vid"`
	PID          string `json:"pid"`
	SerialNumber string `json:"serialNumber"`
}

// ctlBridges 读出当前的桥接配置。
func ctlBridges(c *apiClient) ([]config.Bridge, error) {
	raw, err := c.call("GET", "/api/bridges", nil)
	if err != nil {
		return nil, err
	}
	var v struct {
		Bridges []struct {
			Config config.Bridge `json:"config"`
		} `json:"bridges"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	out := make([]config.Bridge, 0, len(v.Bridges))
	for _, b := range v.Bridges {
		out = append(out, b.Config)
	}
	return out, nil
}

// forwardAdd 是 forward-add 的选项。
type forwardAdd struct {
	target, name, protocol string
	port                   int
}

// bridgeAdd 是 bridge-add 的选项。
type bridgeAdd struct {
	device, name, mode string
	baud, tcpPort      int
	matchUSB           bool
}

// ctlBridgeAdd 用与管理界面“新增桥接”相同的默认值新增一个桥接。
func ctlBridgeAdd(c *apiClient, o bridgeAdd) (any, error) {
	device, mode, tcpPort := o.device, o.mode, o.tcpPort
	if device == "" {
		return nil, errors.New("--device is required, e.g. --device /dev/ttyUSB0")
	}
	if mode != "rfc2217" && mode != "raw" {
		return nil, fmt.Errorf("--mode must be rfc2217 or raw")
	}
	list, err := ctlBridges(c)
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	ports := map[int]bool{c.cfg.ConsolePort(): true, c.cfg.Tailscale.WebPort: true}
	for _, b := range list {
		ids[b.ID] = true
		ports[b.TCPPort] = true
		if b.LocalPort > 0 {
			ports[b.LocalPort] = true
		}
	}
	for _, f := range c.cfg.Forwards {
		if f.Protocol == "tcp" {
			ports[f.Port] = true
		}
	}
	id := ""
	for i := 1; ; i++ {
		if id = fmt.Sprintf("b%d", i); !ids[id] {
			break
		}
	}
	if tcpPort == 0 {
		for tcpPort = 2217; ports[tcpPort]; tcpPort++ {
		}
	}
	b := config.Bridge{
		ID: id, Name: strings.TrimSpace(o.name), Port: device, Baud: o.baud, DataBits: 8, Parity: "N", StopBits: 1,
		Mode: mode, TCPPort: tcpPort, ClientPolicy: "replace", Enabled: true,
	}
	if b.Name == "" {
		b.Name = strings.TrimPrefix(device, "/dev/")
	}
	if o.matchUSB {
		raw, err := c.call("GET", "/api/serial/ports", nil)
		if err != nil {
			return nil, err
		}
		var v struct {
			Ports []ctlPort `json:"ports"`
		}
		_ = json.Unmarshal(raw, &v)
		for _, p := range v.Ports {
			if p.Name == device && p.IsUSB && (p.VID != "" || p.SerialNumber != "") {
				b.Match = &config.PortMatch{VID: p.VID, PID: p.PID, Serial: p.SerialNumber}
			}
		}
		if b.Match == nil {
			return nil, fmt.Errorf("%s is not a USB serial port with a USB ID; add it without --match-usb", device)
		}
	}
	if _, err := c.call("PUT", "/api/bridges", map[string]any{"bridges": append(list, b)}); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "bridge": b}, nil
}

func ctlBridgeRemove(c *apiClient, id string) (any, error) {
	list, err := ctlBridges(c)
	if err != nil {
		return nil, err
	}
	keep := list[:0]
	found := false
	for _, b := range list {
		if b.ID == id {
			found = true
			continue
		}
		keep = append(keep, b)
	}
	if !found {
		return nil, fmt.Errorf("no bridge with id %q", id)
	}
	if _, err := c.call("PUT", "/api/bridges", map[string]any{"bridges": keep}); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "removed": id}, nil
}
