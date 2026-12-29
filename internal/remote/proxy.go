package remote

import (
	"net/http"
	"net/http/httputil"
	"net/url"

	"rsagent/internal/msg"
)

// Proxy 把界面的一个请求转给远端的管理接口（R-016），WebSocket 也一样。path 是远端的路径，各段逐个给出；查询
// 参数照原样带上。哪些接口可以转由调用方决定。远端给出的回应照转，连不上时由 fail 答复。
func (m *Manager) Proxy(w http.ResponseWriter, r *http.Request, id string, path []string, fail func(http.ResponseWriter, error)) {
	l := m.link(id)
	if l == nil {
		fail(w, msg.RemoteNotOnline())
		return
	}
	target := &url.URL{Scheme: "http", Host: "remote", RawQuery: r.URL.RawQuery}
	for _, p := range path {
		target.Path += "/" + p
		target.RawPath += "/" + url.PathEscape(p) // 段里的斜杠不能变成路径
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL, p.Out.Host = target, target.Host
			// 来源在本机已检查过；浏览器给本机的凭据不能交给远端
			for _, h := range []string{"Origin", "Referer", "Cookie", "Authorization", "Sec-Fetch-Site", "Sec-Fetch-Mode", "Sec-Fetch-Dest"} {
				p.Out.Header.Del(h)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Del("Set-Cookie")
			return nil
		},
		Transport:     l.web,
		FlushInterval: -1,
		ErrorHandler:  func(w http.ResponseWriter, _ *http.Request, err error) { fail(w, err) },
	}
	proxy.ServeHTTP(w, r)
}
