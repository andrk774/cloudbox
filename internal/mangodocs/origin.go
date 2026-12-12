package mangodocs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var opaqueSession = regexp.MustCompile(`^[a-f0-9]{48}$`)

// ValidateOrigins permits HTTP only for loopback development. Public deployments
// require two distinct HTTPS origins, with no path/query/userinfo ambiguity.
func ValidateOrigins(app, engine string) error {
	if engine == "" {
		u, e := url.Parse(app)
		if e == nil && u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1") {
			return nil
		}
		return errors.New("public Mango Docs requires a separate editor origin")
	}
	parse := func(raw string) (*url.URL, error) {
		u, e := url.Parse(raw)
		if e != nil || u == nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			return nil, errors.New("invalid document origin")
		}
		if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")) {
			return nil, errors.New("document origins require HTTPS")
		}
		return u, nil
	}
	a, e := parse(app)
	if e != nil {
		return e
	}
	b, e := parse(engine)
	if e != nil {
		return e
	}
	if strings.EqualFold(a.Host, b.Host) {
		return errors.New("editor must use a separate host from application")
	}
	return nil
}
func originHost(raw string) string {
	u, e := url.Parse(raw)
	if e != nil {
		return ""
	}
	return u.Host
}
func hashGrant(raw string) string { b := sha256.Sum256([]byte(raw)); return hex.EncodeToString(b[:]) }

// HostGate is outside the CloudBox middleware: the editor origin can never route
// to account APIs, static application scripts, WebDAV, login or service workers.
// The dedicated origin does not receive or use CloudBox cookies.
func (s *Service) HostGate(app http.Handler) http.Handler {
	if s.EnginePublicURL == "" {
		return app
	}
	engine := http.NewServeMux()
	engine.HandleFunc("GET /docs/frame/{session}", s.engineFrame)
	engine.HandleFunc("POST /docs/engine-auth/{session}", s.engineAuth)
	engine.HandleFunc("GET /docs/engine/{session}/{rest...}", s.proxy)
	engine.HandleFunc("POST /docs/engine/{session}/{rest...}", s.proxy)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ValidateOrigins(s.PublicURL, s.EnginePublicURL) != nil {
			http.Error(w, "Invalid editor origin configuration", 503)
			return
		}
		if strings.EqualFold(r.Host, originHost(s.EnginePublicURL)) {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Cache-Control", "no-store")
			engine.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/docs/engine/") || strings.HasPrefix(r.URL.Path, "/docs/frame/") || strings.HasPrefix(r.URL.Path, "/docs/engine-auth/") {
			http.NotFound(w, r)
			return
		}
		app.ServeHTTP(w, r)
	})
}
func (s *Service) issueEngineGrant(ctx context.Context, u Identity, sid string) (string, error) {
	if ValidateOrigins(s.PublicURL, s.EnginePublicURL) != nil || s.SessionValid == nil || len(u.SessionHash) != 64 || !s.SessionValid(ctx, u.SessionHash, u.ID) {
		return "", errors.New("verified login session required")
	}
	ticket := randomID()
	_, e := s.DB.ExecContext(ctx, `INSERT INTO docs_engine_grants(session_id,login_hash,ticket_hash) VALUES($1,$2,$3)`, sid, u.SessionHash, hashGrant(ticket))
	return ticket, e
}
func (s *Service) grantIdentity(ctx context.Context, sid, hash, column string) (Identity, bool) {
	// Column is always selected by server code, never request data.
	if !opaqueSession.MatchString(sid) || len(hash) != 64 || s.SessionValid == nil {
		return Identity{}, false
	}
	var uid int64
	var login string
	query := `SELECT d.user_id,g.login_hash FROM docs_engine_grants g JOIN docs_sessions d ON d.id=g.session_id WHERE g.session_id=$1 AND g.` + column + `=$2 AND g.expires_at>now() AND NOT d.revoked AND d.expires_at>now()`
	if column == "ticket_hash" {
		query += ` AND g.ticket_expires>now()`
	}
	if e := s.DB.QueryRowContext(ctx, query, sid, hash).Scan(&uid, &login); e != nil {
		return Identity{}, false
	}
	if !s.SessionValid(ctx, login, uid) {
		return Identity{}, false
	}
	if _, _, e := s.access(ctx, uid, sid); e != nil {
		return Identity{}, false
	}
	return Identity{ID: uid, SessionHash: login}, true
}
func (s *Service) engineCookieName(sid string) string {
	if strings.HasPrefix(s.EnginePublicURL, "https://") {
		return "__Secure-MangoDocs-" + sid
	}
	return "MangoDocs-" + sid
}
func (s *Service) engineIdentity(r *http.Request) (Identity, bool) {
	if !strings.EqualFold(r.Host, originHost(s.EnginePublicURL)) {
		return Identity{}, false
	}
	sid := r.PathValue("session")
	c, e := r.Cookie(s.engineCookieName(sid))
	if e != nil || !opaqueSession.MatchString(c.Value) {
		return Identity{}, false
	}
	return s.grantIdentity(r.Context(), sid, hashGrant(c.Value), "cookie_hash")
}
func (s *Service) engineAuth(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != s.EnginePublicURL {
		http.Error(w, "Forbidden origin", 403)
		return
	}
	sid := r.PathValue("session")
	var body struct {
		Ticket string `json:"ticket"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body) != nil || !opaqueSession.MatchString(body.Ticket) {
		http.Error(w, "Invalid ticket", 400)
		return
	}
	hash := hashGrant(body.Ticket)
	if _, ok := s.grantIdentity(r.Context(), sid, hash, "ticket_hash"); !ok {
		http.Error(w, "Expired or revoked ticket", 403)
		return
	}
	cookie := randomID()
	// Atomic consumption: even concurrent replays can only establish one cookie.
	result, e := s.DB.ExecContext(r.Context(), `UPDATE docs_engine_grants SET ticket_hash='',cookie_hash=$3 WHERE session_id=$1 AND ticket_hash=$2 AND ticket_expires>now() AND expires_at>now()`, sid, hash, hashGrant(cookie))
	if e != nil {
		http.Error(w, "Unavailable", 503)
		return
	}
	count, e := result.RowsAffected()
	if e != nil || count != 1 {
		http.Error(w, "Ticket already consumed", 403)
		return
	}
	secure := strings.HasPrefix(s.EnginePublicURL, "https://")
	sameSite := http.SameSiteLaxMode
	if secure {
		sameSite = http.SameSiteNoneMode
	}
	http.SetCookie(w, &http.Cookie{Name: s.engineCookieName(sid), Value: cookie, Path: "/docs/engine/" + sid + "/", HttpOnly: true, Secure: secure, SameSite: sameSite, MaxAge: 7200})
	jsonOut(w, 200, map[string]bool{"ok": true})
}

var framePage = template.Must(template.New("frame").Parse(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Mango Docs editor</title><style nonce="{{.Nonce}}">html,body,#office-editor{margin:0;width:100%;height:100%;overflow:hidden}body{font:14px sans-serif;background:#fff}#error{padding:24px;color:#a22}</style></head><body><div id="office-editor"></div><div id="error" hidden></div><script nonce="{{.Nonce}}">
'use strict';
const parentOrigin={{.Parent}},sid={{.Session}};let editor=null,started=false;
const send=(event,data)=>parent.postMessage({kind:'mango-docs-event',session:sid,event,data},parentOrigin);
const fail=()=>{document.getElementById('error').hidden=false;document.getElementById('error').textContent='Не удалось запустить редактор. Вернитесь в библиотеку и откройте файл заново.';send('onError',{errorDescription:'Editor connection failed'});};
addEventListener('message',async event=>{
 if(event.source!==parent||event.origin!==parentOrigin||event.data?.session!==sid)return;
 const msg=event.data;
 if(msg.kind==='mango-docs-destroy'){try{editor?.destroyEditor()}catch{}editor=null;return}
 if(msg.kind!=='mango-docs-init'||started)return;started=true;
 try {
  const auth=await fetch('/docs/engine-auth/'+sid,{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/json'},body:JSON.stringify({ticket:msg.ticket})});if(!auth.ok)throw Error('auth');
  const script=document.createElement('script');script.src='/docs/engine/'+sid+'/web-apps/apps/api/documents/api.js';
  await new Promise((resolve,reject)=>{script.onload=resolve;script.onerror=reject;document.head.append(script)});
  if(!window.DocsAPI?.DocEditor)throw Error('engine');
  const config={...msg.config,width:'100%',height:'100%',events:{
   onAppReady:()=>send('onAppReady'),onDocumentReady:()=>send('onDocumentReady'),
   onDocumentStateChange:e=>send('onDocumentStateChange',e?.data===true),
   onError:e=>send('onError',{errorDescription:String(e?.data?.errorDescription||'Editor error').slice(0,500)}),
   onRequestClose:()=>send('onRequestClose')
  }};
  editor=new DocsAPI.DocEditor('office-editor',config);
 }catch{fail()}
});
send('bridgeReady');
</script></body></html>`))

func (s *Service) engineFrame(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("session")
	if !opaqueSession.MatchString(sid) {
		http.NotFound(w, r)
		return
	}
	nonce := randomID()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", fmt.Sprintf("default-src 'none'; script-src 'self' 'nonce-%s'; style-src 'nonce-%s'; connect-src 'self'; frame-src 'self'; frame-ancestors %s; base-uri 'none'; form-action 'none'", nonce, nonce, s.PublicURL))
	framePage.Execute(w, struct{ Nonce, Parent, Session string }{nonce, s.PublicURL, sid})
}
