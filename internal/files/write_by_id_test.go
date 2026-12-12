package files

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	cloudDB "github.com/andrk774/cloudbox/internal/db"
	"github.com/andrk774/cloudbox/internal/storage"
	"github.com/lib/pq"
)

func TestWriteByIDRequiresVersionBeforeReading(t *testing.T) {
	s := &Service{}
	_, err := s.WriteByID(context.Background(), 1, NewID(), panicReader{}, WriteOpts{})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected missing revision rejection, got %v", err)
	}
}

type panicReader struct{}

func (panicReader) Read([]byte) (int, error) { panic("unauthorized request body was read") }

type hookedReader struct {
	io.Reader
	once sync.Once
	hook func()
}

func (r *hookedReader) Read(p []byte) (int, error) { r.once.Do(r.hook); return r.Reader.Read(p) }

// These tests require a disposable PostgreSQL database login with CREATE SCHEMA.
// Every run owns a fresh schema; application tables in the supplied DB are untouched.
func docsTestService(t *testing.T) (*Service, int64, int64) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; PostgreSQL integration test")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("TEST_DATABASE_URL must be a PostgreSQL URL")
	}
	base, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "mangodocs_test_" + strings.ReplaceAll(NewID(), "-", "")
	if _, err := base.Exec(`CREATE SCHEMA ` + pq.QuoteIdentifier(schema)); err != nil {
		base.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = base.Exec(`DROP SCHEMA ` + pq.QuoteIdentifier(schema) + ` CASCADE`); base.Close() })
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	d, err := cloudDB.Open(context.Background(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	st, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{DB: d, St: st, TmpDir: t.TempDir(), MaxVersions: 10, MaxUpload: 1 << 20, Loc: time.UTC}
	var owner, editor int64
	if err := d.QueryRow(`INSERT INTO users(username,password_hash) VALUES('owner','disabled') RETURNING id`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`INSERT INTO users(username,password_hash) VALUES('editor','disabled') RETURNING id`).Scan(&editor); err != nil {
		t.Fatal(err)
	}
	return s, owner, editor
}

func TestWriteByIDPostgres(t *testing.T) {
	s, owner, editor := docsTestService(t)
	ctx := context.Background()
	newFile := func(t *testing.T) *Node {
		t.Helper()
		n, err := s.Write(ctx, owner, nil, NewID()+".txt", strings.NewReader("original"))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	assertOriginal := func(t *testing.T, n *Node) {
		t.Helper()
		b, got, err := s.Open(ctx, owner, n.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		data, err := io.ReadAll(b)
		if err != nil || string(data) != "original" || *got.VersionID != *n.VersionID {
			t.Fatalf("rejected callback changed document: %q %v", data, err)
		}
	}
	t.Run("create-only never overwrites existing file", func(t *testing.T) {
		n := newFile(t)
		_, err := s.WriteOpt(ctx, owner, nil, n.Name, strings.NewReader("overwrite"), WriteOpts{CreateOnly: true})
		if !errors.Is(err, ErrExists) {
			t.Fatalf("create-only collision: %v", err)
		}
		assertOriginal(t, n)
		created, err := s.WriteOpt(ctx, owner, nil, NewID()+".txt", strings.NewReader("new document"), WriteOpts{CreateOnly: true})
		if err != nil || created == nil {
			t.Fatalf("create-only new document: %v", err)
		}
	})
	t.Run("operation marker commits atomically with its version", func(t *testing.T) {
		n := newFile(t)
		op := "docs-generation/" + NewID()
		got, err := s.WriteByID(ctx, owner, n.ID, strings.NewReader("operation result"), WriteOpts{IfVersion: *n.VersionID, OperationID: op})
		if err != nil {
			t.Fatal(err)
		}
		var nodeID, versionID, baseVersion, digest string
		var actor int64
		if err := s.DB.QueryRow(`SELECT node_id::text,version_id::text,base_version,actor_id,digest FROM file_write_operations WHERE operation=$1`, op).Scan(&nodeID, &versionID, &baseVersion, &actor, &digest); err != nil {
			t.Fatal(err)
		}
		if nodeID != n.ID || versionID != *got.VersionID || baseVersion != *n.VersionID || actor != owner || digest == "" {
			t.Fatal("operation marker does not describe committed version")
		}
		// Reusing the operation identity with different bytes must roll back the
		// entire second write, including its new version and current pointer.
		_, err = s.WriteByID(ctx, owner, n.ID, strings.NewReader("duplicate operation"), WriteOpts{IfVersion: *got.VersionID, OperationID: op})
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("reused operation: %v", err)
		}
		current, err := s.Get(ctx, owner, n.ID)
		if err != nil || *current.VersionID != *got.VersionID {
			t.Fatal("duplicate operation committed an untracked version")
		}
		var versions int
		if err := s.DB.QueryRow(`SELECT count(*) FROM versions WHERE node_id=$1`, n.ID).Scan(&versions); err != nil || versions != 2 {
			t.Fatalf("duplicate operation leaked version row: %d, %v", versions, err)
		}
	})
	t.Run("rename during body upload preserves identity", func(t *testing.T) {
		n := newFile(t)
		renamed := NewID() + ".txt"
		r := &hookedReader{Reader: strings.NewReader("edited"), hook: func() {
			if _, err := s.Move(ctx, owner, n.ID, nil, renamed); err != nil {
				t.Fatal(err)
			}
		}}
		got, err := s.WriteByID(ctx, owner, n.ID, r, WriteOpts{IfVersion: *n.VersionID})
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != n.ID || got.Name != renamed {
			t.Fatalf("lost identity after rename: %+v", got)
		}
		if _, err := s.Lookup(ctx, owner, nil, n.Name); !errors.Is(err, ErrNotFound) {
			t.Fatalf("callback recreated old path: %v", err)
		}
	})
	t.Run("stale and duplicate callbacks cannot overwrite", func(t *testing.T) {
		n := newFile(t)
		got, err := s.WriteByID(ctx, owner, n.ID, strings.NewReader("new"), WriteOpts{IfVersion: *n.VersionID})
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.WriteByID(ctx, owner, n.ID, strings.NewReader("stale"), WriteOpts{IfVersion: *n.VersionID})
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("stale write: %v", err)
		}
		current, err := s.Get(ctx, owner, n.ID)
		if err != nil || *current.VersionID != *got.VersionID {
			t.Fatal("stale write changed revision")
		}
	})
	t.Run("revocation during body upload", func(t *testing.T) {
		n := newFile(t)
		share, err := s.ShareWith(ctx, owner, n.ID, &editor, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		r := &hookedReader{Reader: strings.NewReader("revoked"), hook: func() {
			if err := s.DeleteUserShare(ctx, share.ID); err != nil {
				t.Fatal(err)
			}
		}}
		_, err = s.WriteByID(ctx, editor, n.ID, r, WriteOpts{IfVersion: *n.VersionID})
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("revoked write: %v", err)
		}
		assertOriginal(t, n)
	})
	t.Run("read-only share never reads body", func(t *testing.T) {
		n := newFile(t)
		if _, err := s.ShareWith(ctx, owner, n.ID, &editor, nil, false); err != nil {
			t.Fatal(err)
		}
		_, err := s.WriteByID(ctx, editor, n.ID, panicReader{}, WriteOpts{IfVersion: *n.VersionID})
		if !errors.Is(err, ErrForbidden) {
			t.Fatalf("reader write: %v", err)
		}
		assertOriginal(t, n)
	})
	t.Run("encrypted file rejected", func(t *testing.T) {
		n := newFile(t)
		if _, err := s.DB.Exec(`UPDATE nodes SET e2e=true WHERE id=$1`, n.ID); err != nil {
			t.Fatal(err)
		}
		_, err := s.WriteByID(ctx, owner, n.ID, panicReader{}, WriteOpts{IfVersion: *n.VersionID})
		if !errors.Is(err, ErrE2E) {
			t.Fatalf("E2EE write: %v", err)
		}
	})
	t.Run("active lock protects writes and restore", func(t *testing.T) {
		n := newFile(t)
		if _, err := s.LockFor(ctx, n.ID, "editor-session", "", time.Minute); err != nil {
			t.Fatal(err)
		}
		_, err := s.WriteByID(ctx, owner, n.ID, strings.NewReader("stranger"), WriteOpts{IfVersion: *n.VersionID})
		if !errors.Is(err, ErrLocked) {
			t.Fatalf("foreign write: %v", err)
		}
		_, err = s.RestoreVersion(ctx, owner, n.ID, *n.VersionID)
		if !errors.Is(err, ErrLocked) {
			t.Fatalf("restore: %v", err)
		}
		assertOriginal(t, n)
		if _, err := s.WriteByID(ctx, owner, n.ID, strings.NewReader("owner"), WriteOpts{IfVersion: *n.VersionID, LockID: "editor-session"}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("concurrent lock acquisition has one winner", func(t *testing.T) {
		n := newFile(t)
		var wg sync.WaitGroup
		results := make(chan error, 8)
		start := make(chan struct{})
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); <-start; _, err := s.Lock(ctx, n.ID, NewID(), ""); results <- err }()
		}
		close(start)
		wg.Wait()
		close(results)
		wins := 0
		for err := range results {
			if err == nil {
				wins++
			} else if !errors.Is(err, ErrLocked) {
				t.Fatal(err)
			}
		}
		if wins != 1 {
			t.Fatalf("%d lock winners", wins)
		}
	})
}
