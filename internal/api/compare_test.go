package api

import (
	"context"
	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRevisionComparison(t *testing.T) {
	database := isolatedAPIDatabase(t)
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
	const old = "33333333-3333-4333-8333-333333333333"
	text := "Terms\nFee 500"
	if e = store.Put(context.Background(), "testblob", strings.NewReader(text), int64(len(text))); e != nil {
		t.Fatal(e)
	}
	exec("INSERT INTO nodes(id,owner_id,name,is_dir,mime,size) VALUES($1,1,'test.txt',false,'text/plain',$2)", node, len(text))
	exec("INSERT INTO versions(id,node_id,owner_id,blob_key,size,sha256) VALUES($1,$2,1,'testblob',$3,'test')", version, node, len(text))
	exec("UPDATE nodes SET current_version_id=$1 WHERE id=$2", version, node)

	if e = store.Put(context.Background(), "previous", strings.NewReader("Terms\nFee 100"), 13); e != nil {
		t.Fatal(e)
	}
	exec("INSERT INTO versions(id,node_id,owner_id,blob_key,size,sha256) VALUES($1,$2,1,'previous',13,'previous')", old, node)
	request := func(uid int64, code int) {
		r := httptest.NewRequest("GET", "/api/files/"+node+"/compare?from="+old+"&to="+version, nil)
		r.SetPathValue("id", node)
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, &auth.User{ID: uid}))
		w := httptest.NewRecorder()
		s.compareVersions(w, r)
		if w.Code != code {
			t.Fatal(w.Code, w.Body.String())
		}
		if code == 200 && (!strings.Contains(w.Body.String(), "Fee 100") || !strings.Contains(w.Body.String(), "Fee 500") || strings.Contains(w.Body.String(), "Terms")) {
			t.Fatal(w.Body.String())
		}
	}
	request(1, 200)
	request(2, 404)
	exec("UPDATE nodes SET e2e=true WHERE id=$1", node)
	request(1, 422)
	exec("UPDATE nodes SET e2e=false WHERE id=$1", node)
	exec(`UPDATE ai_settings SET config='{"disable_comparison":true}' WHERE id=1`)
	request(1, 403)
}
