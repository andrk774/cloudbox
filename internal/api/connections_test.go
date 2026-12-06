package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/db"
	"github.com/andrk774/cloudbox/internal/wopi"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
)

func TestConnectionsOwnershipProofRevocation(t *testing.T) {
	dsn := os.Getenv("CONNECTIONS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("dedicated database required")
	}
	u, e := url.Parse(dsn)
	if e != nil || u.Hostname() != "127.0.0.1" || u.Path != "/mango_audit_cloudbox" {
		t.Fatal("must use disposable loopback database")
	}
	raw, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer raw.Close()
	if _, e = raw.Exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`); e != nil {
		t.Fatal(e)
	}
	database, e := db.Open(context.Background(), dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer database.Close()
	if _, e = database.Exec(`INSERT INTO users(id,username,password_hash) VALUES(1,'alice','disabled'),(2,'bob','disabled')`); e != nil {
		t.Fatal(e)
	}
	var challenge string
	var sends atomic.Int32
	var revoked atomic.Bool
	var pauseExchange atomic.Bool
	exchangeStarted, exchangeRelease := make(chan struct{}), make(chan struct{})
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/oauth/token":
			if pauseExchange.Load() {
				close(exchangeStarted)
				<-exchangeRelease
			}
			r.ParseForm()
			digest := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(digest[:]) != challenge {
				t.Error("PKCE mismatch")
				w.WriteHeader(400)
				return
			}
			w.Write([]byte(`{"access_token":"snt_fixture","scope":"profile offline messages"}`))
		case "/api/v1/oauth/revoke":
			revoked.Store(true)
			w.Write([]byte(`{}`))
		default:
			if revoked.Load() || r.Header.Get("Authorization") != "Bearer snt_fixture" {
				w.WriteHeader(401)
				return
			}
			switch r.URL.Path {
			case "/api/v1/users/me":
				w.Write([]byte(`{"id":21,"first_name":"Remote","last_name":"Alice"}`))
			case "/api/v1/users/21/friends":
				w.Write([]byte(`{"items":[{"id":22,"first_name":"Friend","username":"friend"}],"next_cursor":null}`))
			case "/api/v1/conversations/2/messages":
				sends.Add(1)
				w.Write([]byte(`{}`))
			default:
				t.Error("unexpected upstream", r.URL.Path)
				w.WriteHeader(404)
			}
		}
	}))
	defer source.Close()
	s := &Server{DB: database, Auth: &auth.Service{DB: database}, WOPI: &wopi.Server{}, Web: fstest.MapFS{}, connectionsHTTP: source.Client()}
	s.Cfg.Secret = strings.Repeat("test", 16)
	s.Cfg.PublicURL = "https://cloudbox.test"
	s.Cfg.SocialNetURL = source.URL
	s.Cfg.SocialNetClientID = "fixture"
	a, e := s.Auth.CreateSession(context.Background(), 1, "test", "127.0.0.1", "password")
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.Auth.CreateSession(context.Background(), 2, "test", "127.0.0.1", "password")
	if e != nil {
		t.Fatal(e)
	}
	handler := s.Handler()
	req := func(method, path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	start := func() string {
		w := req("POST", "/api/connections/socialnet/start", a, `{"chats":true}`)
		if w.Code != 200 {
			t.Fatal("start", w.Code, w.Body.String())
		}
		var v map[string]string
		json.Unmarshal(w.Body.Bytes(), &v)
		u, _ := url.Parse(v["authorization_url"])
		challenge = u.Query().Get("code_challenge")
		return "/api/connections/socialnet/callback?code=fixture&state=" + u.Query().Get("state")
	}
	if w := req("GET", "/api/connections", "", ""); w.Code != 401 {
		t.Fatal("anonymous access")
	}
	callback := start()
	if w := req("GET", callback, b, ""); w.Code != 400 {
		t.Fatal("cross-user callback accepted")
	}
	if w := req("GET", callback, a, ""); w.Code != 303 {
		t.Fatal("callback", w.Code, w.Body.String())
	}
	if w := req("GET", callback, a, ""); w.Code != 400 {
		t.Fatal("code replay accepted")
	}
	var ciphertext []byte
	database.QueryRow(`SELECT encrypted_token FROM service_connections WHERE user_id=1`).Scan(&ciphertext)
	if strings.Contains(string(ciphertext), "snt_fixture") {
		t.Fatal("plaintext credential stored")
	}
	p, _ := s.connectionProvider("socialnet")
	if _, e = s.openConnection(ciphertext, connectionAAD(2, p)); e == nil {
		t.Fatal("credential transferable to another owner")
	}
	if w := req("GET", "/api/connections/socialnet/contacts", a, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Friend") {
		t.Fatal("contacts", w.Code, w.Body.String())
	}
	if w := req("GET", "/api/connections/socialnet/contacts", b, ""); w.Code != 409 {
		t.Fatal("cross-user contacts exposed")
	}
	if w := req("POST", "/api/connections/socialnet/chats/2/messages", a, `{"text":"hello","request_id":"11111111-1111-4111-8111-111111111111"}`); w.Code != 200 {
		t.Fatal("send", w.Code, w.Body.String())
	}
	if sends.Load() != 1 {
		t.Fatal("send count")
	}
	if w := req("DELETE", "/api/connections/socialnet", b, ""); w.Code != 200 {
		t.Fatal("other account unlink")
	}
	if w := req("GET", "/api/connections/socialnet/contacts", a, ""); w.Code != 200 {
		t.Fatal("other account removed grant")
	}
	start() // pending authorization must be invalidated by disconnect, too.
	if w := req("DELETE", "/api/connections/socialnet", a, ""); w.Code != 200 || !revoked.Load() {
		t.Fatal("revoke failed", w.Code, w.Body.String())
	}
	if w := req("GET", "/api/connections/socialnet/contacts", a, ""); w.Code != 409 {
		t.Fatal("access after unlink")
	}
	var pending int
	database.QueryRow(`SELECT count(*) FROM service_connection_states`).Scan(&pending)
	if pending != 0 {
		t.Fatal("pending callback retained")
	}
	// Disconnect while an OAuth exchange is in flight cannot resurrect access.
	revoked.Store(false)
	callback = start()
	pauseExchange.Store(true)
	completed := make(chan *httptest.ResponseRecorder, 1)
	go func() { completed <- req("GET", callback, a, "") }()
	<-exchangeStarted
	w := req("DELETE", "/api/connections/socialnet", a, "")
	close(exchangeRelease)
	if w.Code != 200 {
		t.Fatal("concurrent unlink", w.Code)
	}
	if result := <-completed; result.Code != 409 {
		t.Fatal("in-flight callback restored connection", result.Code)
	}
	var connections int
	database.QueryRow(`SELECT count(*) FROM service_connections`).Scan(&connections)
	if connections != 0 {
		t.Fatal("connection resurrected")
	}
}
