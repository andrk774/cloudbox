package api

import (
	"context"
	"github.com/andrk774/cloudbox/internal/mangodocs"
	"github.com/andrk774/cloudbox/internal/secure"
	"net/http"
)

func (s *Server) DocsIdentity(r *http.Request) (mangodocs.Identity, bool) {
	u, token := s.sessionUser(r)
	if u == nil {
		return mangodocs.Identity{}, false
	}
	identity := mangodocs.Identity{ID: u.ID, Name: u.Username}
	if token != "" {
		identity.SessionHash = secure.SHA256Hex(token)
	}
	return identity, true
}

func (s *Server) DocsSessionValid(ctx context.Context, hash string, uid int64) bool {
	var valid bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.user_id=$2 AND s.expires_at>now() AND (NOT $3 OR s.method='oidc'))`, hash, uid, s.Auth.DisableBasic).Scan(&valid)
	return err == nil && valid
}

// ReverseProxy needs to reach Hijacker for authenticated WebSocket upgrades.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
