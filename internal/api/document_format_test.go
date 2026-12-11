package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/docformat"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/mangodocs"
	"github.com/andrk774/cloudbox/internal/storage"
)

func TestDocumentFormatCopyAndAccess(t *testing.T) {
	database := isolatedAPIDatabase(t)
	var e error
	if _, e = database.Exec("INSERT INTO users(id,username,password_hash) VALUES(1,'owner','disabled'),(2,'other','disabled')"); e != nil {
		t.Fatal(e)
	}
	st, e := storage.NewLocal(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	s := &Server{DB: database, Files: &files.Service{DB: database, St: st, TmpDir: t.TempDir(), MaxUpload: 32 << 20, MaxVersions: 10, Loc: time.UTC}}
	original, e := mangodocs.Template("docx")
	if e != nil {
		t.Fatal(e)
	}
	n, e := s.Files.Write(t.Context(), 1, nil, "source.docx", bytes.NewReader(original))
	if e != nil {
		t.Fatal(e)
	}
	v := map[string]any{"version": *n.VersionID, "name": "formatted.docx", "profile": docformat.Profile{Font: "Arial", Size: 12, Line: 1.5, Left: 20, Right: 20, Top: 20, Bottom: 20, Indent: 10, Align: "both"}}
	request := func(uid int64, want int) map[string]json.RawMessage {
		t.Helper()
		b, _ := json.Marshal(v)
		r := httptest.NewRequest("POST", "/", bytes.NewReader(b))
		r.SetPathValue("id", n.ID)
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, &auth.User{ID: uid, Username: "test"}))
		w := httptest.NewRecorder()
		s.documentFormat(w, r)
		if w.Code != want {
			t.Fatalf("got %d want %d: %s", w.Code, want, w.Body.String())
		}
		var result map[string]json.RawMessage
		_ = json.Unmarshal(w.Body.Bytes(), &result)
		return result
	}
	request(2, 404)
	result := request(1, 201)
	var copy files.Node
	if e = json.Unmarshal(result["file"], &copy); e != nil {
		t.Fatal(e)
	}
	if copy.ID == n.ID || copy.Name != "formatted.docx" {
		t.Fatal(copy)
	}
	request(1, 409)
	blob, now, e := s.Files.Open(t.Context(), 1, n.ID, "")
	if e != nil {
		t.Fatal(e)
	}
	data, e := io.ReadAll(blob)
	blob.Close()
	if e != nil || !bytes.Equal(data, original) || *now.VersionID != *n.VersionID {
		t.Fatal("source changed")
	}
	v["version"] = "11111111-1111-4111-8111-111111111111"
	v["name"] = "stale.docx"
	request(1, 409)
}
