package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/db"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
)

func TestVerifiedZipHTTPAndPinnedVersion(t *testing.T) {
	dsn := os.Getenv("CLOUDBOX_ARCHIVE_TEST_DB_URL")
	if dsn == "" {
		t.Skip("dedicated CLOUDBOX_ARCHIVE_TEST_DB_URL required")
	}
	parsed, parseErr := url.Parse(dsn)
	if parseErr != nil || parsed.Hostname() != "127.0.0.1" || !strings.HasPrefix(parsed.Path, "/cloudbox_archive_test_") {
		t.Fatal("requires loopback disposable database before applying migrations")
	}
	database, err := db.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var name string
	if err := database.QueryRow("SELECT current_database()").Scan(&name); err != nil || !strings.HasPrefix(name, "cloudbox_archive_test_") {
		t.Fatal("requires disposable cloudbox_archive_test_ database")
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("TRUNCATE users CASCADE")
	exec("INSERT INTO users(id,username,password_hash) VALUES(1,'alice','disabled'),(2,'bob','disabled')")
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: database, Files: &files.Service{DB: database, St: store, TmpDir: t.TempDir()}}
	const root = "11111111-1111-4111-8111-111111111111"
	const child = "22222222-2222-4222-8222-222222222222"
	const version = "33333333-3333-4333-8333-333333333333"
	const oldVersion = "44444444-4444-4444-8444-444444444444"
	const share = "55555555-5555-4555-8555-555555555555"
	text := "verified archive content"
	hash := sha256.Sum256([]byte(text))
	checksum := hex.EncodeToString(hash[:])
	if err := store.Put(context.Background(), "blob", strings.NewReader(text), int64(len(text))); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO nodes(id,owner_id,name,is_dir) VALUES($1,1,'bundle',true)", root)
	exec("INSERT INTO nodes(id,owner_id,parent_id,name,is_dir,mime,size) VALUES($1,1,$2,'note.txt',false,'text/plain',$3)", child, root, len(text))
	exec("INSERT INTO versions(id,node_id,owner_id,blob_key,size,sha256) VALUES($1,$2,1,'blob',$3,$4)", version, child, len(text), checksum)
	exec("UPDATE nodes SET current_version_id=$1 WHERE id=$2", version, child)
	request := func(user int64) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/files/"+root+"/zip", nil)
		r.SetPathValue("id", root)
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, &auth.User{ID: user}))
		w := httptest.NewRecorder()
		s.zip(w, r)
		return w
	}
	verify := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		sum := sha256.Sum256(w.Body.Bytes())
		if w.Header().Get("X-Checksum-SHA256") != hex.EncodeToString(sum[:]) || w.Header().Get("X-CloudBox-Archive-Complete") != "true" {
			t.Fatal("missing verification headers")
		}
		z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
		if err != nil {
			t.Fatal(err)
		}
		found, report := false, false
		for _, f := range z.File {
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(r)
			r.Close()
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(f.Name, "note.txt") {
				found = true
				if string(b) != text {
					t.Fatal("wrong bytes")
				}
			}
			if strings.HasPrefix(f.Name, "__cloudbox_export_report") {
				report = bytes.Contains(b, []byte(`"complete":true`))
			}
		}
		if !found || !report {
			t.Fatal("missing file or completeness report")
		}
	}
	verify(request(1))
	if w := request(2); w.Code == 200 {
		t.Fatal("outsider received archive")
	}
	exec("INSERT INTO user_shares(id,node_id,owner_id,user_id,can_write) VALUES($1,$2,1,2,false)", share, root)
	verify(request(2))
	for _, mutation := range []string{
		"UPDATE versions SET blob_key='missing' WHERE id='" + version + "'",
		"UPDATE versions SET blob_key='blob',sha256='" + strings.Repeat("0", 64) + "' WHERE id='" + version + "'",
		"UPDATE nodes SET e2e=true WHERE id='" + child + "'",
	} {
		exec(mutation)
		w := request(1)
		if w.Code != 409 || w.Header().Get("X-CloudBox-Archive-Complete") != "" || !strings.Contains(w.Body.String(), `"errors"`) {
			t.Fatal("incomplete ZIP looked successful", w.Code, w.Body.String())
		}
	}
	exec("UPDATE nodes SET e2e=false WHERE id=$1", child)
	exec("UPDATE versions SET sha256=$1 WHERE id=$2", checksum, version)
	oldText := "old"
	oldHash := sha256.Sum256([]byte(oldText))
	oldChecksum := hex.EncodeToString(oldHash[:])
	if err := store.Put(context.Background(), "oldblob", strings.NewReader(oldText), 3); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO versions(id,node_id,owner_id,blob_key,size,sha256) VALUES($1,$2,1,'oldblob',3,$3)", oldVersion, child, oldChecksum)
	reader, node, err := s.Files.Open(context.Background(), 1, child, oldVersion)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if node.Size != 3 || node.SHA256 != oldChecksum || node.VersionID == nil || *node.VersionID != oldVersion {
		t.Fatal("pinned version metadata used current version")
	}
	entries, err := os.ReadDir(s.Files.TmpDir)
	if err != nil || len(entries) != 0 {
		t.Fatal("ZIP temp files leaked", entries, err)
	}
}
