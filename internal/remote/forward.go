package remote

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"strconv"
	"sync"
	"time"

	"rsagent/internal/link"
	"rsagent/internal/msg"
)

const listenRetry = 5 * time.Second

// forwarder 是一个打开的本机端口。远端不在线时端口仍开着，连进来的立即断开。
type forwarder struct {
	l      *peerLink
	f      Forward
	cancel context.CancelFunc
	done   chan struct{}

	mu        sync.Mutex
	listening bool
	clients   int
	problem   *msg.Payload
}

// setForwards 让打开的本机端口与清单一致，没有变化的不受影响。
func (l *peerLink) setForwards(list []Forward) {
	want := map[string]Forward{}
	for _, f := range list {
		if f.Enabled {
			f.Virtual = false // 由 setVirtuals 管，开关它不影响本机端口
			want[f.key()] = f
		}
	}
	l.mu.Lock()
	var stale []*forwarder
	for k, w := range l.forwards {
		f, ok := want[k]
		same := w.f
		same.Name = f.Name // 只供显示，改了不必重开端口
		if ok && f == same {
			delete(want, k)
			continue
		}
		stale = append(stale, w)
		delete(l.forwards, k)
	}
	l.mu.Unlock()
	for _, w := range stale { // 先全部关掉再开新的，两个设备才能互换端口
		w.cancel()
		<-w.done
	}
	for k, f := range want {
		ctx, cancel := context.WithCancel(l.ctx)
		w := &forwarder{l: l, f: f, cancel: cancel, done: make(chan struct{})}
		l.mu.Lock()
		l.forwards[k] = w
		l.mu.Unlock()
		go func() {
			defer close(w.done)
			w.run(ctx)
		}()
	}
}

func (l *peerLink) fillForward(s *ForwardStatus) {
	l.mu.Lock()
	w := l.forwards[s.key()]
	l.mu.Unlock()
	if w != nil {
		w.mu.Lock()
		s.Listening, s.Clients, s.Problem = w.listening, w.clients, w.problem
		w.mu.Unlock()
	}
}

func (w *forwarder) set(change func()) {
	w.mu.Lock()
	change()
	w.mu.Unlock()
	w.l.m.o.OnChange()
}

// run 监听到 ctx 取消；端口被占用时定时重试。
func (w *forwarder) run(ctx context.Context) {
	for ctx.Err() == nil {
		ln, err := listenLocal(w.f)
		if err != nil {
			w.l.m.o.Log.Warn("local port unavailable", "port", w.f.Port, "err", err)
			w.set(func() { w.problem = problemOf(msg.RemotePortInUse(w.f.Port).With(err)) })
			sleep(ctx, listenRetry)
			continue
		}
		w.set(func() { w.listening, w.problem = true, nil })
		stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
		switch ln := ln.(type) {
		case net.PacketConn:
			err = link.ServePackets(ln, func(c net.Conn) { w.serve(ctx, c) })
			if ctx.Err() == nil {
				w.l.m.o.Log.Warn("local port failed", "port", w.f.Port, "err", err)
				sleep(ctx, time.Second)
			}
		case net.Listener:
			if w.f.Target == link.TargetWeb {
				w.serveWeb(ctx, ln)
			} else {
				w.accept(ctx, ln)
			}
		}
		stop()
		_ = ln.Close()
		w.set(func() { w.listening = false })
	}
}

// open 打开远端的目标，并记下最近一次的失败供界面显示。
func (w *forwarder) open(ctx context.Context) (net.Conn, error) {
	c, err := w.l.openTarget(ctx, link.Hello{Target: w.f.Target, ID: w.f.Device, Form: w.f.Form})
	w.set(func() { w.problem = problemOf(err) })
	return c, err
}

func (w *forwarder) accept(ctx context.Context, ln net.Listener) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() == nil {
				w.l.m.o.Log.Warn("accept failed", "port", w.f.Port, "err", err)
				sleep(ctx, time.Second)
			}
			return
		}
		wg.Go(func() { w.serve(ctx, c) })
	}
}

// serve 为本机的一条连接打开远端的设备并转发，阻塞到结束。打不开时关闭 c；端口转发的目标连不上也是这样，
// 本机的程序看到的与直接连目标时相近。
func (w *forwarder) serve(ctx context.Context, c net.Conn) {
	defer context.AfterFunc(ctx, func() { _ = c.Close() })()
	r, err := w.open(ctx)
	if err != nil {
		w.l.m.o.Log.Info("remote device not available", "remote", w.l.saved.ID, w.f.Target, w.f.Device, "err", err)
		_ = c.Close()
		return
	}
	w.set(func() { w.clients++ })
	switch {
	case w.f.Target == link.TargetSerial:
		link.Relay(c, r)
	case w.f.Form == link.FormUDP:
		link.RelayPackets(c, link.Packets(r))
	default:
		link.Splice(c, r)
	}
	w.set(func() { w.clients-- })
}

// serveWeb 把远端的管理界面开在本机端口上。
func (w *forwarder) serveWeb(ctx context.Context, ln net.Listener) {
	srv := &http.Server{Handler: webProxy(w.f.Port, w.open), ReadHeaderTimeout: 10 * time.Second}
	defer context.AfterFunc(ctx, func() { _ = srv.Close() })()
	_ = srv.Serve(ln)
}

// webProxy 逐个请求转发。只接受以本机地址访问的请求：别的网站可以把自己的域名解析到 127.0.0.1，
// 借使用者的浏览器操作远端。
func webProxy(port int, open func(context.Context) (net.Conn, error)) http.Handler {
	hosts := map[string]bool{}
	for _, h := range []string{"127.0.0.1", "localhost"} {
		hosts[net.JoinHostPort(h, strconv.Itoa(port))] = true
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host = "http", r.In.Host
			r.Out.Host = r.In.Host // 被控端按 Origin 与 Host 是否一致识别跨站请求
		},
		Transport: &http.Transport{
			DialContext:        func(ctx context.Context, _, _ string) (net.Conn, error) { return open(ctx) },
			IdleConnTimeout:    30 * time.Second,
			DisableCompression: true,
		},
		FlushInterval: -1,
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			http.Error(rw, err.Error(), http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if !hosts[r.Host] {
			http.Error(rw, "unexpected host", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(rw, r)
	})
}
