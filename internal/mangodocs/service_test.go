package mangodocs

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	cloudDB "github.com/andrk774/cloudbox/internal/db"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
	"github.com/lib/pq"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

type testEngine struct {
	data      []byte
	operation string
}

func (e *testEngine) VerifyDownload(*http.Request, string) error { return nil }

func (e *testEngine) Sign(map[string]any) (string, error) { return "test", nil }
func (e *testEngine) VerifyCallback(_ *http.Request, body []byte) (map[string]any, error) {
	var payload map[string]any
	err := json.Unmarshal(body, &payload)
	return payload, err
}
func (e *testEngine) Command(_ context.Context, _, _, op string) error { e.operation = op; return nil }
func (e *testEngine) FetchResult(context.Context, string, string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(e.data)), nil
}
func (e *testEngine) Healthy(context.Context) bool { return true }

func TestLifecyclePostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	base, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	schema := "docs_test_" + randomID()
	if _, e = base.Exec(`CREATE SCHEMA ` + pq.QuoteIdentifier(schema)); e != nil {
		t.Fatal(e)
	}
	defer base.Exec(`DROP SCHEMA ` + pq.QuoteIdentifier(schema) + ` CASCADE`)
	u, _ := url.Parse(dsn)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	d, e := cloudDB.Open(context.Background(), u.String())
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	var uid int64
	if e = d.QueryRow(`INSERT INTO users(username,password_hash) VALUES('testowner','disabled') RETURNING id`).Scan(&uid); e != nil {
		t.Fatal(e)
	}
	st, e := storage.NewLocal(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	fs := &files.Service{DB: d, St: st, TmpDir: t.TempDir(), MaxVersions: 20, MaxUpload: MaxDocumentBytes, Loc: time.UTC}
	data, _ := Template("docx")
	engine := &testEngine{data: data}
	svc := &Service{DB: d, Storage: fs, Engine: engine, InternalURL: "http://engine", CallbackBaseURL: "http://backend", PublicURL: "http://localhost", Identity: func(*http.Request) (Identity, bool) { return Identity{ID: uid, Name: "testowner"}, true }}
	mux := http.NewServeMux()
	svc.Routes(mux)
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	created := call("POST", "/api/docs/create", map[string]string{"name": "case", "type": "docx"})
	if created.Code != 201 {
		t.Fatal(created.Code, created.Body.String())
	}
	var n files.Node
	json.Unmarshal(created.Body.Bytes(), &n)
	original := *n.VersionID
	duplicate := call("POST", "/api/docs/create", map[string]string{"name": "case", "type": "docx"})
	if duplicate.Code != 409 {
		t.Fatal("duplicate creation overwrote file")
	}
	opened := call("POST", "/api/docs/editor/"+n.ID, nil)
	if opened.Code != 200 {
		t.Fatal(opened.Code, opened.Body.String())
	}
	var openedData struct {
		Session string `json:"session_id"`
		Config  struct {
			Document struct {
				Key string `json:"key"`
			} `json:"document"`
		} `json:"config"`
	}
	json.Unmarshal(opened.Body.Bytes(), &openedData)
	sid, key := openedData.Session, openedData.Config.Document.Key
	save := call("POST", "/api/docs/sessions/"+sid+"/save", nil)
	if save.Code != 202 {
		t.Fatal(save.Body.String())
	}
	op := engine.operation
	if op == "" {
		t.Fatal("no save operation")
	}
	callback := func(status int, op string) *httptest.ResponseRecorder {
		return call("POST", "/docs/callback/"+key, map[string]any{"key": key, "status": status, "userdata": op, "url": "http://engine/result"})
	}
	assertOK := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if !strings.Contains(w.Body.String(), `"error":0`) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	assertOK(callback(6, op))
	g, e := svc.gen(context.Background(), key)
	if e != nil || g.Version == original || g.State != "saved" {
		t.Fatalf("not durably saved: %+v %v", g, e)
	}
	saved := g.Version
	assertOK(callback(6, op))
	g, _ = svc.gen(context.Background(), key)
	if g.Version != saved {
		t.Fatal("duplicate callback created a revision")
	}
	if w := callback(6, "stale-operation"); !strings.Contains(w.Body.String(), `"error":1`) {
		t.Fatal("stale operation accepted")
	}
	// Moving the file must not redirect the editor into recreating its old name.
	if _, e = fs.Move(context.Background(), uid, n.ID, nil, "renamed.docx"); e != nil {
		t.Fatal(e)
	}
	assertOK(callback(2, ""))
	g, _ = svc.gen(context.Background(), key)
	if !g.Closed {
		t.Fatal("final save did not close generation")
	}
	current := g.Version
	if w := callback(6, randomID()); !strings.Contains(w.Body.String(), `"error":1`) {
		t.Fatal("late callback accepted")
	}
	got, e := fs.Get(context.Background(), uid, n.ID)
	if e != nil || got.Name != "renamed.docx" || *got.VersionID != current {
		t.Fatal("identity/revision lost", e)
	}
	if w := call("GET", "/api/docs/sessions/"+sid, nil); w.Code != 403 {
		t.Fatal("closed session still authorized")
	}
	reopened := call("POST", "/api/docs/editor/"+n.ID, nil)
	if reopened.Code != 200 {
		t.Fatal("cannot reopen", reopened.Body.String())
	}
	var second map[string]any
	json.Unmarshal(reopened.Body.Bytes(), &second)
	if second["session_id"] == sid {
		t.Fatal("reused closed session")
	}
	versions, e := fs.Versions(context.Background(), uid, n.ID)
	if e != nil || len(versions) != 3 {
		t.Fatal(fmt.Sprintf("expected original + checkpoint + final, got %d: %v", len(versions), e))
	}
}
