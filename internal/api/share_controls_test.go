package api

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/files"
)

func TestShareControlsHTTP(t *testing.T) {
	db := isolatedAPIDatabase(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := db.Exec("INSERT INTO users(id,username,password_hash) VALUES (1,'tester','disabled'),(2,'viewer','disabled')")
	must(err)
	s := &Server{DB: db, Auth: &auth.Service{DB: db}, Files: &files.Service{DB: db}, Web: os.DirFS("../../web/static")}
	s.Cfg.Secret = strings.Repeat("test", 16)
	s.Cfg.PublicURL = "https://cloudbox.test"
	ctx := t.Context()
	owner, err := s.Auth.CreateSession(ctx, 1, "test", "127.0.0.1", "password")
	must(err)
	other, err := s.Auth.CreateSession(ctx, 2, "test", "127.0.0.1", "password")
	must(err)
	handler := s.Handler()
	call := func(auth, method, path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("wanted %d, got %d", want, w.Code)
		}
		return w.Body.String()
	}
	root, err := s.Files.Mkdir(ctx, 1, nil, "project")
	must(err)
	sh, err := s.Files.CreateShare(ctx, 1, root.ID, "", nil, false)
	must(err)
	prefix := "/api/shares/" + sh.ID
	folder := "/api/shares/" + root.ID
	var preview files.LinkReview
	getReview := func() {
		text := call(owner, "GET", folder+"/review", "", 200)
		if strings.Contains(text, sh.Token) {
			t.Fatal("review disclosed a token")
		}
		must(json.Unmarshal([]byte(text), &preview))
		if preview.Count != 1 || len(preview.Version) != 64 {
			t.Fatal("missing review")
		}
	}
	getReview()
	destination, err := s.Files.Mkdir(ctx, 1, nil, "destination")
	must(err)
	move := `{"parent":"` + destination.ID + `"}`
	call(other, "POST", folder+"/move-review", move, 404)
	var recipients files.MoveAudience
	must(json.Unmarshal([]byte(call(owner, "POST", folder+"/move-review", move, 200)), &recipients))
	if recipients.NewLinks != 0 || recipients.NewRecipients != 0 {
		t.Fatal("unexpected recipients in an empty folder")
	}
	body := `{"token":"` + sh.Token + `"}`
	call("", "GET", folder+"/review", "", 401)
	call(other, "GET", folder+"/review", "", 404)
	call("", "POST", prefix+"/rotate", body, 401)
	call(other, "POST", prefix+"/rotate", body, 404)
	call(owner, "POST", prefix+"/rotate", body+"{}", 400)
	call(owner, "POST", prefix+"/shorten", body, 400)
	until := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	call(owner, "POST", prefix+"/shorten", `{"token":"`+sh.Token+`","expires_at":"`+until+`"}`, 200)
	call(owner, "POST", prefix+"/rotate", body, 200)
	call(owner, "GET", "/api/public/"+sh.Token, "", 404)
	call(owner, "POST", folder+"/revoke-tree", `{"version":"`+preview.Version+`"}`, 409)
	getReview()
	call(owner, "POST", folder+"/revoke-tree", `{"version":"`+preview.Version+`"}`, 200)
	call(owner, "POST", folder+"/revoke-tree", `{"version":"`+preview.Version+`"}`, 409)
}

func TestShareControlsLogPrivacy(t *testing.T) {
	for _, p := range []string{"/s/demo-secret", "/api/public/demo-secret/content", "/api/public/demo-secret/thumb"} {
		if strings.Contains(requestLogPath(p), "demo-secret") {
			t.Fatal("guest URL in HTTP log")
		}
	}
	if requestLogPath("/api/shares") != "/api/shares" {
		t.Fatal("unrelated route changed")
	}
}
