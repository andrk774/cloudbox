// Package backup — резервное копирование и восстановление (БД + файлы одним архивом),
// а также перенос блобов между хранилищами (local ↔ s3).
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/andrk774/cloudbox/internal/storage"
)

type Manifest struct {
	Format    int              `json:"format"`
	CreatedAt time.Time        `json:"created_at"`
	Blobs     int              `json:"blobs"`
	Bytes     int64            `json:"bytes"`
	Entries   map[string]Entry `json:"entries,omitempty"`
}

type Entry struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// blobKeys — все ключи версий файлов (миниатюры не сохраняем — они пересоздаются).
func blobKeys(ctx context.Context, db queryer) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT blob_key FROM versions ORDER BY blob_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		if !validKey(k) {
			return nil, fmt.Errorf("недопустимый ключ блоба %q", k)
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// Create пишет архив tar.gz: manifest.json, db.sql (pg_dump), blobs/<ключ>.
func Create(ctx context.Context, dbURL string, db *sql.DB, st storage.Storage, w io.Writer, tmpDir string) (*Manifest, error) {
	dump, err := os.CreateTemp(tmpDir, "pgdump-*.sql")
	if err != nil {
		return nil, err
	}
	defer os.Remove(dump.Name())
	defer dump.Close()
	// pg_dump and the blob inventory must describe exactly the same DB snapshot.
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var snapshot string
	if err := tx.QueryRowContext(ctx, `SELECT pg_export_snapshot()`).Scan(&snapshot); err != nil {
		return nil, err
	}
	keys, err := blobKeys(ctx, tx)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "pg_dump", "--no-owner", "--no-privileges",
		"--snapshot="+snapshot, "--exclude-table-data=thumbs", "--exclude-table-data=uploads", "--exclude-table-data=index_queue", dbURL)
	cmd.Stdout = dump
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("pg_dump: %v %s", err, stderr.String())
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if _, err := dump.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	info, err := dump.Stat()
	if err != nil {
		return nil, err
	}
	return writeArchive(ctx, st, w, dump, info.Size(), keys)
}

func writeArchive(ctx context.Context, st storage.Storage, w io.Writer, dump io.Reader, dumpSize int64, keys []string) (*Manifest, error) {
	gz := gzip.NewWriter(w)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()
	m := &Manifest{Format: 2, CreatedAt: time.Now().UTC(), Blobs: len(keys), Entries: make(map[string]Entry)}
	add := func(name string, r io.Reader, size int64) error {
		if _, exists := m.Entries[name]; exists {
			return fmt.Errorf("повтор записи %q", name)
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: size, ModTime: m.CreatedAt}); err != nil {
			return err
		}
		hash := sha256.New()
		n, err := io.Copy(io.MultiWriter(tw, hash), contextReader{ctx, r})
		if err != nil {
			return err
		}
		if n != size {
			return fmt.Errorf("неполная запись %s: %d из %d байт", name, n, size)
		}
		m.Entries[name] = Entry{Size: size, SHA256: fmt.Sprintf("%x", hash.Sum(nil))}
		return nil
	}
	if err := add("db.sql", dump, dumpSize); err != nil {
		return nil, err
	}

	for _, k := range keys {
		if !validKey(k) {
			return nil, fmt.Errorf("недопустимый ключ блоба %q", k)
		}
		b, err := st.Get(ctx, k)
		if err != nil {
			return nil, fmt.Errorf("блоб %s: %w", k, err)
		}
		size := b.Size()
		err = add("blobs/"+k, b, size)
		if cerr := b.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, err
		}
		m.Bytes += size
	}
	mb, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(mb)), ModTime: m.CreatedAt}); err != nil {
		return nil, err
	}
	if _, err := tw.Write(mb); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return m, gz.Close()
}

// Restore validates the entire archive before writing blobs or importing SQL.
// The target database must be empty and exclusively reserved for this restore.
func Restore(ctx context.Context, dbURL string, db *sql.DB, st storage.Storage, r io.Reader, tmpDir string) (int, error) {
	staged, err := stageArchive(ctx, r, tmpDir)
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(staged.dir)
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname NOT LIKE 'pg_%' AND n.nspname <> 'information_schema')`).Scan(&exists); err != nil {
		return 0, err
	}
	if exists {
		return 0, errors.New("база данных не пустая — восстановление выполняется только в новую пустую базу")
	}
	keys := make([]string, 0, staged.manifest.Blobs)
	for name := range staged.entries {
		if strings.HasPrefix(name, "blobs/") {
			keys = append(keys, name)
		}
	}
	sort.Strings(keys)
	for i, name := range keys {
		key := strings.TrimPrefix(name, "blobs/")
		entry := staged.entries[name]
		b, err := st.Get(ctx, key)
		if err == nil {
			hash := sha256.New()
			n, err := io.Copy(hash, contextReader{ctx, b})
			if cerr := b.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return i, err
			}
			if n != entry.Size || fmt.Sprintf("%x", hash.Sum(nil)) != entry.SHA256 {
				return i, fmt.Errorf("блоб %s уже существует с другим содержимым", key)
			}
			continue
		}
		if !errors.Is(err, storage.ErrNotFound) {
			return i, err
		}
		f, err := os.Open(staged.files[name])
		if err != nil {
			return i, err
		}
		err = st.Put(ctx, key, contextReader{ctx, f}, entry.Size)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return i, fmt.Errorf("блоб %s: %w", key, err)
		}
	}
	// SQL failures roll back the entire DB import. Already copied immutable blobs
	// are retained and checked on retry; existing target data is never deleted.
	cmd := exec.CommandContext(ctx, "psql", "-X", "--single-transaction", "-v", "ON_ERROR_STOP=1", "-q", "-f", staged.files["db.sql"], dbURL)
	if out, err := cmd.CombinedOutput(); err != nil {
		return len(keys), fmt.Errorf("psql: %v %s", err, out)
	}
	return len(keys), nil
}

// CopyBlobs переносит все блобы (версии и миниатюры) из src в dst. Уже существующие пропускаются.
func CopyBlobs(ctx context.Context, db *sql.DB, src, dst storage.Storage, progress func(done, total int)) error {
	rows, err := db.QueryContext(ctx, `SELECT blob_key FROM versions UNION SELECT blob_key FROM thumbs WHERE blob_key<>''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return err
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for i, k := range keys {
		if b, err := dst.Get(ctx, k); err == nil {
			if err := b.Close(); err != nil {
				return err
			}
		} else {
			if !errors.Is(err, storage.ErrNotFound) {
				return fmt.Errorf("целевой блоб %s: %w", k, err)
			}
			b, err := src.Get(ctx, k)
			if err != nil {
				return fmt.Errorf("исходный блоб %s: %w", k, err)
			}
			err = dst.Put(ctx, k, contextReader{ctx, b}, b.Size())
			if cerr := b.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return fmt.Errorf("блоб %s: %w", k, err)
			}
		}
		if progress != nil {
			progress(i+1, len(keys))
		}
	}
	return nil
}

// Scheduled — ежедневный бэкап в каталог dir в указанный час, хранится keep последних архивов.
func Scheduled(ctx context.Context, dbURL string, db *sql.DB, st storage.Storage, dir string, hour, keep int, tmpDir string) {
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		log.Println("backup:", err)
		return
	}
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		now := time.Now()
		name := filepath.Join(dir, "cloudbox-"+now.Format("2006-01-02")+".tar.gz")
		if now.Hour() == hour {
			if _, err := os.Stat(name); errors.Is(err, os.ErrNotExist) {
				if err := runOne(ctx, dbURL, db, st, name, tmpDir); err != nil {
					log.Println("backup: ошибка:", err)
				} else {
					prune(dir, keep)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func runOne(ctx context.Context, dbURL string, db *sql.DB, st storage.Storage, name, tmpDir string) error {
	start := time.Now()
	m, err := CreateFile(ctx, dbURL, db, st, name, tmpDir)
	if err != nil {
		return err
	}
	log.Printf("backup: %s — %d файлов, %d МБ, %s", name, m.Blobs, m.Bytes>>20, time.Since(start).Round(time.Second))
	return nil
}

func prune(dir string, keep int) {
	if keep <= 0 {
		return
	}
	list, _ := filepath.Glob(filepath.Join(dir, "cloudbox-*.tar.gz"))
	sort.Strings(list)
	for len(list) > keep {
		os.Remove(list[0])
		list = list[1:]
	}
}
