package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"rsagent/internal/access"
	"rsagent/internal/bridge"
	"rsagent/internal/config"
	"rsagent/internal/forward"
	"rsagent/internal/link"
	"rsagent/internal/msg"
	"rsagent/internal/remote"
	"rsagent/internal/tsnode"
	"rsagent/internal/usb"
	"rsagent/internal/web"
)

// 两个实例在本机互连：控制端的本机端口通到被控端才能访问的地址，TCP 与 UDP 都可以。
func TestUseRemoteForwardOnLocalPort(t *testing.T) {
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	targets := make(chan net.Conn, 10)
	go func() {
		for {
			c, err := tcp.Accept()
			if err != nil {
				return
			}
			targets <- c
		}
	}()
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	go func() {
		buf := make([]byte, 2000)
		for {
			n, from, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = udp.WriteTo(buf[:n], from)
		}
	}()

	// 被控端
	paths := config.ResolvePaths(t.TempDir())
	log := slog.New(slog.DiscardHandler)
	bridges := bridge.NewManager(log, nil, nil)
	defer bridges.StopAll()
	forwards := forward.NewManager(forward.Options{})
	defer forwards.StopAll()
	closedPort := freeTCPPort(t)
	list := []config.Forward{
		{ID: "t", Name: "plc", Protocol: "tcp", Target: tcp.Addr().String(), Port: 1, Enabled: true},
		{ID: "u", Name: "syslog", Protocol: "udp", Target: udp.LocalAddr().String(), Port: 1, Enabled: true},
		{ID: "x", Name: "gone", Protocol: "tcp", Target: "127.0.0.1:" + strconv.Itoa(closedPort), Port: 2, Enabled: true},
	}
	forwards.Apply(list)
	srv := web.New(web.Deps{Log: log, Config: config.Default(), Paths: paths, Bridges: bridges, Forwards: forwards})
	host, err := newAccess(paths, log, srv, bridges, forwards, usb.NewManager(usb.Options{}), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	host.Apply(config.Channels{Direct: config.DirectChannel{Enabled: true, Bind: "127.0.0.1", Port: freeTCPPort(t)}})
	until(t, "direct channel", func() bool { return host.Status().Direct.State == access.StateOnline })
	grant, token, err := host.NewToken("laptop")
	if err != nil {
		t.Fatal(err)
	}

	// 控制端
	ctl, err := remote.New(remote.Options{Dir: t.TempDir(), Name: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	ds := host.Status().Direct
	id, err := ctl.Add("", "direct://"+ds.Listen+"?fp="+ds.Fingerprint+"&token="+token, "")
	if err != nil {
		t.Fatal(err)
	}
	status := func() remote.Status { return ctl.Status()[0] }
	until(t, "the remote and its forwards", func() bool { s := status(); return s.State == remote.StateOnline && len(s.Info.Forwards) == 3 })
	if f := status().Info.Forwards[0]; f.Name != "plc" || f.Protocol != link.FormTCP || f.Target != tcp.Addr().String() || len(status().Info.Devices) != 0 {
		t.Fatalf("info %+v", status().Info)
	}
	open := func(device, form string) string {
		t.Helper()
		port, err := ctl.SetForward(id, remote.Forward{Target: link.TargetForward, Device: device, Form: form, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		until(t, "the local port", func() bool {
			for _, f := range status().Forwards {
				if f.Device == device {
					return f.Listening
				}
			}
			return false
		})
		return "127.0.0.1:" + strconv.Itoa(port)
	}
	local := open("t", link.FormTCP)
	connect := func() (client, target net.Conn) {
		t.Helper()
		c, err := net.Dial("tcp", local)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		select {
		case target = <-targets:
		case <-time.After(10 * time.Second):
			t.Fatal("the target was not reached")
		}
		t.Cleanup(func() { _ = target.Close() })
		return c, target
	}
	ends := func(who string, c net.Conn) {
		t.Helper()
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
		if _, err := c.Read(make([]byte, 1)); err == nil {
			t.Fatalf("%s got data", who)
		} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
			t.Fatalf("%s is still connected", who)
		}
	}
	// 请求发完就结束发送，回应照样收得全：半关闭要穿过两段转发与 TLS
	c, target := connect()
	_, _ = io.WriteString(c, "request")
	_ = c.(*net.TCPConn).CloseWrite()
	if got, err := io.ReadAll(target); err != nil || string(got) != "request" {
		t.Fatalf("target got %q, %v", got, err)
	}
	_, _ = io.WriteString(target, "reply")
	_ = target.Close()
	if got, err := io.ReadAll(c); err != nil || string(got) != "reply" {
		t.Fatalf("client got %q, %v", got, err)
	}
	// 任一边关闭，另一边随之关闭
	c, target = connect()
	_ = c.Close()
	ends("the target", target)
	_ = target.Close()
	c, target = connect()
	_ = target.Close()
	ends("the client", c)
	_ = c.Close()
	until(t, "all connections to end", func() bool { return forwards.Status()[0].Clients == 0 })

	// 多条同时使用，在授权页合成一行
	c, target = connect()
	_, _ = connect()
	until(t, "one merged row", func() bool {
		for _, s := range host.Status().Sessions {
			if s.Target == link.TargetForward {
				return s.Device == "t" && s.Count == 2
			}
		}
		return false
	})

	u, err := net.Dial("udp", open("u", link.FormUDP))
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	for _, text := range []string{"one", "two"} {
		_, _ = io.WriteString(u, text)
		_ = u.SetReadDeadline(time.Now().Add(10 * time.Second))
		buf := make([]byte, 100)
		if n, err := u.Read(buf); err != nil || string(buf[:n]) != text {
			t.Fatalf("UDP: got %q, %v", buf[:n], err)
		}
	}

	// 目标连不上时控制端说得出原因
	x, err := net.Dial("tcp", open("x", link.FormTCP))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	ends("the client of an unreachable target", x)
	until(t, "the reason", func() bool {
		for _, f := range status().Forwards {
			if f.Device == "x" {
				return f.Problem != nil && f.Problem.Code == "link."+string(link.CodeUnreachable)
			}
		}
		return false
	})

	// 撤销后立即断开
	if err := host.Revoke(grant); err != nil {
		t.Fatal(err)
	}
	ends("the client of a revoked grant", c)
	ends("the target of a revoked grant", target)
}

// 网络串口不能连到本程序自己：原始 TCP 没有协商，连到管理端口就等于以本机使用者的身份操作。
func TestNetworkSerialRefusesOwnPorts(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	port := func(l net.Listener) int { return l.Addr().(*net.TCPAddr).Port }
	cfg := config.Default()
	dial := dialSerial(tsnode.New(tsnode.Config{StateDir: t.TempDir()}, slog.New(slog.DiscardHandler), tsnode.Hooks{}), cfg)
	try := func(host string, l net.Listener) error {
		c, err := dial(context.Background(), "tcp", net.JoinHostPort(host, strconv.Itoa(port(l))))
		if err == nil {
			_ = c.Close()
		}
		return err
	}
	cfg.Listen = ln.Addr().String()
	for _, host := range []string{"127.0.0.1", "localhost"} {
		if err := try(host, ln); !errors.Is(err, msg.SerialOwnPort()) {
			t.Errorf("the admin port as %s: %v", host, err)
		}
	}
	cfg.Listen = "127.0.0.1:7890"
	cfg.Bridges = []config.Bridge{{ID: "b1", LocalPort: port(ln), TCPPort: port(other)}}
	if err := try("127.0.0.1", ln); !errors.Is(err, msg.SerialOwnPort()) {
		t.Errorf("a local port: %v", err)
	}
	if err := try("127.0.0.1", other); err != nil { // 网络端口只监听在 tailnet 地址上
		t.Errorf("another program: %v", err)
	}
}

func TestOwnAdmin(t *testing.T) {
	cfg := config.Default() // 本机 7890，tailnet 侧 80 或 7890
	own := ownAdmin(cfg)
	for addr, want := range map[string]bool{
		"127.0.0.1:7890": true, "127.0.0.2:7890": true, "[::1]:7890": true, "[::ffff:127.0.0.1]:7890": true, "0.0.0.0:7890": true,
		"127.0.0.1:8080": false, "192.0.2.10:7890": false,
	} {
		if got := own(netip.MustParseAddrPort(addr)); got != want {
			t.Errorf("%s: %v", addr, got)
		}
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		p := netip.MustParsePrefix(a.String())
		if !own(netip.AddrPortFrom(p.Addr(), 7890)) {
			t.Errorf("%s is an address of this computer", p.Addr())
		}
	}
}
