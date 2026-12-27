package web

import (
	"cmp"
	"context"
	"html/template"
	"net"
	"net/http"
	"strings"
	"sync"

	"rsagent/internal/access"
	"rsagent/internal/i18n"
	"rsagent/internal/link"
	"rsagent/internal/msg"
	"rsagent/internal/tsnode"
)

// GET /api/link：tailnet 中另一台 rsagent 作为控制端接入。只认 tailnet 来源，授权由 ServeTailnet 判断，
// 没有通过时对方才能得到它认识的原因。
func (s *Server) handleLink(w http.ResponseWriter, r *http.Request) {
	id := IdentityOf(r)
	if s.access == nil || id == nil || !link.IsUpgrade(r) {
		http.NotFound(w, r)
		return
	}
	c, err := link.AcceptUpgrade(w)
	if err != nil {
		s.deps.Log.Debug("link upgrade failed", "remote", r.RemoteAddr, "err", err)
		return
	}
	s.access.ServeTailnet(c, id)
}

// admitTailnet 判断一台 tailnet 设备能不能使用管理界面，并登记它的连接。不能时已写好回应，返回假。
func (s *Server) admitTailnet(w http.ResponseWriter, r *http.Request, id *tsnode.Identity) (access.Peer, bool) {
	if s.access == nil {
		// 信任名单读不出来：只按设置判断
		if !access.TailnetOpen(s.deps.Config.Snapshot().Channels) {
			writeErr(w, http.StatusForbidden, msg.RequestDenied())
			return access.Peer{}, false
		}
		return access.Peer{Name: id.Node, Channel: link.ChannelTailscale}, true
	}
	peer, code := s.access.CheckTailnet(id)
	if code == "" {
		if c, ok := r.Context().Value(connKey).(*trackedConn); !ok || c.track(s.access, peer) {
			return peer, true
		}
		code = link.CodeRejected
	}
	s.deps.Log.Debug("tailnet request refused", "node", id.Node, "code", code, "path", r.URL.Path)
	text := msg.Msg{Code: "link." + string(code)}
	s.refuse(w, r, text, code == link.CodePairingRequired)
	return access.Peer{}, false
}

// refuse 说明为什么不能使用管理界面：浏览器得到一页文字，wait 时自己刷新，授权后就进得来；程序得到错误代码。
func (s *Server) refuse(w http.ResponseWriter, r *http.Request, text msg.Msg, wait bool) {
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		writeErr(w, http.StatusForbidden, text)
		return
	}
	lang := cmp.Or(i18n.Normalize(r.Header.Get("Accept-Language")), i18n.EN)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	_ = refusedPage.Execute(w, map[string]any{"Lang": lang, "Text": text.In(string(lang)), "Wait": wait})
}

var refusedPage = template.Must(template.New("").Parse(`<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>rsagent</title>
{{if .Wait}}<meta http-equiv="refresh" content="3">{{end}}<style>
body{margin:0;min-height:100vh;display:grid;place-items:center;background:#fff;color:#374151;font:14px "Segoe UI","Microsoft YaHei UI","PingFang TC",sans-serif}
</style></head><body><p>{{.Text}}</p></body></html>`))

// trackedConn 是管理端口上的一条连接。来自 tailnet 的，通过授权后登记到 access，关闭时注销。
type trackedConn struct {
	net.Conn
	mu     sync.Mutex
	done   bool
	peer   string
	closed func()
}

// track 登记连接；同一条连接只登记一次。设备已不被信任时返回假，连接随即关闭。
func (c *trackedConn) track(h *access.Host, p access.Peer) bool {
	c.mu.Lock()
	if c.peer == p.ID {
		c.mu.Unlock()
		return true
	}
	old := c.closed
	c.peer, c.closed = p.ID, nil
	c.mu.Unlock()
	if old != nil {
		old() // 刚从直接放行变成单独批准，编号换了
	}
	f := h.Track(c, p) // 不能持有 c.mu：不被信任时它会关闭 c
	if f == nil {
		return false
	}
	c.mu.Lock()
	gone := c.done
	c.closed = f
	c.mu.Unlock()
	if gone {
		f()
	}
	return true
}

func (c *trackedConn) Close() error {
	c.mu.Lock()
	f := c.closed
	c.closed, c.done = nil, true
	c.mu.Unlock()
	err := c.Conn.Close()
	if f != nil {
		f()
	}
	return err
}

// NetConn 与 CloseWrite 供换成本协议之后的连接使用：保活与半关闭要到得了里面的连接。
func (c *trackedConn) NetConn() net.Conn { return c.Conn }
func (c *trackedConn) CloseWrite() error { return link.CloseWrite(c.Conn) }

type trackedListener struct{ net.Listener }

func (l trackedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &trackedConn{Conn: c}, nil
}

func withConn(ctx context.Context, c net.Conn) context.Context {
	if p, ok := access.PeerOf(c); ok {
		return context.WithValue(ctx, peerKey, p)
	}
	return context.WithValue(ctx, connKey, c)
}
