package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/files"
)

func TestDuplicateReport(t *testing.T) {
	db := isolatedAPIDatabase(t)
	s := &Server{DB: db}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO users(id,username,password_hash) VALUES(1,'alice','disabled'),(2,'bob','disabled')")
	add := func(uid int, name string) {
		n, v := files.NewID(), files.NewID()
		exec("INSERT INTO nodes(id,owner_id,name,is_dir,size) VALUES($1,$2,$3,false,11)", n, uid, name)
		exec("INSERT INTO versions(id,node_id,owner_id,blob_key,size,sha256) VALUES($1,$2,$3,$5,11,$4)", v, n, uid, strings.Repeat("a", 64), v)
		exec("UPDATE nodes SET current_version_id=$1 WHERE id=$2", v, n)
	}
	request := func(offset string, code, count int, more bool) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/duplicates?offset="+offset, nil)
		w := httptest.NewRecorder()
		s.duplicates(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, &auth.User{ID: 1})))
		if w.Code != code {
			t.Fatal(w.Code, w.Body.String())
		}
		if code != 200 {
			return
		}
		var result struct {
			Items []duplicateFile
			More  bool
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || len(result.Items) != count || result.More != more || strings.Contains(w.Body.String(), "hidden") || strings.Contains(w.Body.String(), strings.Repeat("a", 64)) {
			t.Fatal(w.Body.String())
		}
	}
	add(1, "first")
	add(2, "hidden-other")
	add(1, "hidden-secret")
	add(1, "hidden-trash")
	exec("UPDATE nodes SET e2e=true WHERE name='hidden-secret'")
	exec("UPDATE nodes SET deleted_at=now() WHERE name='hidden-trash'")
	request("", 200, 0, false)
	add(1, "second")
	request("", 200, 2, false)
	for i := 0; i < 99; i++ {
		add(1, files.NewID())
	}
	request("0", 200, 100, true)
	request("100", 200, 1, false)
	request("-1", 400, 0, false)
	exec(`UPDATE ai_settings SET config='{"disable_duplicates":true}' WHERE id=1`)
	request("", 403, 0, false)
}
