package web

import (
	"net/http"

	"rsagent/internal/link"
)

// GET /api/link：tailnet 中另一台 rsagent 作为控制端接入。只认 tailnet 来源，白名单已在 authMiddleware 检查。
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
	s.access.ServeTailnet(c, id.Node)
}
