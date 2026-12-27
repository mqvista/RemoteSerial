package web

import (
	"context"
	"net/http"
	"rsagent/internal/msg"
	"strings"

	"rsagent/internal/tsnode"
)

const (
	identityKey ctxKey = iota + 10
	peerKey
)

// IdentityOf 返回 tailnet 请求方身份，本机请求返回 nil。
func IdentityOf(r *http.Request) *tsnode.Identity {
	id, _ := r.Context().Value(identityKey).(*tsnode.Identity)
	return id
}

// authMiddleware 拒绝跨站请求，再对 tailnet 来源做 WhoIs 校验与白名单检查，局域网来源要求登录，本机来源直接放行。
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
		if !s.identityAllowed(id) {
			s.deps.Log.Warn("login name not in the allowlist, access denied", "login", id.LoginName, "node", id.Node, "tags", id.Tags, "path", r.URL.Path)
			writeErr(w, http.StatusForbidden, msg.RequestDenied())
			return
		}
		ctx := context.WithValue(r.Context(), identityKey, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) identityAllowed(id *tsnode.Identity) bool {
	return identityAllowed(s.deps.Config.Snapshot().Access.AllowedLogins, id)
}

// identityAllowed 检查 tailnet 请求方身份是否在白名单内。
// 白名单支持三种规则（不区分大小写）：
//   - 个人登录名，如 you@gmail.com（也兼容 tagged-devices）
//   - 标签，如 tag:mqvista
//   - 节点名，如 mq-router 或 mq-router.tail859833.ts.net
func identityAllowed(allowed []string, id *tsnode.Identity) bool {
	if len(allowed) == 0 {
		return true
	}
	if id == nil {
		return false
	}
	login := strings.ToLower(strings.TrimSpace(id.LoginName))
	node := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(id.Node), "."))
	shortNode, _, _ := strings.Cut(node, ".")
	for _, raw := range allowed {
		a := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if a == "" {
			continue
		}
		if strings.HasPrefix(a, "tag:") {
			for _, t := range id.Tags {
				if strings.ToLower(strings.TrimSpace(t)) == a {
					return true
				}
			}
			continue
		}
		if login != "" && a == login {
			return true
		}
		if node != "" && (a == node || a == shortNode) {
			return true
		}
	}
	return false
}
