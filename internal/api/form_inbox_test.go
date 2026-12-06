package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"github.com/andrk774/cloudbox/internal/db"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
	"io"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestFormInboxIntegrityPermissionsReplay(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated TEST_DATABASE_URL required")
	}
	// This destructive fixture is intentionally restricted to a named local test database.
	if !strings.Contains(dsn, "127.0.0.1:") || !strings.Contains(dsn, "/mango_workflow_cloud_test?") {
		t.Fatal("dedicated loopback database required")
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
	_, e = database.Exec("INSERT INTO users(id,username,password_hash) VALUES(1,'forms','disabled'),(2,'stranger','disabled')")
	if e != nil {
		t.Fatal(e)
	}
	storage, e := storage.NewLocal(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	s := &Server{DB: database, Files: &files.Service{DB: database, St: storage, TmpDir: t.TempDir(), MaxUpload: 4 << 20}}
	root, e := s.Files.Mkdir(t.Context(), 1, nil, "Forms")
	if e != nil {
		t.Fatal(e)
	}
	key := strings.Repeat("f", 32)
	t.Setenv("CB_FORMS_KEY", key)
	t.Setenv("CB_FORMS_OWNER_ID", "1")
	t.Setenv("CB_FORMS_FOLDER_ID", root.ID)
	payload := formUpload{SubmissionID: "11111111-1111-4111-8111-111111111111", Files: []formFile{{Name: "brief.txt", Data: []byte("permission-scoped workflow fixture")}}}
	request := func(auth string, v formUpload, want int) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(v)
		r := httptest.NewRequest("POST", "/api/automation/submissions", bytes.NewReader(body))
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		s.formInbox(w, r)
		if w.Code != want {
			t.Fatalf("status %d want %d: %s", w.Code, want, w.Body.String())
		}
		return w
	}
	request("", payload, 403)
	first := request("Bearer "+key, payload, 201)
	second := request("Bearer "+key, payload, 200)
	var replay formReceipt
	var original formReceipt
	if json.Unmarshal(first.Body.Bytes(), &original) != nil || json.Unmarshal(second.Body.Bytes(), &replay) != nil || !reflect.DeepEqual(original, replay) {
		t.Fatal("receipt changed on replay")
	}
	var receipt formReceipt
	if e = json.Unmarshal(first.Body.Bytes(), &receipt); e != nil {
		t.Fatal(e)
	}
	id := receipt.Files[0]["id"]
	blob, _, e := s.Files.Open(t.Context(), 1, id, "")
	if e != nil {
		t.Fatal(e)
	}
	defer blob.Close()
	actual, e := io.ReadAll(blob)
	if e != nil || !bytes.Equal(actual, payload.Files[0].Data) {
		t.Fatal("file bytes changed", e)
	}
	if _, _, e = s.Files.Open(t.Context(), 2, id, ""); e == nil {
		t.Fatal("stranger read private file")
	}
	var versions int
	database.QueryRow("SELECT count(*) FROM versions WHERE node_id=$1", id).Scan(&versions)
	if versions != 1 {
		t.Fatal("replay created extra versions", versions)
	}
	if _, e = database.Exec("UPDATE nodes SET deleted_at=now() WHERE id=$1", id); e != nil {
		t.Fatal(e)
	}
	request("Bearer "+key, payload, 409)
	if _, e = database.Exec("UPDATE nodes SET deleted_at=NULL WHERE id=$1", id); e != nil {
		t.Fatal(e)
	}
	payload.Files[0].Data = []byte("changed")
	request("Bearer "+key, payload, 409)
	payload.SubmissionID = "22222222-2222-4222-8222-222222222222"
	payload.Files[0].Name = "../escape"
	request("Bearer "+key, payload, 422)
	t.Setenv("CB_FORMS_OWNER_ID", "2")
	request("Bearer "+key, payload, 409)
}
