package api

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/andrk774/cloudbox/internal/db"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/lib/pq"
)

// Each integration test owns a fresh schema, never resets shared public data.
func isolatedAPIDatabase(t *testing.T, legacyEnv ...string) *sql.DB {
	t.Helper()
	var dsn string
	for _, name := range append(legacyEnv, "TEST_DATABASE_URL") {
		if dsn = os.Getenv(name); dsn != "" {
			break
		}
	}
	if dsn == "" {
		t.Skip("PostgreSQL integration test URL required")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("PostgreSQL test URL required")
	}
	base, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "api_test_" + strings.ReplaceAll(files.NewID(), "-", "")
	if _, err = base.ExecContext(t.Context(), `CREATE SCHEMA `+pq.QuoteIdentifier(schema)); err != nil {
		base.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := base.ExecContext(ctx, `DROP SCHEMA `+pq.QuoteIdentifier(schema)+` CASCADE`); err != nil {
			t.Error(err)
		}
		base.Close()
	})
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	database, err := db.Open(t.Context(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}
