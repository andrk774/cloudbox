package db

import (
	"database/sql"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/lib/pq"
)

func TestLegacyFormsMigration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated PostgreSQL required")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("invalid PostgreSQL URL")
	}
	base, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	schema := "forms_migration_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if _, err = base.ExecContext(t.Context(), `CREATE SCHEMA `+pq.QuoteIdentifier(schema)); err != nil {
		t.Fatal(err)
	}
	defer base.Exec(`DROP SCHEMA ` + pq.QuoteIdentifier(schema) + ` CASCADE`)
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	d, err := Open(t.Context(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err = migrate(t.Context(), d); err != nil {
		t.Fatal("repeat clean install", err)
	}
	if _, err = d.Exec(`INSERT INTO users(id,username,password_hash) VALUES(1,'migration-test','disabled');
 INSERT INTO form_inbox(owner_id,submission_id,payload_hash,result) VALUES(1,'12345678-1234-4234-9234-123456789abc','hash','{"ok":true}');
 UPDATE schema_migrations SET name='migrations/016_form_inbox.sql' WHERE name='migrations/013_form_inbox.sql'`); err != nil {
		t.Fatal(err)
	}
	if err = checkSchema(t.Context(), d); err == nil {
		t.Fatal("runtime accepted unaligned migration ledger")
	}
	if err = migrate(t.Context(), d); err != nil {
		t.Fatal("legacy upgrade", err)
	}
	if err = migrate(t.Context(), d); err != nil {
		t.Fatal("repeat legacy upgrade", err)
	}
	if err = checkSchema(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = d.QueryRow(`SELECT count(*) FROM form_inbox WHERE payload_hash='hash' AND result='{"ok":true}'::jsonb`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("receipt lost: %d %v", count, err)
	}
	if _, err = d.Exec(`DELETE FROM schema_migrations WHERE name='migrations/013_form_inbox.sql'; ALTER TABLE form_inbox ALTER COLUMN payload_hash TYPE bytea USING convert_to(payload_hash,'UTF8')`); err != nil {
		t.Fatal(err)
	}
	if err = migrate(t.Context(), d); err == nil {
		t.Fatal("incompatible legacy schema accepted")
	}
}
