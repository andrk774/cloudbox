// Package archivezip prepares verified ZIP exports before any HTTP success.
package archivezip

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"
)

type Entry struct {
	ID, Version, Name    string
	Directory, Encrypted bool
	Modified             time.Time
}
type Source interface {
	List(context.Context, Entry) ([]Entry, error)
	Open(context.Context, Entry) (io.ReadCloser, int64, string, error)
}
type Issue struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}
type VerifiedFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type Report struct {
	Complete bool           `json:"complete"`
	Files    []VerifiedFile `json:"files"`
	Errors   []Issue        `json:"errors"`
	Scanned  int            `json:"scanned"`
	Bytes    int64          `json:"bytes"`
}
type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

// Build never suppresses skipped entries. The caller must discard output unless
// Complete is true. Metadata and content always refer to one immutable version.
func Build(ctx context.Context, source Source, root Entry, out io.Writer) (Report, error) {
	report := Report{Files: []VerifiedFile{}, Errors: []Issue{}}
	zw := zip.NewWriter(out)
	fail := func(p, reason string) { report.Errors = append(report.Errors, Issue{p, reason}) }
	seen := map[string]bool{}
	var walk func(Entry, string, int) error
	walk = func(e Entry, prefix string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		report.Scanned++
		if report.Scanned > 20000 || depth > 128 {
			return errors.New("Архив превышает предел: 20 000 объектов или 128 вложенных папок")
		}
		if e.Name == "" || e.Name == "." || e.Name == ".." || strings.ContainsAny(e.Name, "/\\\x00") {
			fail(prefix, "Недопустимое имя")
			return nil
		}
		p := path.Join(prefix, e.Name)
		if seen[p] {
			fail(p, "Повторяющийся путь")
			return nil
		}
		seen[p] = true
		if e.Encrypted {
			fail(p, "E2E-файл или папка: требуется расшифровка в веб-клиенте")
			return nil
		}
		if e.Directory {
			if _, err := zw.CreateHeader(&zip.FileHeader{Name: p + "/", Modified: e.Modified}); err != nil {
				return err
			}
			children, err := source.List(ctx, e)
			if err != nil {
				fail(p, "Не удалось прочитать содержимое папки")
				return nil
			}
			for _, child := range children {
				if err := walk(child, p, depth+1); err != nil {
					return err
				}
			}
			return nil
		}
		in, size, expected, err := source.Open(ctx, e)
		if err != nil {
			fail(p, "Файл или выбранная версия недоступны")
			return nil
		}
		defer in.Close()
		digest, err := hex.DecodeString(expected)
		if err != nil || len(digest) != sha256.Size || size < 0 {
			fail(p, "Нет корректной контрольной суммы")
			return nil
		}
		if size > 2<<30-report.Bytes {
			return errors.New("Размер выгрузки превышает 2 ГБ; выберите меньшую папку")
		}
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: p, Method: zip.Deflate, Modified: e.Modified})
		if err != nil {
			return err
		}
		hash := sha256.New()
		n, err := io.Copy(io.MultiWriter(fw, hash), io.LimitReader(contextReader{ctx, in}, size+1))
		report.Bytes += n
		if err != nil {
			fail(p, "Ошибка чтения или записи файла")
			return nil
		}
		if n != size || hex.EncodeToString(hash.Sum(nil)) != strings.ToLower(expected) {
			fail(p, "Не совпадает размер или SHA-256")
			return nil
		}
		report.Files = append(report.Files, VerifiedFile{p, n, strings.ToLower(expected)})
		return nil
	}
	err := walk(root, "", 0)
	if err != nil {
		fail(root.Name, err.Error())
	}
	report.Complete = err == nil && len(report.Errors) == 0
	if report.Complete {
		name := "__cloudbox_export_report.json"
		for seen[name] {
			name = "_" + name
		}
		f, e := zw.Create(name)
		if e == nil {
			e = json.NewEncoder(f).Encode(report)
		}
		if e != nil {
			err = e
		}
	}
	if e := zw.Close(); e != nil && err == nil {
		err = e
	}
	if err != nil {
		report.Complete = false
		return report, fmt.Errorf("ZIP не завершён: %w", err)
	}
	return report, nil
}
