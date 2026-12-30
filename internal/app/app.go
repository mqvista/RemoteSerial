// Package app 把配置、日志、tsnet 节点、web 服务等组件装配起来，供各子命令复用。
package app

import (
	"context"
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"time"

	"rsagent/internal/access"
	"rsagent/internal/bridge"
	"rsagent/internal/buildinfo"
	"rsagent/internal/config"
	"rsagent/internal/deploy"
	"rsagent/internal/forward"
	"rsagent/internal/i18n"
	"rsagent/internal/link"
	"rsagent/internal/logging"
	"rsagent/internal/netproxy"
	"rsagent/internal/platform"
	"rsagent/internal/remote"
	"rsagent/internal/tsnode"
	"rsagent/internal/update"
	"rsagent/internal/usb"
	"rsagent/internal/web"
)

// Options 是 run 子命令的运行参数，命令行覆盖配置文件。
type Options struct {
	DataDir    string
	Listen     string
	LogLevel   string
	Console    bool
	ShowUI     func() // 桌面模式下由壳层提供，用于单实例唤起窗口
	Background bool   // ui：启动时不弹出窗口，只显示托盘/菜单栏图标
	Mode       string // standalone | service，空为 standalone
	Handoff    func() // 部署页安装服务成功后调用，让本进程的 core 退位给服务
	Restart    func() // 应用更新后重启本进程；空表示不支持
	Quit       func() // 本机 POST /api/ui/quit 时退出本进程
}

// nodeConfig 由配置得到 Tailscale 节点参数。
func nodeConfig(cfg *config.Config, paths config.Paths) tsnode.Config {
	return tsnode.Config{
		StateDir:        paths.StateDir,
		Hostname:        cfg.Tailscale.Hostname,
		ControlURL:      cfg.Tailscale.ControlURL,
		UDPPort:         uint16(cfg.Tailscale.UDPPort),
		AdvertiseRoutes: cfg.Tailscale.AdvertiseRoutes,
		Tags:            cfg.Tailscale.Tags,
		Backend:         cfg.Tailscale.EffectiveBackend(),
		Socket:          cfg.Tailscale.Socket(),
	}
}

// Run 运行 core，阻塞到 ctx 取消。
func Run(ctx context.Context, o Options) error {
	if o.Mode == "" {
		o.Mode = "standalone"
	}
	paths := config.ResolvePaths(o.DataDir)
	if err := paths.Ensure(); err != nil {
		return fmt.Errorf("create data directory %s: %w", paths.DataDir, err)
	}

	cfg, created, err := config.Load(paths.ConfigFile)
	if err != nil {
		return err
	}
	i18n.SetLang(i18n.Resolve(cfg.Language))
	if o.LogLevel != "" {
		cfg.LogLevel = o.LogLevel
	}
	if o.Listen != "" {
		cfg.Listen = o.Listen
	}
	level, err := logging.ParseLevel(cfg.LogLevel)
	if err != nil {
		return err
	}

	lg, err := logging.Setup(logging.Options{Dir: paths.LogDir, Level: level, Console: o.Console})
	if err != nil {
		return err
	}
	defer lg.Close()
	logging.SetScrubber(netproxy.Scrub) // tshttpproxy 的日志带着完整的代理地址（含密码）

	lg.Info("rsagent started", "version", buildinfo.Version, "commit", buildinfo.Commit, "dataDir", paths.DataDir,
		"platform", platform.Name(), "tailscale", cfg.Tailscale.EffectiveBackend())
	if created {
		lg.Info("default config created", "file", paths.ConfigFile)
	}

	link.ShortenKeepAlive() // 要在节点启动之前

	hub := web.NewHub()
	var srv *web.Server

	var host atomic.Pointer[access.Host]
	con := &consoleNet{ctx: ctx, log: lg.Logger, webPort: cfg.Tailscale.WebPort}
	in := &tailnetIn{on: cfg.Channels.Tailscale.Enabled}
	node := tsnode.New(nodeConfig(cfg, paths), lg.Logger.With("mod", "tsnode"), tsnode.Hooks{
		OnStarted: func(*tsnode.Node) { in.started() },
		OnStopped: in.stopped,
		OnChange:  func(tsnode.Snapshot) { hub.Notify() },
	})
	bridges := bridge.NewManager(lg.Logger.With("mod", "bridge"), admitTailnet(node, host.Load, cfg, lg.Logger.With("mod", "bridge"), link.TargetSerial), hub.Notify)
	bridges.SetDialer(dialSerial(node, cfg))
	fwdLog := lg.Logger.With("mod", "forward")
	forwards := forward.NewManager(forward.Options{
		Log: fwdLog, Admit: admitTailnet(node, host.Load, cfg, fwdLog, link.TargetForward), Own: ownAdmin(cfg), OnChange: hub.Notify,
	})
	usbs := usb.NewManager(usb.Options{Log: lg.Logger.With("mod", "usb"), OnChange: hub.Notify})
	defer usbs.StopAll()
	in.open = func() {
		con.nodeStarted()
		bridges.SetListener(node.Listen)
		forwards.SetNetwork(node)
	}
	in.close = func() {
		con.nodeStopped()
		bridges.ClearListener()
		forwards.SetNetwork(nil)
	}
	con.node = node
	bridges.Apply(cfg.Bridges)
	forwards.Apply(cfg.Forwards)
	usbs.Apply(cfg.USB)
	prx := newProxyCtl(ctx, lg.Logger.With("mod", "proxy"), node, cfg.Proxy)
	go prx.loop()

	upd := update.New(update.Options{
		DataDir:   paths.DataDir,
		Current:   buildinfo.Version,
		URL:       cfg.Update.URL,
		AutoCheck: cfg.Update.AutoCheck,
		Log:       lg.Logger.With("mod", "update"),
		OnChange:  hub.Notify,
	})
	go upd.AutoCheckLoop(ctx)
	if err := update.JoinTrial(paths.DataDir, buildinfo.Version); err != nil {
		lg.Error("this version is on trial but cannot be rolled back", "err", err)
	} else if t, ok := update.ReadTrial(paths.DataDir); ok && t.To == buildinfo.Version {
		lg.Info("this version is on trial until the remote side confirms it", "previous", t.From, "deadline", t.Deadline)
	}
	updateWay := deploy.UpdateWay(deploy.Options{ExePath: currentExe(), DataDir: paths.DataDir, Listen: cfg.Listen}, o.Restart != nil, o.Mode == "service")

	srv = web.New(web.Deps{
		Log:         lg.Logger,
		Ring:        lg.Ring,
		Config:      cfg,
		Paths:       paths,
		Node:        node,
		Bridges:     bridges,
		Forwards:    forwards,
		USB:         usbs,
		Hub:         hub,
		ShowUI:      o.ShowUI,
		SetLogLevel: lg.SetLevel,
		Handoff:     o.Handoff,
		Updater:     upd,
		Restart:     o.Restart,
		Quit:        o.Quit,
		StartedAt:   time.Now(),
		Mode:        o.Mode,
		Console:     con,
		Proxy:       prx,
	})
	con.srv = srv
	if os.Getenv("RSAGENT_AUTH_KEY") != "" && !node.HasState() {
		if err := openTailnet(cfg, paths.ConfigFile); err != nil {
			lg.Error("failed to save config", "err", err)
		}
		in.allow(cfg.Snapshot().Channels.Tailscale.Enabled)
	}
	h, err := newAccess(paths, lg.Logger.With("mod", "access"), srv, bridges, forwards, usbs, updateWay, in.allow, hub.Notify)
	if err != nil {
		// 信任名单读不出来时不开放通道，其余功能照常
		lg.Error("remote access unavailable", "err", err)
	} else {
		defer h.Close()
		host.Store(h)
		h.Apply(cfg.Snapshot().Channels)
		srv.SetAccess(h)
	}
	remotes, err := remote.New(remote.Options{
		Dir: paths.RemoteDir, Log: lg.Logger.With("mod", "remote"), Name: hostName(),
		DialTailnet: node.Dial, OnChange: hub.Notify, Releases: upd,
	})
	if err != nil {
		lg.Error("saved remote devices unavailable", "err", err)
	} else {
		defer remotes.Close()
		srv.SetRemotes(remotes)
	}
	go statusFileLoop(ctx, cfg, node, bridges, lg.Logger.Warn)
	go devWatchLoop(ctx, lg.Logger.With("mod", "devwatch"), bridges.PortsSeen)

	if node.HasState() {
		lg.Info("found saved node state, bringing the node online")
		if err := node.Start(ctx, "", nil); err != nil {
			lg.Error("failed to bring the node online", "err", err)
		}
	} else if key := os.Getenv("RSAGENT_AUTH_KEY"); key != "" {
		// 无人值守部署：环境变量给 key（和 tag），首次启动自动入网。key 不写日志。
		tags := SplitTags(os.Getenv("RSAGENT_TAGS"))
		lg.Info("logging in automatically with RSAGENT_AUTH_KEY", "tags", tags)
		if err := node.Start(ctx, key, tags); err != nil {
			lg.Error("automatic login failed", "err", err)
		} else if len(tags) > 0 {
			cfg.Tailscale.Tags = tags
			if err := cfg.Save(paths.ConfigFile); err != nil {
				lg.Error("failed to save config", "err", err)
			}
		}
	} else {
		lg.Info("node is not logged in; waiting for an auth key in the UI")
	}

	// 服务模式启动时，前一个实例可能还占着端口（例如刚从单进程切换过来），重试 30 秒。
	bind := cfg.ConsoleBind()
	var ln net.Listener
	deadline := time.Now().Add(30 * time.Second)
	for {
		ln, err = net.Listen("tcp", bind)
		if err == nil || time.Now().After(deadline) || ctx.Err() != nil {
			break
		}
		lg.Warn("local admin UI port is in use, retrying shortly", "addr", bind, "err", err)
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	if err != nil {
		bridges.StopAll()
		forwards.StopAll()
		_ = node.Stop()
		return fmt.Errorf("listen on %s: %w", bind, err)
	}
	lg.Info("local admin UI listening", "url", "http://"+cfg.Listen+"/", "lan", cfg.Access.LAN)
	con.startLocal(ln, bind)
	<-ctx.Done()
	con.wait()
	bridges.StopAll()
	forwards.StopAll()
	if stopErr := node.Stop(); stopErr != nil {
		lg.Warn("stopping node", "err", stopErr)
	}
	lg.Info("rsagent exited")
	return nil
}
