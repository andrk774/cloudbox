package api

import (
	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/secure"
	"net/http"
	"strconv"
	"time"
)

func (s *Server) identityProof(w http.ResponseWriter, r *http.Request) (*auth.User, string, bool) {
	u, tok := s.sessionUser(r)
	if u == nil || tok == "" {
		writeErr(w, 401, "session required")
		return nil, "", false
	}
	if !s.allow(r, "identity-reauth", 5, 5*time.Minute) {
		writeErr(w, 429, "too many attempts")
		return nil, "", false
	}
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "invalid proof")
		return nil, "", false
	}
	if in.Password != "" && s.Cfg.LocalAuthEnabled() {
		verified, err := s.Auth.Authenticate(r.Context(), u.Username, in.Password)
		if err == nil && verified.ID == u.ID {
			if u.TOTP {
				ok, e := s.Auth.CheckSecondFactor(r.Context(), u.ID, in.Code)
				if e != nil || !ok {
					writeErr(w, 403, "second factor required")
					return nil, "", false
				}
			}
			return u, tok, true
		}
		writeErr(w, 403, "invalid password")
		return nil, "", false
	}
	var at int64
	err := s.DB.QueryRowContext(r.Context(), `SELECT oidc_auth_time FROM sessions WHERE token_hash=$1 AND method='oidc'`, secure.SHA256Hex(tok)).Scan(&at)
	now := time.Now().Unix()
	if err != nil || at < now-300 || at > now+60 {
		writeErr(w, 403, "recent reauthentication required; sign in again with reauth=1")
		return nil, "", false
	}
	return u, tok, false
}
func (s *Server) identityLink(w http.ResponseWriter, r *http.Request) {
	u, tok, _ := s.identityProof(w, r)
	if u == nil {
		return
	}
	s.oidcBegin(w, r, u.ID, secure.SHA256Hex(tok))
}
func (s *Server) identityUnlink(w http.ResponseWriter, r *http.Request) {
	u, _, local := s.identityProof(w, r)
	if u == nil {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "invalid identity id")
		return
	}
	if err = s.Auth.UnlinkIdentity(r.Context(), u.ID, id, local, s.Cfg.OIDCIssuer, s.Cfg.MangoIssuer); err != nil {
		writeErr(w, 409, "cannot unlink identity or final login method")
		return
	}
	okJSON(w)
}
func (s *Server) identityList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.DB.QueryContext(r.Context(), `SELECT id,provider,issuer,created_at FROM identity_links WHERE user_id=$1 ORDER BY id`, userFrom(r).ID)
	if err != nil {
		fail(w, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var p, i string
		var at time.Time
		if err = rows.Scan(&id, &p, &i, &at); err != nil {
			fail(w, err)
			return
		}
		out = append(out, map[string]any{"id": id, "provider": p, "issuer": i, "created_at": at})
	}
	if err = rows.Err(); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, out)
}
