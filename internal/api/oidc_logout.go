package api

import (
	"github.com/andrk774/cloudbox/internal/secure"
	"net/http"
	"time"
)

func (s *Server) oidcBackchannelLogout(w http.ResponseWriter, r *http.Request) {
	p, issuer := s.loginProvider(r)
	if p == nil {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := r.ParseForm(); err != nil {
		writeErr(w, 400, "invalid logout request")
		return
	}
	c, err := p.VerifyLogout(r.Context(), r.PostForm.Get("logout_token"))
	if err != nil {
		writeErr(w, 400, "invalid logout token")
		return
	}
	tx, err := s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(r.Context(), `INSERT INTO oidc_logout_replays(issuer,jti,expires_at) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, issuer, c.JTI, time.Unix(c.Exp, 0))
	if err != nil {
		fail(w, err)
		return
	}
	n, err := res.RowsAffected()
	if err != nil {
		fail(w, err)
		return
	}
	if n == 1 {
		_, err = tx.ExecContext(r.Context(), `DELETE FROM sessions WHERE oidc_issuer=$1 AND ($2='' OR oidc_sid=$2) AND ($3='' OR oidc_subject=$3)`, issuer, c.Sid, c.Sub)
		if err != nil {
			fail(w, err)
			return
		}
	}
	if err = tx.Commit(); err != nil {
		fail(w, err)
		return
	}
	okJSON(w)
}

func (s *Server) oidcLogout(w http.ResponseWriter, r *http.Request) {
	tok := tokenFrom(r)
	if tok == "" {
		if c, err := r.Cookie(s.sessionCookieName()); err == nil {
			tok = c.Value
		}
	}
	var issuer string
	err := s.DB.QueryRowContext(r.Context(), `SELECT oidc_issuer FROM sessions WHERE token_hash=$1`, secure.SHA256Hex(tok)).Scan(&issuer)
	if err != nil {
		writeErr(w, 401, "session required")
		return
	}
	p := s.OIDC
	if issuer == s.Cfg.MangoIssuer {
		p = s.MangoOIDC
	}
	// Local logout always succeeds, even while the identity provider is unavailable.
	if _, err := s.DB.ExecContext(r.Context(), `DELETE FROM sessions WHERE token_hash=$1`, secure.SHA256Hex(tok)); err != nil {
		fail(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: s.sessionCookieName(), Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.sessionCookieName() != sessionCookie, SameSite: http.SameSiteLaxMode})
	target := ""
	if p != nil && issuer != "" {
		target, _ = p.LogoutURL(r.Context(), s.Cfg.PublicURL+"/")
	}
	writeJSON(w, 200, map[string]any{"ok": true, "logout_url": target})
}
