package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrk774/cloudbox/internal/storage"
	_ "github.com/lib/pq"
)

// Use only an isolated test PostgreSQL administrator. These tests create and
// remove their own randomly named databases; they never restore into the DSN DB.
func testDatabase(t *testing.T) (*sql.DB, string) {
	t.Helper()
	adminURL := os.Getenv("CB_BACKUP_TEST_ADMIN_URL")
	if adminURL == "" {
		t.Skip("CB_BACKUP_TEST_ADMIN_URL is not set")
	}
	for _, tool := range []string{"pg_dump", "psql"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatal(err)
		}
	}
	u, err := url.Parse(adminURL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("CB_BACKUP_TEST_ADMIN_URL must be a PostgreSQL URL")
	}
	admin, err := sql.Open("postgres", adminURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	var suffix [12]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("cb_backup_test_%x", suffix)
	if _, err := admin.Exec(`CREATE DATABASE ` + name); err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	dsn := u.String()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		if _, err := admin.Exec(`DROP DATABASE ` + name + ` WITH (FORCE)`); err != nil {
			t.Errorf("cleanup test database: %v", err)
		}
	})
	return db, dsn
}

func execSQL(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.Exec(query); err != nil {
		t.Fatal(err)
	}
}

func countRows(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestDatabaseBackupRestore(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		t.Run(fmt.Sprintf("encrypted=%t", encrypted), func(t *testing.T) {
			srcDB, srcURL := testDatabase(t)
			dstDB, dstURL := testDatabase(t)
			execSQL(t, srcDB, `CREATE TABLE versions (id bigserial PRIMARY KEY, blob_key text NOT NULL);
CREATE TABLE thumbs (blob_key text); CREATE TABLE uploads (id int); CREATE TABLE index_queue (id int);
INSERT INTO versions(blob_key) VALUES ('blob1234'), ('blob1234'), ('empty1234');
INSERT INTO thumbs VALUES ('thumb1234'); INSERT INTO uploads VALUES (1); INSERT INTO index_queue VALUES (1);`)
			var src, dst storage.Storage = localStorage(t), localStorage(t)
			if encrypted {
				var err error
				src, err = storage.NewEncrypted(src, strings.Repeat("ab", 32))
				if err != nil {
					t.Fatal(err)
				}
				// Recovery may re-encrypt with a different storage key.
				dst, err = storage.NewEncrypted(dst, strings.Repeat("cd", 32))
				if err != nil {
					t.Fatal(err)
				}
			}
			payload := strings.Repeat("файл\x00", 30000)
			put(t, src, "blob1234", payload)
			put(t, src, "empty1234", "")
			var archive bytes.Buffer
			m, err := Create(context.Background(), srcURL, srcDB, src, &archive, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if m.Format != 2 || m.Blobs != 2 || m.Bytes != int64(len(payload)) {
				t.Fatalf("invalid inventory: %+v", m)
			}
			n, err := Restore(context.Background(), dstURL, dstDB, dst, bytes.NewReader(archive.Bytes()), t.TempDir())
			if err != nil || n != 2 {
				t.Fatalf("restore: %d, %v", n, err)
			}
			if countRows(t, dstDB, "versions") != 3 {
				t.Fatal("version history lost")
			}
			for _, table := range []string{"thumbs", "uploads", "index_queue"} {
				if countRows(t, dstDB, table) != 0 {
					t.Fatalf("temporary state restored: %s", table)
				}
			}
			for key, want := range map[string]string{"blob1234": payload, "empty1234": ""} {
				b, err := dst.Get(context.Background(), key)
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(b)
				b.Close()
				if err != nil || string(got) != want {
					t.Fatalf("corrupt restored blob: %s, %v", key, err)
				}
			}
			if _, err := Restore(context.Background(), dstURL, dstDB, dst, bytes.NewReader(archive.Bytes()), t.TempDir()); err == nil {
				t.Fatal("restore into nonempty database accepted")
			}
			if countRows(t, dstDB, "versions") != 3 {
				t.Fatal("second restore modified existing data")
			}
			// A missing referenced blob must fail the command without publishing a file.
			execSQL(t, srcDB, `INSERT INTO versions(blob_key) VALUES ('missing1234')`)
			name := filepath.Join(t.TempDir(), "missing.tar.gz")
			if _, err := CreateFile(context.Background(), srcURL, srcDB, src, name, t.TempDir()); err == nil {
				t.Fatal("incomplete backup accepted")
			}
			if _, err := os.Stat(name); !os.IsNotExist(err) {
				t.Fatalf("incomplete archive published: %v", err)
			}
		})
	}
}

func TestDatabaseRestoreRollbackAndRetry(t *testing.T) {
	db, dsn := testDatabase(t)
	st := localStorage(t)
	bad := archive(t, "CREATE TABLE restored(id int); INSERT INTO restored VALUES(1); SELECT missing_column FROM restored;")
	if _, err := Restore(context.Background(), dsn, db, st, bytes.NewReader(bad), t.TempDir()); err == nil {
		t.Fatal("SQL failure ignored")
	}
	var exists bool
	if err := db.QueryRow(`SELECT to_regclass('restored') IS NOT NULL`).Scan(&exists); err != nil || exists {
		t.Fatalf("partial database not rolled back: %t %v", exists, err)
	}
	good := archive(t, "CREATE TABLE restored(id int); INSERT INTO restored VALUES(1);")
	if _, err := Restore(context.Background(), dsn, db, st, bytes.NewReader(good), t.TempDir()); err != nil {
		t.Fatalf("retry with already copied blobs: %v", err)
	}
	if countRows(t, db, "restored") != 1 {
		t.Fatal("retry lost data")
	}
}

func TestDatabaseRestoreConflictingBlob(t *testing.T) {
	db, dsn := testDatabase(t)
	st := localStorage(t)
	put(t, st, "blob1234", "do not overwrite")
	data := archive(t, "CREATE TABLE restored(id int);")
	if _, err := Restore(context.Background(), dsn, db, st, bytes.NewReader(data), t.TempDir()); err == nil {
		t.Fatal("conflicting blob overwritten")
	}
	var exists bool
	if err := db.QueryRow(`SELECT to_regclass('restored') IS NOT NULL`).Scan(&exists); err != nil || exists {
		t.Fatalf("database changed on blob error: %t %v", exists, err)
	}
	b, err := st.Get(context.Background(), "blob1234")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	got, err := io.ReadAll(b)
	if err != nil || string(got) != "do not overwrite" {
		t.Fatal("existing blob changed")
	}
}
