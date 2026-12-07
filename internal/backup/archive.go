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
	"os"
	"path/filepath"
	"strings"

	"github.com/andrk774/cloudbox/internal/storage"
)

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func validKey(key string) bool {
	if len(key) < 4 || len(key) > 255 {
		return false
	}
	for _, c := range key {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// CreateFile publishes a fully written, synced archive without overwriting an
// existing backup. The temporary file lives on the same filesystem as the result.
func CreateFile(ctx context.Context, dbURL string, db *sql.DB, st storage.Storage, name, tmpDir string) (*Manifest, error) {
	var manifest *Manifest
	err := atomicFile(name, func(w io.Writer) error {
		var err error
		manifest, err = Create(ctx, dbURL, db, st, w, tmpDir)
		return err
	})
	if err != nil {
		return nil, err
	}
	return manifest, nil
}

func atomicFile(name string, write func(io.Writer) error) error {
	if _, err := os.Lstat(name); err == nil {
		return fmt.Errorf("архив уже существует: %s", name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(name), ".cloudbox-backup-*.part")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := write(f); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// Unlike Rename on Unix, Link cannot replace an archive created concurrently.
	return os.Link(f.Name(), name)
}

type stagedArchive struct {
	dir      string
	manifest Manifest
	files    map[string]string
	entries  map[string]Entry
}

// tar may stop before the gzip footer. Consume the remaining zero padding to
// validate gzip's checksum and reject a hidden second archive or trailing data.
type zeroPadding struct{}

func (zeroPadding) Write(p []byte) (int, error) {
	for _, b := range p {
		if b != 0 {
			return 0, errors.New("данные после конца tar-архива")
		}
	}
	return len(p), nil
}

func stageArchive(ctx context.Context, r io.Reader, tmpDir string) (_ *stagedArchive, resultErr error) {
	dir, err := os.MkdirTemp(tmpDir, "cloudbox-restore-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			os.RemoveAll(dir)
		}
	}()
	s := &stagedArchive{dir: dir, files: make(map[string]string), entries: make(map[string]Entry)}
	gz, err := gzip.NewReader(contextReader{ctx, r})
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	seen := make(map[string]bool)
	count, size := 0, int64(0)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			return nil, fmt.Errorf("необычный тип записи %q", h.Name)
		}
		if seen[h.Name] {
			return nil, fmt.Errorf("повтор записи %q", h.Name)
		}
		seen[h.Name] = true
		if h.Name == "manifest.json" {
			if h.Size > 32<<20 {
				return nil, errors.New("manifest.json слишком большой")
			}
			data, err := io.ReadAll(tr)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(data, &s.manifest); err != nil {
				return nil, fmt.Errorf("manifest.json: %w", err)
			}
			continue
		}
		if h.Name != "db.sql" && !(strings.HasPrefix(h.Name, "blobs/") && validKey(strings.TrimPrefix(h.Name, "blobs/"))) {
			return nil, fmt.Errorf("неизвестная запись %q", h.Name)
		}
		// Do not use archive filenames as filesystem paths.
		f, err := os.CreateTemp(dir, "entry-*")
		if err != nil {
			return nil, err
		}
		hash := sha256.New()
		n, err := io.Copy(io.MultiWriter(f, hash), contextReader{ctx, tr})
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, err
		}
		if n != h.Size {
			return nil, fmt.Errorf("неполная запись %q", h.Name)
		}
		s.files[h.Name] = f.Name()
		s.entries[h.Name] = Entry{Size: n, SHA256: fmt.Sprintf("%x", hash.Sum(nil))}
		if strings.HasPrefix(h.Name, "blobs/") {
			count++
			size += n
		}
	}
	if _, err := io.Copy(zeroPadding{}, gz); err != nil {
		return nil, err
	}
	if !seen["manifest.json"] || !seen["db.sql"] || s.entries["db.sql"].Size == 0 {
		return nil, errors.New("нет manifest.json или непустого db.sql")
	}
	m := s.manifest
	if m.Format != 1 && m.Format != 2 {
		return nil, fmt.Errorf("неподдерживаемый формат архива %d", m.Format)
	}
	if count != m.Blobs || size != m.Bytes {
		return nil, fmt.Errorf("неполный архив: файлов %d/%d, байт %d/%d", count, m.Blobs, size, m.Bytes)
	}
	if m.Format == 2 {
		if len(m.Entries) != len(s.entries) {
			return nil, errors.New("список контрольных сумм не совпадает с архивом")
		}
		for name, actual := range s.entries {
			if expected, ok := m.Entries[name]; !ok || expected != actual {
				return nil, fmt.Errorf("не совпадает контрольная сумма или размер %q", name)
			}
		}
	}
	return s, nil
}
