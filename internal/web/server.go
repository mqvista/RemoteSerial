// Package web 提供 HTTP 管理界面：REST API、WebSocket 推送和内嵌的前端静态文件。
//
// 同一个 handler 挂在两个监听上：本机 127.0.0.1 监听完全信任，
// tailnet 监听由 WhoIs 认定设备，再经 internal/access 授权。请求来源通过 context 传递。
package web

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"rsagent/internal/access"
	"rsagent/internal/bridge"
	"rsagent/internal/config"
	"rsagent/internal/deploy"
	"rsagent/internal/forward"
	"rsagent/internal/logging"
	"rsagent/internal/remote"
	"rsagent/internal/tsnode"
	"rsagent/internal/update"
	"rsagent/internal/usb"
)

// Source 标记请求来自哪个监听。
type Source string

const (
	// SourceLocal 来自 127.0.0.1 引导监听。
	SourceLocal Source = "local"
	// SourceTailnet 来自 tsnet 监听。
	SourceTailnet Source = "tailnet"
	// SourceLAN 是本机监听收到的非回环请求（允许局域网访问时），需要登录。
	SourceLAN Source = "lan"
	// SourceRemote 经 Tailcat 或直连通道而来，已由 internal/access 认证。
	SourceRemote Source = "remote"
)

type ctxKey int

const sourceKey ctxKey = iota

// SourceOf 返回请求来源。
func SourceOf(r *http.Request) Source {
	if s, ok := r.Context().Value(sourceKey).(Source); ok {
		return s
	}
	return ""
}

// Deps 是 web 层依赖的运行时对象。
type Deps struct {
	Log         *slog.Logger
	Ring        *logging.Ring
	Config      *config.Config
	Paths       config.Paths
	Node        *tsnode.Node
	Bridges     *bridge.Manager
	Forwards    *forward.Manager
	USB         *usb.Manager
	Hub         *Hub
	ShowUI      func() // 非空表示本进程带桌面壳，POST /api/ui/show 会唤起窗口
	SetLogLevel func(string) error
	Handoff     func() // 安装服务成功后停止本进程 core，standalone 模式才有
	Updater     *update.Updater
	Restart     func() // 应用更新后重启本进程；空表示不支持
	Quit        func() // 退出本进程，供本机 POST /api/ui/quit 使用
	StartedAt   time.Time
	Mode        string // standalone | service | shell
	// Console 在运行中切换本机管理界面的端口与局域网访问；空表示不支持（需重启生效）。
	Console ConsoleControl
	// Proxy 套用前置代理设置；空表示只保存、重启后生效。
	Proxy ProxyControl
}

// ConsoleControl 由 app 实现：按新的配置重新监听本机与 tailnet 侧管理界面，失败时保持原样。
type ConsoleControl interface {
	Apply(bind string, webPort int) error
}

// Server 是 HTTP 管理界面。
type Server struct {
	deps Deps
	mux  *http.ServeMux
	hub  *Hub

	sysMu  sync.Mutex
	sysJob *sysJob // 最近一次系统 tailscale 操作

	sess *sessions

	access     *access.Host
	channelsMu sync.Mutex
	forwardsMu sync.Mutex
	usbMu      sync.Mutex
	remotes    *remote.Manager

	applying applying
	driver   driverInstall // 虚拟串口与使用 USB 设备的驱动
	usbipd   driverInstall // Windows：共享 USB 设备用的 usbipd-win

	firewall struct { // firewallBlocks 的结果
		sync.Mutex
		at     time.Time
		port   int
		udp    bool
		blocks bool
	}
}

// New 构造 Server 并注册路由。
func New(d Deps) *Server {
	if d.Hub == nil {
		d.Hub = NewHub()
	}
	s := &Server{deps: d, mux: http.NewServeMux(), hub: d.Hub, sess: newSessions()}
	s.driver.action, s.usbipd.action = deploy.ActionUSBIPInstall, deploy.ActionUSBIPDInstall
	s.routes()
	return s
}

// Notify 触发一次状态推送。
func (s *Server) Notify() { s.hub.Notify() }

// Handler 返回带来源标记的根 handler。本机监听（SourceLocal）按对方地址再细分为本机、tailnet 与局域网。
func (s *Server) Handler(src Source) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		src := src
		if src == SourceLocal {
			src = s.classify(r)
		}
		ctx := context.WithValue(r.Context(), sourceKey, src)
		s.mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ListenAndServe 在 addr 上监听并阻塞到 ctx 取消。
func (s *Server) ListenAndServe(ctx context.Context, addr string, src Source) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln, src)
}

// Serve 用给定监听器提供服务，ctx 取消时优雅关闭。tsnet 的监听器也走这里。
func (s *Server) Serve(ctx context.Context, ln net.Listener, src Source) error {
	// 已升级的连接（WebSocket）不归 Shutdown 管，靠请求的 ctx 结束
	base, closePages := context.WithCancel(context.Background())
	defer closePages()
	srv := &http.Server{
		BaseContext:       func(net.Listener) context.Context { return base },
		Handler:           s.Handler(src),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ConnContext:       withConn,
		ConnState: func(c net.Conn, st http.ConnState) {
			if st == http.StateNew && s.deps.Log != nil {
				s.deps.Log.Debug("new HTTP connection", "source", src, "remote", c.RemoteAddr().String())
			}
		},
	}
	if src != SourceRemote { // 经其他通道来的在 access 里登记过了
		ln = trackedListener{ln}
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
