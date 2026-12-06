package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"github.com/andrk774/cloudbox/internal/ai"
	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/db"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAISummaryAccessVersionReplay(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated TEST_DATABASE_URL required")
	}
	raw, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer raw.Close()
	if _, e = raw.Exec("DROP SCHEMA public CASCADE; CREATE SCHEMA public"); e != nil {
		t.Fatal(e)
	}
	database, e := db.Open(context.Background(), dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer database.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, e := database.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec("INSERT INTO users(id,username,password_hash) VALUES(1,'alice','disabled'),(2,'bob','disabled')")
	store, e := storage.NewLocal(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	s := &Server{DB: database, Files: &files.Service{DB: database, St: store, TmpDir: t.TempDir()}}
	s.Cfg.Secret = "test-secret"
	const node = "11111111-1111-4111-8111-111111111111"
	const version = "22222222-2222-4222-8222-222222222222"
	const share = "33333333-3333-4333-8333-333333333333"
	text := strings.Repeat("document ", 3000)
	if e = store.Put(context.Background(), "testblob", strings.NewReader(text), int64(len(text))); e != nil {
		t.Fatal(e)
	}
	exec("INSERT INTO nodes(id,owner_id,name,is_dir,mime,size) VALUES($1,1,'test.txt',false,'text/plain',$2)", node, len(text))
	exec("INSERT INTO versions(id,node_id,owner_id,blob_key,size,sha256) VALUES($1,$2,1,'testblob',$3,'test')", version, node, len(text))
	exec("UPDATE nodes SET current_version_id=$1 WHERE id=$2", version, node)
	calls := 0
	revoke := false
	providerFails := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer fixture-key" || r.Header.Get("Idempotency-Key") == "" {
			t.Error("bad gateway auth")
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		messages := body["messages"].([]any)
		if _, ok := messages[1].(map[string]any)["content"].(string); !ok {
			t.Error("text payload required")
		}
		if revoke {
			exec("DELETE FROM user_shares WHERE id=$1", share)
		}
		if providerFails {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"content":"Summary [1]"}}]}`))
	}))
	defer upstream.Close()
	t.Setenv("CB_AI_GATEWAY_URL", upstream.URL+"/v1")
	cfg := ai.DefaultSettings()
	cfg.Mode = "gateway"
	cfg.Enabled = true
	cfg.AllUsers = true
	key := "fixture-key"
	if e = s.aiService().Save(context.Background(), cfg, &key); e != nil {
		t.Fatal(e)
	}
	request := func(uid int64, id string) *httptest.ResponseRecorder {
		data, _ := json.Marshal(map[string]string{"request_id": id, "version_id": version})
		r := httptest.NewRequest("POST", "/api/files/"+node+"/ai/summary", bytes.NewReader(data))
		r.SetPathValue("id", node)
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, &auth.User{ID: uid}))
		w := httptest.NewRecorder()
		s.aiSummary(w, r)
		return w
	}
	if w := request(2, "request-user-two-1"); w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
	if calls != 0 {
		t.Fatal("unauthorized context sent")
	}
	exec("UPDATE nodes SET e2e=true WHERE id=$1", node)
	if w := request(1, "request-e2e-11111"); w.Code != 422 {
		t.Fatal(w.Code)
	}
	if calls != 0 {
		t.Fatal("E2E content sent")
	}
	exec("UPDATE nodes SET e2e=false WHERE id=$1", node)
	w := request(1, "request-owner-1111")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"partial":true`) || !strings.Contains(w.Body.String(), version) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = request(1, "request-owner-1111"); w.Code != 502 {
		t.Fatal("duplicate", w.Code)
	}
	if calls != 1 {
		t.Fatal("duplicate invoked provider")
	}
	exec("INSERT INTO user_shares(id,node_id,owner_id,user_id,can_write) VALUES($1,$2,1,2,false)", share, node)
	revoke = true
	if w = request(2, "request-revoked-11"); w.Code != 403 {
		t.Fatal("revoked result disclosed", w.Code, w.Body.String())
	}
	revoke = false
	if w = request(2, "request-revoked-22"); w.Code != 404 {
		t.Fatal("revoked access reused", w.Code)
	}
	providerFails = true
	if w = request(1, "request-error-1111"); w.Code != 502 {
		t.Fatal(w.Code)
	}
	before := calls
	if w = request(1, "request-error-1111"); w.Code != 502 {
		t.Fatal(w.Code)
	}
	if calls != before {
		t.Fatal("failed request retried")
	}
	cfg.MonthlyMicroUSD = cfg.RequestMicroUSD
	if e = s.aiService().Save(context.Background(), cfg, nil); e != nil {
		t.Fatal(e)
	}
	if w = request(1, "request-budget-11"); w.Code != 502 {
		t.Fatal(w.Code)
	}
	if calls != before {
		t.Fatal("budget exceeded")
	}
}
