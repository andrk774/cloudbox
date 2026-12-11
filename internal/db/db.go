// Package db открывает PostgreSQL и применяет миграции.
package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"time"

	_ "github.com/lib/pq"
)

//go:embed migrations/*.sql
var migrations embed.FS

func Open(ctx context.Context, url string) (*sql.DB, error) {
	return OpenWithMigrations(ctx, url, true)
}

// OpenWithMigrations permits a DML-only runtime role after a separate migration job.
func OpenWithMigrations(ctx context.Context, url string, apply bool) (*sql.DB, error) {
	d, err := sql.Open("postgres", url)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(25)
	d.SetMaxIdleConns(10)
	d.SetConnMaxLifetime(30 * time.Minute)

	// Ждём БД при старте контейнеров
	var lastErr error
	for i := 0; i < 30; i++ {
		if lastErr = d.PingContext(ctx); lastErr == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if lastErr != nil {
		d.Close()
		return nil, fmt.Errorf("postgres недоступен: %w", lastErr)
	}
	var schemaErr error
	if apply {
		schemaErr = migrate(ctx, d)
	} else {
		schemaErr = checkSchema(ctx, d)
	}
	if schemaErr != nil {
		d.Close()
		return nil, schemaErr
	}
	return d, nil
}

func migrate(ctx context.Context, d *sql.DB) error {
	conn, err := d.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, `SELECT pg_advisory_lock(917332801)`); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(917332801)`)
	if _, err := d.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, n := range names {
		var exists bool
		if err := d.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name=$1)`, n).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		// Production Docs used this exact Forms migration under number 016.
		// Check the schema before recording its canonical repository name.
		if n == "migrations/013_form_inbox.sql" {
			var aliased bool
			if err := d.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name='migrations/016_form_inbox.sql')`).Scan(&aliased); err != nil {
				return err
			}
			if aliased {
				var valid bool
				if err := d.QueryRowContext(ctx, `SELECT to_regclass('form_inbox') IS NOT NULL
 AND (SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='form_inbox'
 AND (column_name,udt_name,is_nullable) IN (('owner_id','int8','NO'),('submission_id','uuid','NO'),('payload_hash','text','NO'),('folder_id','uuid','YES'),('result','jsonb','YES'),('created_at','timestamptz','NO')))=6
 AND EXISTS(SELECT 1 FROM pg_constraint WHERE conrelid=to_regclass('form_inbox') AND contype='p' AND pg_get_constraintdef(oid)='PRIMARY KEY (owner_id, submission_id)')
 AND EXISTS(SELECT 1 FROM pg_constraint WHERE conrelid=to_regclass('form_inbox') AND contype='f' AND confrelid=to_regclass('users') AND pg_get_constraintdef(oid)='FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE')`).Scan(&valid); err != nil {
					return err
				}
				if !valid {
					return fmt.Errorf("legacy Forms migration has unexpected schema; reconcile it before continuing")
				}
				if _, err := d.ExecContext(ctx, `INSERT INTO schema_migrations(name) VALUES($1) ON CONFLICT DO NOTHING`, n); err != nil {
					return err
				}
				continue
			}
		}
		body, _ := migrations.ReadFile(n)
		tx, err := d.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("миграция %s: %w", n, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(name) VALUES ($1)`, n); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func checkSchema(ctx context.Context, d *sql.DB) error {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	for _, name := range names {
		var exists bool
		if err := d.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name=$1)`, name).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("pending migration %s: run cloudbox migrate with the migration role", name)
		}
	}
	return nil
}
