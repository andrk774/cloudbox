package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
	"github.com/andrk774/cloudbox/internal/talk"
	"github.com/andrk774/cloudbox/internal/wopi"
)

func TestSharedFileSearchAndTransfer(t *testing.T) {
	ctx := t.Context()
	d := isolatedAPIDatabase(t, "CB_SHARED_TEST_DATABASE_URL")
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	_, e := d.Exec(`INSERT INTO users(id,username,password_hash) VALUES(1,'alice','disabled'),(2,'bob','disabled'),(3,'chris','disabled')`)
	check(e)
	st, e := storage.NewLocal(t.TempDir())
	check(e)
	svc := &files.Service{DB: d, St: st, TmpDir: t.TempDir(), MaxUpload: 20 << 20, MaxVersions: 3}
	const chat = "dd44ef30-e8ef-4ac8-9002-896b16442e58"
	const rid = "b0115c5a-d9d2-4695-999b-4c056a7057b4"
	const fileName = "Смета & плюс+.txt"
	const doc = "контрольная строка фонарь"
	private, e := svc.Mkdir(ctx, 1, nil, "private-path")
	check(e)
	album, e := svc.Mkdir(ctx, 1, &private.ID, "Album")
	check(e)
	doc1, e := svc.Write(ctx, 1, &album.ID, fileName, strings.NewReader(doc))
	check(e)
	doc2, e := svc.Write(ctx, 3, nil, fileName, strings.NewReader(doc))
	check(e)
	_, e = svc.Write(ctx, 2, nil, fileName, strings.NewReader(doc))
	check(e)
	_, e = svc.Write(ctx, 1, &private.ID, fileName, strings.NewReader(doc))
	check(e)
	_, e = d.Exec(`INSERT INTO node_text(node_id,version_id,content,tsv)
      SELECT id,current_version_id,$1,to_tsvector('russian',$1) FROM nodes WHERE NOT is_dir`, doc)
	check(e)
	recipient := int64(2)
	group, e := svc.CreateGroup(ctx, "Test")
	check(e)
	check(svc.SetGroupMembers(ctx, group.ID, []int64{2}))
	_, e = svc.ShareWith(ctx, 1, album.ID, nil, &group.ID, true)
	check(e)
	direct, e := svc.ShareWith(ctx, 1, doc1.ID, &recipient, nil, false)
	check(e)
	direct2, e := svc.ShareWith(ctx, 3, doc2.ID, &recipient, nil, false)
	check(e)
	check(svc.SetFavorite(ctx, 2, doc1.ID, true))
	var delivered atomic.Value
	var links, copies atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fixture/received" {
			// Simulate the receiving conversation's own attachment store.
			// It is deliberately independent from the CloudBox ACL.
			if r.Header.Get("Authorization") != "Bearer fixture-recipient" || delivered.Load() == nil {
				http.NotFound(w, r)
				return
			}
			io.WriteString(w, delivered.Load().(string))
			return
		}
		if r.URL.Path != "/v1/cloudbox/token" && r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing grant")
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/v1/cloudbox/token":
			io.WriteString(w, `{"access_token":"fixture","scope":"messages"}`)
		case "/v1/cloudbox/me":
			io.WriteString(w, `{"id":"1","name":"Demo"}`)
		case "/v1/cloudbox/conversations":
			io.WriteString(w, `{"items":[{"id":"`+chat+`","title":"Testing"}]}`)
		case "/v1/cloudbox/conversations/" + chat + "/messages":
			var msg map[string]string
			if json.NewDecoder(r.Body).Decode(&msg) != nil || msg["clientMsgId"] != rid || msg["body"] != "https://cloudbox.test/#/file-id/"+doc1.ID {
				t.Error("unexpected link")
			}
			links.Add(1)
		case "/v1/cloudbox/conversations/" + chat + "/files":
			data, e := io.ReadAll(r.Body)
			if e != nil || string(data) != doc || r.URL.Query().Get("name") != fileName || r.URL.Query().Get("clientMsgId") != rid || r.Header.Get("Content-Type") != "application/octet-stream" {
				t.Error("wrong file copy")
			}
			delivered.Store(string(data))
			copies.Add(1)
		default:
			t.Errorf("unexpected upstream path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer other.Close()
	s := &Server{DB: d, Auth: &auth.Service{DB: d}, Files: svc, WOPI: &wopi.Server{}, Talk: &talk.Service{DB: d, Hub: talk.NewHub()}, Web: os.DirFS("../../web/static"), connectionsHTTP: other.Client()}
	s.Cfg.Secret = strings.Repeat("test", 16)
	s.Cfg.PublicURL = "https://cloudbox.test"
	s.Cfg.MessengerURL = other.URL
	alice, e := s.Auth.CreateSession(ctx, 1, "test", "127.0.0.1", "password")
	check(e)
	bob, e := s.Auth.CreateSession(ctx, 2, "test", "127.0.0.1", "password")
	check(e)
	handler := s.Handler()
	do := func(token, method, path, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s got %d expected %d %s", method, path, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	fetch := func(query string, expected int) []files.Node {
		t.Helper()
		body := do(bob, "GET", "/api/search?scope=shared&q="+url.QueryEscape(query), "", 200)
		var nodes []files.Node
		if json.Unmarshal([]byte(body), &nodes) != nil || len(nodes) != expected || strings.Contains(body, "private-path") || strings.Contains(body, private.ID) {
			t.Fatalf("unexpected search result %s", body)
		}
		for _, n := range nodes {
			if n.ParentID != nil || n.Path != "" || n.OwnerName == "" || n.OwnerName == "bob" {
				t.Fatal("privacy failure")
			}
		}
		return nodes
	}
	do(bob, "GET", "/api/search?scope=unknown&q=x", "", 400)
	mine := do(bob, "GET", "/api/search?q="+url.QueryEscape("Смета"), "", 200)
	if strings.Contains(mine, doc1.ID) || strings.Contains(mine, doc2.ID) || !strings.Contains(mine, fileName[:10]) {
		t.Fatal("wrong owner scope", mine)
	}
	names := fetch("смета", 2)
	if names[0].OwnerName == names[1].OwnerName {
		t.Fatal("duplicate shares returned")
	}
	found := fetch("фонарь", 2)
	for _, n := range found {
		if !strings.Contains(n.Snippet, "фонарь") || n.CanWrite == nil || *n.CanWrite != (n.ID == doc1.ID) || n.Favorite != (n.ID == doc1.ID) {
			t.Fatal("wrong snippet or rights", n)
		}
	}
	fetch("%", 0)
	if strings.Contains(do(bob, "GET", "/api/files?parent="+album.ID, "", 200), private.ID) {
		t.Fatal("parent exposed")
	}
	if strings.Contains(do(bob, "GET", "/api/files/"+doc1.ID, "", 200), album.ID) {
		t.Fatal("get exposed ancestor")
	}
	if strings.Contains(do(bob, "GET", "/api/shared-with-me", "", 200), private.ID) {
		t.Fatal("shares exposed ancestor")
	}
	// Replace an indexed file. Old text must not be returned while the indexer catches up.
	_, e = svc.Write(ctx, 3, nil, fileName, strings.NewReader("changed"))
	check(e)
	fetch("фонарь", 1)
	check(svc.DeleteUserShare(ctx, direct2.ID))
	check(svc.DeleteUserShare(ctx, direct.ID))
	fetch("смета", 1)
	do(bob, "GET", "/api/files/"+doc1.ID+"/content", "", 200)
	do(alice, "POST", "/api/connections/messenger/start", `{"contacts":false,"chats":false}`, 400)
	start := do(alice, "POST", "/api/connections/messenger/start", `{"contacts":false,"chats":true}`, 200)
	var params map[string]string
	check(json.Unmarshal([]byte(start), &params))
	u, e := url.Parse(params["authorization_url"])
	check(e)
	if u.Query().Get("scope") != "messages" {
		t.Fatal("unexpected requested scope")
	}
	do(alice, "GET", "/api/connections/messenger/callback?code=mock&state="+u.Query().Get("state"), "", 303)
	do(alice, "GET", "/api/connections/messenger/contacts", "", 403)
	var page struct {
		Generation string `json:"generation"`
	}
	check(json.Unmarshal([]byte(do(alice, "GET", "/api/connections/messenger/chats", "", 200)), &page))
	if page.Generation == "" {
		t.Fatal("generation missing")
	}
	var audience struct {
		Revision  string            `json:"audience_revision"`
		Direct    []files.UserShare `json:"user_shares"`
		Inherited []files.UserShare `json:"inherited"`
	}
	check(json.Unmarshal([]byte(do(alice, "GET", "/api/files/"+doc1.ID+"/access", "", 200)), &audience))
	if len(audience.Inherited) != 1 || !audience.Inherited[0].CanWrite || len(audience.Direct) != 0 || audience.Revision == "" {
		t.Fatal("inherited access missing")
	}
	if strings.Contains(do(bob, "GET", "/api/files/"+doc1.ID+"/access", "", 200), "audience_revision") {
		t.Fatal("audience disclosed to recipient")
	}
	reviewed := audience.Revision
	send := func(mode string, confirmed bool, version, generation string, status int) {
		t.Helper()
		body, e := json.Marshal(map[string]any{"audience_revision": reviewed, "mode": mode, "confirmed": confirmed, "request_id": rid, "generation": generation, "node_id": doc1.ID, "name": fileName, "version_id": version})
		check(e)
		do(alice, "POST", "/api/connections/messenger/chats/"+chat+"/files", string(body), status)
	}
	send("copy", false, *doc1.VersionID, page.Generation, 400)
	send("copy", true, *doc1.VersionID, "stale", 409)
	reviewed = "stale"
	send("link", true, *doc1.VersionID, page.Generation, 409)
	reviewed = audience.Revision
	send("link", true, *doc1.VersionID, page.Generation, 200)
	send("copy", true, *doc1.VersionID, page.Generation, 200)
	send("copy", true, *doc2.VersionID, page.Generation, 412)
	if copies.Load() != 1 || links.Load() != 1 {
		t.Fatal("unexpected transfers")
	}
	check(svc.SetGroupMembers(ctx, group.ID, nil))
	fetch("фонарь", 0)
	fetch("смета", 0)
	if strings.Contains(do(bob, "GET", "/api/favorites", "", 200), doc1.ID) {
		t.Fatal("revoked favorite")
	}
	for _, suffix := range []string{"", "/content", "/thumb?s=256"} {
		do(bob, "GET", "/api/files/"+doc1.ID+suffix, "", 404)
	}

	sub := s.Talk.Hub.Subscribe(recipient, "bob")
	defer s.Talk.Hub.Unsubscribe(sub)
	expectSignal := func() {
		t.Helper()
		select {
		case event := <-sub.C:
			if string(event) != "event: access_changed\ndata: {}\n\n" {
				t.Fatal("unexpected event", string(event))
			}
		case <-time.After(2 * time.Second):
			t.Fatal("missing access change")
		}
	}
	grant := func(user, group *int64, until time.Time, expected int) files.UserShare {
		t.Helper()
		body, e := json.Marshal(map[string]any{"node_id": doc1.ID, "user_id": user, "group_id": group, "can_write": true, "expires_at": until})
		check(e)
		data := do(alice, "POST", "/api/user-shares", string(body), expected)
		var result files.UserShare
		if expected == 201 {
			check(json.Unmarshal([]byte(data), &result))
			if result.ExpiresAt == nil || result.ExpiresAt.Sub(until).Abs() > time.Millisecond {
				t.Fatal("wrong expiry")
			}
			expectSignal()
		}
		return result
	}
	grant(&recipient, nil, time.Now().Add(-time.Minute), 400)
	deadline := time.Now().Add(time.Hour)
	finite := grant(&recipient, nil, deadline, 201)
	fetch("фонарь", 1)
	do(bob, "GET", "/api/files/"+doc1.ID+"/content", "", 200)
	_, e = d.Exec("UPDATE user_shares SET expires_at=now()-interval '1 minute' WHERE id=$1", finite.ID)
	check(e)
	fetch("смета", 0)
	fetch("фонарь", 0)
	for _, suffix := range []string{"", "/content", "/thumb?s=256"} {
		do(bob, "GET", "/api/files/"+doc1.ID+suffix, "", 404)
	}
	for _, path := range []string{"/api/shared-with-me", "/api/favorites"} {
		if strings.Contains(do(bob, "GET", path, "", 200), doc1.ID) {
			t.Fatal("expired grant in", path)
		}
	}
	second := grant(&recipient, nil, deadline, 201)
	if second.ID == finite.ID {
		t.Fatal("expired id reused")
	}
	do(alice, "DELETE", "/api/user-shares/"+finite.ID, "", 404)
	do(alice, "DELETE", "/api/user-shares/"+second.ID, "", 200)
	expectSignal()
	check(svc.SetGroupMembers(ctx, group.ID, []int64{2}))
	_, e = d.Exec("UPDATE user_shares SET expires_at=now()-interval '1 minute' WHERE group_id=$1", group.ID)
	check(e)
	team := grant(nil, &group.ID, deadline, 201)
	fetch("фонарь", 1)
	do(alice, "DELETE", "/api/user-shares/"+team.ID, "", 200)
	expectSignal()
	fetch("фонарь", 0)
	if delivered.Load() != doc {
		t.Fatal("independent attachment unavailable after revocation")
	}

	if os.Getenv("CB_BROWSER_TEST") == "1" {
		if _, e = svc.ShareWith(ctx, 1, doc1.ID, &recipient, nil, false); e != nil {
			t.Fatal(e)
		}
		s.Cfg.PublicURL = "http://127.0.0.1"
		var sidecar *Server
		if host := os.Getenv("CB_COMPAT_WEB"); host != "" {
			// Local split-server fixture. Keep the old UI and calls separate.
			hostFiles := http.FileServer(http.Dir(host))
			shared := &Server{DB: d, Auth: s.Auth, Files: svc, Web: s.Web, Talk: &talk.Service{DB: d, Hub: talk.NewHub()}, Cfg: s.Cfg, connectionsHTTP: other.Client()}
			sidecar = shared
			defer shared.Talk.Hub.Close()
			side := shared.SharingHandler(os.DirFS("../../web/compat"))
			primary := handler
			handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				p := r.URL.Path
				switch {
				case strings.HasPrefix(p, "/api/access/"), strings.HasPrefix(p, "/api/connections"),
					strings.HasPrefix(p, "/api/user-shares"), p == "/api/shared-with-me",
					strings.HasSuffix(p, "/access"), p == "/api/search" && r.URL.Query().Get("scope") == "shared",
					p == "/app.js", p == "/app.css", p == "/workspace.js", p == "/views.js", p == "/share.js", p == "/talk.js", p == "/connections.js":
					side.ServeHTTP(w, r)
				case p == "/api/duplicates/summary":
					writeJSON(w, 200, map[string]int{"count": 0})
				case !strings.HasPrefix(p, "/api/") && !strings.HasPrefix(p, "/s/"):
					hostFiles.ServeHTTP(w, r)
				default:
					primary.ServeHTTP(w, r)
				}
			})
		}
		server := httptest.NewServer(handler)
		defer server.Close()
		s.Cfg.PublicURL = server.URL
		if sidecar != nil {
			sidecar.Cfg.PublicURL = server.URL
		}
		cfg, e := json.Marshal(map[string]string{"base": server.URL, "alice": alice, "bob": bob, "id": doc1.ID})
		check(e)
		browser := exec.CommandContext(ctx, "node", "../../tools/test-share-clients.cjs")
		browser.Stdin = strings.NewReader(string(cfg))
		log, e := browser.CombinedOutput()
		t.Log(string(log))
		check(e)
		fetch("фонарь", 0)
		if delivered.Load() != doc {
			t.Fatal("copy lost after browser revocation")
		}
	}

	req, e := http.NewRequestWithContext(ctx, "GET", other.URL+"/fixture/received", nil)
	check(e)
	req.Header.Set("Authorization", "Bearer fixture-recipient")
	response, e := other.Client().Do(req)
	check(e)
	defer response.Body.Close()
	retained, e := io.ReadAll(response.Body)
	check(e)
	if response.StatusCode != 200 || string(retained) != doc {
		t.Fatal("delivered copy unavailable to recipient")
	}
	t.Log("PASS received bytes intact after revocation in isolated Messenger TLS fixture")
}
