package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/files"
)

func TestAssistantDocumentProtection(t *testing.T) {
	db := isolatedAPIDatabase(t)
	s := &Server{DB: db, Files: &files.Service{DB: db}}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	node, version := files.NewID(), files.NewID()
	exec("INSERT INTO users(id,username,password_hash) VALUES(1,'owner','disabled'),(2,'viewer','disabled')")
	exec("INSERT INTO nodes(id,owner_id,name,is_dir,mime,size) VALUES($1,1,'fixture.txt',false,'text/plain',30)", node)
	exec("INSERT INTO versions(id,node_id,owner_id,blob_key,size,sha256) VALUES($1,$2,1,'fixture',30,'test')", version, node)
	exec("UPDATE nodes SET current_version_id=$1 WHERE id=$2", version, node)
	exec("INSERT INTO node_text(node_id,version_id,content,tsv) VALUES($1,$2,'test text',to_tsvector('russian','test text'))", node, version)
	exec("INSERT INTO user_shares(id,node_id,owner_id,user_id,can_write) VALUES($1,$2,1,2,true)", files.NewID(), node)
	var calls atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 2 {
			if _, err := db.Exec("UPDATE nodes SET owner_id=2 WHERE id=$1", node); err != nil {
				t.Error(err)
			}
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"fixture response"}}]}`)
	}))
	defer upstream.Close()
	orig := http.DefaultTransport
	http.DefaultTransport = upstream.Client().Transport
	defer func() { http.DefaultTransport = orig }()
	t.Setenv("CB_AI_ENABLED", "true")
	t.Setenv("CB_AI_API_KEY", "test")
	t.Setenv("CB_AI_API_KEY_FILE", "")
	t.Setenv("CB_AI_PROXY_FILE", "")
	t.Setenv("CB_AI_MODEL", "fixture")
	t.Setenv("CB_AI_BASE_URL", upstream.URL)
	send := func(uid int64, versionID string, consent bool, want int) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"question": "Test?", "version_id": versionID, "consent": consent})
		req := httptest.NewRequest("POST", "/api/files/"+node+"/assistant", bytes.NewReader(data))
		req.SetPathValue("id", node)
		w := httptest.NewRecorder()
		s.documentAssistant(w, req.WithContext(context.WithValue(req.Context(), ctxKey{}, &auth.User{ID: uid})))
		if w.Code != want || want != 200 && bytes.Contains(w.Body.Bytes(), []byte("fixture response")) {
			t.Fatalf("want %d got %d", want, w.Code)
		}
	}
	send(2, version, true, 403)
	send(1, version, false, 422)
	send(1, node, true, 409)
	send(1, "", true, 409)
	exec("UPDATE nodes SET e2e=true WHERE id=$1", node)
	send(1, version, true, 422)
	exec("UPDATE nodes SET e2e=false WHERE id=$1", node)
	if calls.Load() != 0 {
		t.Fatal("invalid request reached provider")
	}
	send(1, version, true, 200)
	send(1, version, true, 409)
	if calls.Load() != 2 {
		t.Fatal("incorrect number of calls")
	}
}
