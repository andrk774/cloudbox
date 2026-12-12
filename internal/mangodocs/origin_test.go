package mangodocs

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestValidateSeparateEditorOrigins(t *testing.T) {
	for _, pair := range [][2]string{{"https://cloud.example", "https://office.example"}, {"http://127.0.0.1:18081", "http://127.0.0.1:18083"}, {"http://localhost:8080", ""}} {
		if e := ValidateOrigins(pair[0], pair[1]); e != nil {
			t.Fatal(pair, e)
		}
	}
	for _, pair := range [][2]string{{"https://cloud.example", ""}, {"https://cloud.example", "https://cloud.example"}, {"https://cloud.example", "http://office.example"}, {"https://cloud.example", "https://office.example/path"}, {"https://cloud.example", "https://evil@office.example"}, {"https://cloud.example", "https://office.example?x=1"}, {"https://cloud.example", "https://office.example#x"}, {"https://cloud.example", "https://CLOUD.EXAMPLE"}} {
		if e := ValidateOrigins(pair[0], pair[1]); e == nil {
			t.Fatal("accepted unsafe origins", pair)
		}
	}
}

func TestSeparateOriginClosesLogoutUpgradePostgres(t *testing.T) {
	f, session, login := separateFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buffer, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		fmt.Fprint(buffer, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		buffer.Flush()
		var one [1]byte
		conn.Read(one[:])
	}))
	defer upstream.Close()
	f.svc.InternalURL = upstream.URL
	ticket, err := f.svc.issueEngineGrant(context.Background(), Identity{ID: f.editor, SessionHash: login}, session.Session)
	if err != nil {
		t.Fatal(err)
	}
	w := exchangeTicket(t, f, session.Session, ticket, f.svc.EnginePublicURL)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	gateway := httptest.NewServer(f.svc.HostGate(f.mux))
	defer gateway.Close()
	u, _ := url.Parse(gateway.URL)
	conn, err := net.DialTimeout("tcp", u.Host, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET /docs/engine/%s/doc/%s/c/ HTTP/1.1\r\nHost: office.example\r\nOrigin: https://office.example\r\nCookie: %s=%s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n", session.Session, session.Config.Document.Key, cookie.Name, cookie.Value)
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, nil)
	if err != nil || response.StatusCode != 101 {
		t.Fatalf("upgrade failed %v %+v", err, response)
	}
	if _, err = f.db.Exec(`DELETE FROM sessions WHERE token_hash=$1`, login); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	conn.SetReadDeadline(started.Add(25 * time.Second))
	_, err = reader.ReadByte()
	if err == nil {
		t.Fatal("unexpected data")
	}
	if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("logged-out socket remained open")
	}
	t.Logf("isolated editor stream disconnected after logout in %s", time.Since(started).Round(time.Millisecond))
}
func TestEngineHostCannotRouteApplication(t *testing.T) {
	s := &Service{PublicURL: "https://cloud.example", EnginePublicURL: "https://office.example"}
	calls := 0
	h := s.HostGate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.Write([]byte("APP")) }))
	for _, path := range []string{"/api/me", "/api/auth/login", "/dav/", "/docs/editor.js", "/sw.js", "/"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "https://office.example"+path, nil))
		if w.Code != 404 {
			t.Fatal(path, w.Code)
		}
	}
	sid := strings.Repeat("a", 48)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://office.example/docs/frame/"+sid, nil))
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors https://cloud.example") || strings.Contains(w.Body.String(), "CloudBox session") {
		t.Fatal("invalid isolated frame", w.Code)
	}
	if !strings.Contains(w.Body.String(), `parentOrigin="https://cloud.example"`) {
		t.Fatal("origin was not safely encoded", w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://cloud.example/docs/engine/"+sid+"/web-apps/x.js", nil))
	if w.Code != 404 {
		t.Fatal("engine reachable at app origin")
	}
	if calls != 0 {
		t.Fatal("application received engine-host request", calls)
	}
}
func separateFixture(t *testing.T) (*docsSecurityFixture, docsSecuritySession, string) {
	f := newDocsSecurityFixture(t)
	n := f.create()
	f.grant(n.ID, f.editor, true)
	session := f.open(f.editor, n.ID)
	f.svc.PublicURL = "https://cloud.example"
	f.svc.EnginePublicURL = "https://office.example"
	login := hashGrant(randomID())
	if _, e := f.db.Exec(`INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')`, login, f.editor); e != nil {
		t.Fatal(e)
	}
	f.svc.SessionValid = func(ctx context.Context, hash string, uid int64) bool {
		var valid bool
		e := f.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE token_hash=$1 AND user_id=$2 AND expires_at>now())`, hash, uid).Scan(&valid)
		return e == nil && valid
	}
	return f, session, login
}
func exchangeTicket(t *testing.T, f *docsSecurityFixture, sid, ticket, origin string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"ticket": ticket})
	r := httptest.NewRequest("POST", "https://office.example/docs/engine-auth/"+sid, bytes.NewReader(body))
	r.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	f.svc.HostGate(f.mux).ServeHTTP(w, r)
	return w
}
func TestSeparateOriginGrantPostgres(t *testing.T) {
	f, session, login := separateFixture(t)
	ticket, e := f.svc.issueEngineGrant(context.Background(), Identity{ID: f.editor, SessionHash: login}, session.Session)
	if e != nil {
		t.Fatal(e)
	}
	if w := exchangeTicket(t, f, session.Session, ticket, "https://evil.example"); w.Code != 403 {
		t.Fatal("cross-origin exchange accepted", w.Code)
	}
	w := exchangeTicket(t, f, session.Session, ticket, f.svc.EnginePublicURL)
	if w.Code != 200 {
		t.Fatal("exchange", w.Code, w.Body.String())
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("missing cookie")
	}
	c := cookies[0]
	if !c.HttpOnly || !c.Secure || c.Domain != "" || c.Path != "/docs/engine/"+session.Session+"/" || c.MaxAge != 7200 {
		t.Fatal("unsafe cookie scope", c)
	}
	if w := exchangeTicket(t, f, session.Session, ticket, f.svc.EnginePublicURL); w.Code != 403 {
		t.Fatal("ticket replay accepted", w.Code)
	}
	var leaked, duplicatedPrefix bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != ""
		// Pinned ONLYOFFICE nginx constructs redirects as host + prefix.
		duplicatedPrefix = r.Header.Get("X-Forwarded-Host")+r.Header.Get("X-Forwarded-Prefix") != "office.example/docs/engine/"+session.Session
		w.Write([]byte("engine-script"))
	}))
	defer upstream.Close()
	f.svc.InternalURL = upstream.URL
	proxy := func(sid string, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", f.svc.EnginePublicURL+"/docs/engine/"+sid+"/web-apps/x.js", nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		r.Header.Set("Origin", origin)
		r.Header.Set("Authorization", "Bearer app-secret-must-not-forward")
		r.Header.Set("X-Forwarded-Prefix", "/attacker-prefix")
		w := httptest.NewRecorder()
		f.svc.HostGate(f.mux).ServeHTTP(w, r)
		return w
	}
	if w := proxy(session.Session, nil, f.svc.EnginePublicURL); w.Code != 401 {
		t.Fatal("cookie-less proxy accepted", w.Code)
	}
	if w := proxy(session.Session, c, "https://evil.example"); w.Code != 403 {
		t.Fatal("wrong-origin proxy", w.Code)
	}
	if w := proxy(session.Session, c, f.svc.EnginePublicURL); w.Code != 200 || leaked || duplicatedPrefix {
		t.Fatal("authorized proxy, credential leak or incorrect forwarded path", w.Code, leaked, duplicatedPrefix)
	}
	other := strings.Repeat("b", 48)
	copied := *c
	copied.Name = f.svc.engineCookieName(other)
	if w := proxy(other, &copied, f.svc.EnginePublicURL); w.Code != 401 {
		t.Fatal("cookie escaped document scope", w.Code)
	}
	if _, e := f.db.Exec(`DELETE FROM sessions WHERE token_hash=$1`, login); e != nil {
		t.Fatal(e)
	}
	if w := proxy(session.Session, c, f.svc.EnginePublicURL); w.Code != 401 {
		t.Fatal("logout did not revoke engine grant", w.Code)
	}
}
