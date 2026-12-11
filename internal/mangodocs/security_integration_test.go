package mangodocs

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	cloudDB "github.com/andrk774/cloudbox/internal/db"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
	"github.com/lib/pq"
)

// These tests use a fresh, randomly named schema in a disposable PostgreSQL
// database. They exercise the real ACL, file-version and receipt transactions;
// the engine double only stands in for an already-authenticated office callback.
type docsSecurityFixture struct {
	t                               *testing.T
	db                              *sql.DB
	fs                              *files.Service
	svc                             *Service
	engine                          *testEngine
	mux                             *http.ServeMux
	owner, editor, viewer, stranger int64
}

type docsSecuritySession struct {
	Session string `json:"session_id"`
	Config  struct {
		Document struct {
			Key         string `json:"key"`
			Permissions struct {
				Edit bool `json:"edit"`
			} `json:"permissions"`
		} `json:"document"`
	} `json:"config"`
}

func newDocsSecurityFixture(t *testing.T) *docsSecurityFixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL via TEST_DATABASE_URL")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("TEST_DATABASE_URL must be a PostgreSQL URL")
	}
	base, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "docs_security_" + randomID()
	if _, err = base.Exec(`CREATE SCHEMA ` + pq.QuoteIdentifier(schema)); err != nil {
		base.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := base.ExecContext(ctx, `DROP SCHEMA `+pq.QuoteIdentifier(schema)+` CASCADE`); err != nil {
			t.Errorf("schema cleanup: %v", err)
		}
		base.Close()
	})
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := cloudDB.Open(context.Background(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &docsSecurityFixture{t: t, db: db}
	for name, id := range map[string]*int64{"owner": &f.owner, "editor": &f.editor, "viewer": &f.viewer, "stranger": &f.stranger} {
		if err = db.QueryRow(`INSERT INTO users(username,password_hash) VALUES($1,'disabled-test-only') RETURNING id`, name).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	st, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.fs = &files.Service{DB: db, St: st, TmpDir: t.TempDir(), MaxVersions: 20, MaxUpload: MaxDocumentBytes, Loc: time.UTC}
	data, err := Template("docx")
	if err != nil {
		t.Fatal(err)
	}
	f.engine = &testEngine{data: data}
	f.svc = &Service{DB: db, Storage: f.fs, Engine: f.engine, InternalURL: "http://engine", CallbackBaseURL: "http://backend", PublicURL: "http://localhost", Identity: func(r *http.Request) (Identity, bool) {
		id, err := strconv.ParseInt(r.Header.Get("X-Test-User"), 10, 64)
		return Identity{ID: id, Name: fmt.Sprintf("test-%d", id)}, err == nil && id > 0
	}}
	f.mux = http.NewServeMux()
	f.svc.Routes(f.mux)
	return f
}

func (f *docsSecurityFixture) call(uid int64, method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		f.t.Fatal(err)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	if uid > 0 {
		r.Header.Set("X-Test-User", strconv.FormatInt(uid, 10))
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w
}

func (f *docsSecurityFixture) create() *files.Node {
	f.t.Helper()
	w := f.call(f.owner, "POST", "/api/docs/create", map[string]string{"name": "security-case", "type": "docx"})
	if w.Code != http.StatusCreated {
		f.t.Fatalf("create status=%d body=%s", w.Code, w.Body)
	}
	var n files.Node
	if err := json.Unmarshal(w.Body.Bytes(), &n); err != nil {
		f.t.Fatal(err)
	}
	return &n
}

func (f *docsSecurityFixture) open(uid int64, id string) docsSecuritySession {
	f.t.Helper()
	w := f.call(uid, "POST", "/api/docs/editor/"+id, nil)
	if w.Code != http.StatusOK {
		f.t.Fatalf("open user=%d status=%d body=%s", uid, w.Code, w.Body)
	}
	var s docsSecuritySession
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		f.t.Fatal(err)
	}
	if s.Session == "" || s.Config.Document.Key == "" {
		f.t.Fatal("editor omitted session/key")
	}
	return s
}

func (f *docsSecurityFixture) grant(id string, uid int64, writable bool) *files.UserShare {
	f.t.Helper()
	sh, err := f.fs.ShareWith(context.Background(), f.owner, id, &uid, nil, writable)
	if err != nil {
		f.t.Fatal(err)
	}
	return sh
}

func (f *docsSecurityFixture) save(uid int64, s docsSecuritySession) string {
	f.t.Helper()
	w := f.call(uid, "POST", "/api/docs/sessions/"+s.Session+"/save", nil)
	if w.Code != http.StatusAccepted {
		f.t.Fatalf("save user=%d status=%d body=%s", uid, w.Code, w.Body)
	}
	if f.engine.operation == "" {
		f.t.Fatal("save command omitted operation")
	}
	return f.engine.operation
}

func (f *docsSecurityFixture) callback(key string, status int, operation string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.call(0, "POST", "/docs/callback/"+key, map[string]any{"key": key, "status": status, "userdata": operation, "url": "http://engine/cache/files/data/" + key + "_42/output.docx/output.docx"})
}

func docsAssertCallback(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	var result struct {
		Error *int `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != http.StatusOK || result.Error == nil || *result.Error != want {
		t.Fatalf("callback status=%d body=%s want error=%d", w.Code, w.Body, want)
	}
}

func (f *docsSecurityFixture) current(id string) (string, int) {
	f.t.Helper()
	n, err := f.fs.Get(context.Background(), f.owner, id)
	if err != nil || n.VersionID == nil {
		f.t.Fatalf("current version: %v", err)
	}
	vv, err := f.fs.Versions(context.Background(), f.owner, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return *n.VersionID, len(vv)
}

func (f *docsSecurityFixture) receiptCount(key string) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(`SELECT count(*) FROM docs_receipts WHERE generation=$1`, key).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestDocsSecurityRevokedSaveActorPostgres(t *testing.T) {
	for _, revoke := range []string{"remove-share", "downgrade-to-view"} {
		t.Run(revoke, func(t *testing.T) {
			f := newDocsSecurityFixture(t)
			n := f.create()
			sh := f.grant(n.ID, f.editor, true)
			ownerSession := f.open(f.owner, n.ID)
			editorSession := f.open(f.editor, n.ID)
			if editorSession.Config.Document.Key != ownerSession.Config.Document.Key {
				t.Fatal("collaborators received different generations")
			}
			key := editorSession.Config.Document.Key
			op := f.save(f.editor, editorSession)
			g, err := f.svc.gen(context.Background(), key)
			if err != nil || g.Actor != f.editor {
				t.Fatalf("initiator not persisted: %+v %v", g, err)
			}
			before, count := f.current(n.ID)
			if revoke == "remove-share" {
				err = f.fs.DeleteUserShare(context.Background(), sh.ID)
			} else {
				err = f.fs.UpdateUserShare(context.Background(), sh.ID, false)
			}
			if err != nil {
				t.Fatal(err)
			}
			// The owner remains authorized, but must never substitute for the
			// editor whose force-save authorization was revoked after dispatch.
			if w := f.call(f.owner, "GET", "/api/docs/sessions/"+ownerSession.Session, nil); w.Code != http.StatusOK {
				t.Fatal("owner fixture unexpectedly lost access")
			}
			docsAssertCallback(t, f.callback(key, 6, op), 1)
			after, afterCount := f.current(n.ID)
			if before != after || count != afterCount || f.receiptCount(key) != 0 {
				t.Fatal("revoked actor's callback mutated document or receipt")
			}
			if w := f.call(f.editor, "POST", "/api/docs/sessions/"+editorSession.Session+"/save", nil); w.Code != http.StatusForbidden {
				t.Fatalf("revoked editor can save: %d", w.Code)
			}
		})
	}
}

func TestDocsSecurityReadOnlySessionPostgres(t *testing.T) {
	f := newDocsSecurityFixture(t)
	n := f.create()
	f.grant(n.ID, f.viewer, false)
	s := f.open(f.viewer, n.ID)
	if s.Config.Document.Permissions.Edit {
		t.Fatal("read-only grant received edit configuration")
	}
	before, count := f.current(n.ID)
	w := f.call(f.viewer, "POST", "/api/docs/sessions/"+s.Session+"/save", nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only save status=%d body=%s", w.Code, w.Body)
	}
	if f.engine.operation != "" {
		t.Fatal("read-only save reached engine")
	}
	g, err := f.svc.gen(context.Background(), s.Config.Document.Key)
	if err != nil || g.Pending != "" || g.Actor != 0 {
		t.Fatalf("read-only save changed pending state: %+v %v", g, err)
	}
	// Even a correctly authenticated engine cannot turn a view-only room into
	// a write permission when sending a final-save callback.
	docsAssertCallback(t, f.callback(s.Config.Document.Key, 2, ""), 1)
	after, afterCount := f.current(n.ID)
	if before != after || count != afterCount || f.receiptCount(s.Config.Document.Key) != 0 {
		t.Fatal("read-only callback wrote a version")
	}
}

func TestDocsSecurityLateGenerationCallbackPostgres(t *testing.T) {
	f := newDocsSecurityFixture(t)
	n := f.create()
	old := f.open(f.owner, n.ID)
	oldKey := old.Config.Document.Key
	oldOp := f.save(f.owner, old)
	docsAssertCallback(t, f.callback(oldKey, 6, oldOp), 0)
	docsAssertCallback(t, f.callback(oldKey, 2, ""), 0)
	newSession := f.open(f.owner, n.ID)
	newKey := newSession.Config.Document.Key
	if newKey == oldKey {
		t.Fatal("closed generation reused document key")
	}
	newOp := f.save(f.owner, newSession)
	before, count := f.current(n.ID)
	// A repeated acknowledged operation may return success, but cannot alter
	// any version or the new generation's pending operation.
	docsAssertCallback(t, f.callback(oldKey, 6, oldOp), 0)
	docsAssertCallback(t, f.callback(oldKey, 2, ""), 0)
	docsAssertCallback(t, f.callback(oldKey, 6, "unknown-late-operation"), 1)
	after, afterCount := f.current(n.ID)
	g, err := f.svc.gen(context.Background(), newKey)
	if err != nil || before != after || count != afterCount || g.Pending != newOp || g.Closed {
		t.Fatalf("late callback altered current generation: %+v %v", g, err)
	}
	if f.receiptCount(oldKey) != 2 || f.receiptCount(newKey) != 0 {
		t.Fatal("late callback changed receipt history")
	}
	docsAssertCallback(t, f.callback(newKey, 6, newOp), 0)
	newVersion, newCount := f.current(n.ID)
	if newVersion == before || newCount != count+1 {
		t.Fatal("new generation could not save after stale callbacks")
	}
}

func TestDocsSecurityProxyAuthorizationPostgres(t *testing.T) {
	f := newDocsSecurityFixture(t)
	n := f.create()
	ownerSession := f.open(f.owner, n.ID)
	path := "/docs/engine/" + ownerSession.Session + "/web-apps/apps/api/documents/api.js"
	if w := f.call(f.stranger, "GET", path, nil); w.Code != http.StatusForbidden {
		t.Fatalf("stranger proxy status=%d", w.Code)
	}
	if w := f.call(0, "GET", path, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous proxy status=%d", w.Code)
	}
	sh := f.grant(n.ID, f.viewer, false)
	viewerSession := f.open(f.viewer, n.ID)
	if err := f.fs.DeleteUserShare(context.Background(), sh.ID); err != nil {
		t.Fatal(err)
	}
	viewerPath := "/docs/engine/" + viewerSession.Session + "/web-apps/apps/api/documents/api.js"
	if w := f.call(f.viewer, "GET", viewerPath, nil); w.Code != http.StatusForbidden {
		t.Fatalf("revoked grant proxy status=%d", w.Code)
	}
	if w := f.call(f.owner, "DELETE", "/api/docs/sessions/"+ownerSession.Session, nil); w.Code != http.StatusOK {
		t.Fatalf("close session status=%d", w.Code)
	}
	if w := f.call(f.owner, "GET", path, nil); w.Code != http.StatusForbidden {
		t.Fatalf("closed session proxy status=%d", w.Code)
	}
	if w := f.call(f.owner, "GET", "/docs/engine/not-a-session/web-apps/apps/api/documents/api.js", nil); w.Code != http.StatusForbidden {
		t.Fatalf("unknown session proxy status=%d", w.Code)
	}
}

// Simulate an ambiguous storage response after its COMMIT: the receipt has not
// been committed yet, but the blob and current file version already exist.
type docsCommitThenFailStorage struct {
	StorageAdapter
	failNext bool
	writes   int
}

type docsCountingEngine struct {
	DocumentEngineAdapter
	fetches   int
	denyFetch bool
}

func (e *docsCountingEngine) FetchResult(ctx context.Context, rawURL, key string) (io.ReadCloser, error) {
	e.fetches++
	if e.denyFetch {
		return nil, errors.New("injected expired result URL")
	}
	return e.DocumentEngineAdapter.FetchResult(ctx, rawURL, key)
}

func (s *docsCommitThenFailStorage) WriteByID(ctx context.Context, uid int64, id string, r io.Reader, opts files.WriteOpts) (*files.Node, error) {
	s.writes++
	n, err := s.StorageAdapter.WriteByID(ctx, uid, id, r, opts)
	if err == nil && s.failNext {
		s.failNext = false
		return nil, errors.New("injected lost response after storage COMMIT")
	}
	return n, err
}

func TestDocsSecurityReceiptCrashRecoveryPostgres(t *testing.T) {
	f := newDocsSecurityFixture(t)
	n := f.create()
	session := f.open(f.owner, n.ID)
	key := session.Config.Document.Key
	op := f.save(f.owner, session)
	wrapped := &docsCommitThenFailStorage{StorageAdapter: f.fs, failNext: true}
	f.svc.Storage = wrapped
	engine := &docsCountingEngine{DocumentEngineAdapter: f.engine}
	f.svc.Engine = engine
	original, count := f.current(n.ID)
	docsAssertCallback(t, f.callback(key, 6, op), 1)
	committed, committedCount := f.current(n.ID)
	if committed == original || committedCount != count+1 || wrapped.writes != 1 || f.receiptCount(key) != 0 {
		t.Fatal("fault did not create intended storage/receipt crash window")
	}
	// The result URL may expire while recovering a committed transaction.
	// The durable operation marker must suffice without fetching it again.
	engine.denyFetch = true
	docsAssertCallback(t, f.callback(key, 6, op), 0)
	after, afterCount := f.current(n.ID)
	if after != committed || afterCount != committedCount || wrapped.writes != 1 || engine.fetches != 1 || f.receiptCount(key) != 1 {
		t.Fatal("retry duplicated or lost committed version")
	}
	g, err := f.svc.gen(context.Background(), key)
	if err != nil || g.Version != committed || g.State != "saved" || g.Pending != "" {
		t.Fatalf("generation failed to recover: %+v %v", g, err)
	}
}

func TestDocsSecurityFinalAfterPendingCommitPostgres(t *testing.T) {
	f := newDocsSecurityFixture(t)
	n := f.create()
	session := f.open(f.owner, n.ID)
	key := session.Config.Document.Key
	op := f.save(f.owner, session)
	wrapped := &docsCommitThenFailStorage{StorageAdapter: f.fs, failNext: true}
	f.svc.Storage = wrapped
	_, initialCount := f.current(n.ID)
	docsAssertCallback(t, f.callback(key, 6, op), 1)
	checkpoint, checkpointCount := f.current(n.ID)
	if checkpointCount != initialCount+1 || f.receiptCount(key) != 0 {
		t.Fatal("did not establish pending checkpoint commit without a receipt")
	}
	// ONLYOFFICE can close the room before it retries the force-save callback.
	// Reconciliation must adopt the committed checkpoint first, then perform
	// final CAS against that version instead of the obsolete generation base.
	docsAssertCallback(t, f.callback(key, 2, ""), 0)
	final, finalCount := f.current(n.ID)
	g, err := f.svc.gen(context.Background(), key)
	if err != nil || final == checkpoint || finalCount != initialCount+2 || wrapped.writes != 2 || !g.Closed || g.Version != final || g.Pending != "" || f.receiptCount(key) != 2 {
		t.Fatalf("final callback failed to reconcile checkpoint: g=%+v versions=%d writes=%d err=%v", g, finalCount, wrapped.writes, err)
	}
	docsAssertCallback(t, f.callback(key, 6, op), 0)
	after, afterCount := f.current(n.ID)
	if after != final || afterCount != finalCount || wrapped.writes != 2 {
		t.Fatal("late checkpoint retry changed the final version")
	}
}
