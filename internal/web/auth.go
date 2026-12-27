package web

import (
	"context"
	"net/http"

	"rsagent/internal/link"
	"rsagent/internal/msg"
	"rsagent/internal/tsnode"
)

const (
	identityKey ctxKey = iota + 10
	peerKey
	connKey
)

// IdentityOf 返回 tailnet 请求方身份，本机请求返回 nil。
func IdentityOf(r *http.Request) *tsnode.Identity {
	id, _ := r.Context().Value(identityKey).(*tsnode.Identity)
	return id
}

// authMiddleware 拒绝跨站请求，再对 tailnet 来源做 WhoIs 校验与授权（R-013），局域网来源要求登录，本机来源直接放行。
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if crossSite(r) || (SourceOf(r) == SourceLocal && !localName(r.Host)) {
			s.deps.Log.Warn("cross-site request refused", "source", SourceOf(r), "remote", r.RemoteAddr, "host", r.Host, "origin", r.Header.Get("Origin"), "path", r.URL.Path)
			writeErr(w, http.StatusForbidden, msg.RequestCrossSite())
			return
		}
		if SourceOf(r) == SourceLAN {
			if s.lanGate(w, r) {
				next.ServeHTTP(w, r)
			}
			return
		}
		if SourceOf(r) != SourceTailnet {
			// 本机来源也处理 LuCI 跳转带来的令牌，去掉地址里的令牌
			if s.redeemFromQuery(w, r) {
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		// 另一台 rsagent 的连接不查名字：网页发不出这种请求，它可能是按自己登记的域名连来的
		if !link.IsUpgrade(r) && !s.tailnetName(r.Host) {
			s.deps.Log.Warn("request for an unknown host name refused", "remote", r.RemoteAddr, "host", r.Host, "path", r.URL.Path)
			s.refuse(w, r, msg.RequestUnknownName(hostOnly(r.Host)), false)
			return
		}
		if s.deps.Node == nil {
			writeErr(w, http.StatusServiceUnavailable, msg.TailscaleNotReady())
			return
		}
		id, err := s.deps.Node.WhoIs(r.Context(), r.RemoteAddr)
		if err != nil {
			s.deps.Log.Warn("WhoIs failed, access denied", "remote", r.RemoteAddr, "err", err)
			writeErr(w, http.StatusForbidden, msg.RequestUnknownIdentity())
			return
		}
		ctx := context.WithValue(r.Context(), identityKey, id)
		if r.URL.Path == link.UpgradePath && link.IsUpgrade(r) {
			next.ServeHTTP(w, r.WithContext(ctx)) // 由 handleLink 认证
			return
		}
		peer, ok := s.admitTailnet(w, r, id)
		if !ok {
			return
		}
		ctx = context.WithValue(ctx, peerKey, peer)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
