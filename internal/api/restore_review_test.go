package api

import (
	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestRestoreVersionPreservesNewEditsHTTP(t *testing.T) {
	db := isolatedAPIDatabase(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := db.Exec("INSERT INTO users(id,username,password_hash) VALUES (1,'owner','disabled')")
	must(err)
	st, err := storage.NewLocal(t.TempDir())
	must(err)
	s := &Server{DB: db, Auth: &auth.Service{DB: db}, Files: &files.Service{DB: db, St: st, TmpDir: t.TempDir(), MaxVersions: 10, MaxUpload: 1 << 20}, Web: os.DirFS("../../web/static")}
	s.Cfg.Secret = strings.Repeat("test", 16)
	s.Cfg.PublicURL = "https://cloudbox.test"
	ctx := t.Context()
	owner, err := s.Auth.CreateSession(ctx, 1, "test", "127.0.0.1", "password")
	must(err)
	handler := s.Handler()
	write := func(text string) *files.Node {
		n, err := s.Files.Write(ctx, 1, nil, "memo.txt", strings.NewReader(text))
		must(err)
		return n
	}
	original := write("first")
	reviewed := write("second")
	newer := write("third")
	restore := func(expected, version string, want int, text string) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/files/"+original.ID+"/versions/"+version+"/restore", nil)
		r.Header.Set("Authorization", "Bearer "+owner)
		r.Header.Set("If-Match", expected)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("status %d, want %d", w.Code, want)
		}
		blob, n, err := s.Files.Open(ctx, 1, original.ID, "")
		must(err)
		defer blob.Close()
		b, err := io.ReadAll(blob)
		must(err)
		if string(b) != text {
			t.Fatal("wrong content")
		}
		return *n.VersionID
	}
	if restore(*reviewed.VersionID, *original.VersionID, 412, "third") != *newer.VersionID {
		t.Fatal("stale request changed version")
	}
	restored := restore(*newer.VersionID, *original.VersionID, 200, "first")
	restore(restored, *newer.VersionID, 200, "third")
}
