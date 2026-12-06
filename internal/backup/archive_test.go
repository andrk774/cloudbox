package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrk774/cloudbox/internal/storage"
)

func localStorage(t *testing.T) *storage.Local {
	t.Helper()
	s, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func put(t *testing.T, s storage.Storage, key, value string) {
	t.Helper()
	if err := s.Put(context.Background(), key, strings.NewReader(value), int64(len(value))); err != nil {
		t.Fatal(err)
	}
}

func archive(t *testing.T, sqlText string) []byte {
	t.Helper()
	s := localStorage(t)
	put(t, s, "blob1234", "original payload")
	var out bytes.Buffer
	if _, err := writeArchive(context.Background(), s, &out, strings.NewReader(sqlText), int64(len(sqlText)), []string{"blob1234"}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

type archiveEntry struct {
	header tar.Header
	data   []byte
}

func unpack(t *testing.T, data []byte) []archiveEntry {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var out []archiveEntry
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, archiveEntry{*h, body})
	}
	return out
}

func repack(t *testing.T, entries []archiveEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		e.header.Size = int64(len(e.data))
		if err := tw.WriteHeader(&e.header); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestArchiveRoundTripAndLegacy(t *testing.T) {
	data := archive(t, "CREATE TABLE example(id integer);")
	for _, legacy := range []bool{false, true} {
		name := "checksummed"
		if legacy {
			name = "legacy"
		}
		t.Run(name, func(t *testing.T) {
			input := data
			if legacy {
				es := unpack(t, data)
				for i := range es {
					if es[i].header.Name == "manifest.json" {
						var m Manifest
						if err := json.Unmarshal(es[i].data, &m); err != nil {
							t.Fatal(err)
						}
						m.Format, m.Entries = 1, nil
						es[i].data, _ = json.Marshal(m)
					}
				}
				input = repack(t, es)
			}
			s, err := stageArchive(context.Background(), bytes.NewReader(input), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(s.dir)
			got, err := os.ReadFile(s.files["blobs/blob1234"])
			if err != nil || string(got) != "original payload" {
				t.Fatalf("restored bytes: %q, %v", got, err)
			}
			if s.manifest.Blobs != 1 || s.manifest.Bytes != 16 {
				t.Fatalf("unexpected manifest: %+v", s.manifest)
			}
		})
	}
}

func TestCorruptArchivesRejectedBeforeAnyTargetAccess(t *testing.T) {
	data := archive(t, "CREATE TABLE example(id integer);")
	cases := map[string]func([]archiveEntry) []archiveEntry{
		"changed blob with valid gzip": func(es []archiveEntry) []archiveEntry { es[1].data[0] ^= 1; return es },
		"changed SQL with valid gzip":  func(es []archiveEntry) []archiveEntry { es[0].data[0] ^= 1; return es },
		"missing blob":                 func(es []archiveEntry) []archiveEntry { return append(es[:1], es[2:]...) },
		"missing manifest":             func(es []archiveEntry) []archiveEntry { return es[:2] },
		"missing SQL":                  func(es []archiveEntry) []archiveEntry { return es[1:] },
		"duplicate SQL":                func(es []archiveEntry) []archiveEntry { return append(es, es[0]) },
		"path traversal":               func(es []archiveEntry) []archiveEntry { es[1].header.Name = "blobs/../../escape"; return es },
		"symlink": func(es []archiveEntry) []archiveEntry {
			es[1].header.Typeflag = tar.TypeSymlink
			es[1].header.Linkname = "/tmp/escape"
			es[1].data = nil
			return es
		},
		"unknown format": func(es []archiveEntry) []archiveEntry {
			es[2].data = []byte(`{"format":99,"blobs":1,"bytes":16}`)
			return es
		},
		"wrong count": func(es []archiveEntry) []archiveEntry {
			es[2].data = []byte(`{"format":1,"blobs":2,"bytes":16}`)
			return es
		},
		"wrong bytes": func(es []archiveEntry) []archiveEntry {
			es[2].data = []byte(`{"format":1,"blobs":1,"bytes":17}`)
			return es
		},
	}
	inputs := map[string][]byte{}
	for name, mutate := range cases {
		inputs[name] = repack(t, mutate(unpack(t, data)))
	}
	inputs["truncated gzip"] = data[:len(data)-4]
	crc := append([]byte(nil), data...)
	crc[len(crc)-8] ^= 1
	inputs["bad gzip checksum"] = crc
	inputs["second archive"] = append(append([]byte(nil), data...), data...)
	for name, input := range inputs {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			// nil targets intentionally prove validation precedes all DB/storage access.
			if _, err := Restore(context.Background(), "", nil, nil, bytes.NewReader(input), dir); err == nil {
				t.Fatal("corrupt backup accepted")
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("staging files leaked: %v, %v", entries, err)
			}
		})
	}
}

func TestIncompleteBackupNotPublished(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "backup.tar.gz")
	err := atomicFile(name, func(w io.Writer) error {
		_, err := writeArchive(context.Background(), localStorage(t), w, strings.NewReader("SQL"), 3, []string{"missing1234"})
		return err
	})
	if !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("missing blob must fail: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial backup published or leaked: %v %v", entries, err)
	}
}

func TestAtomicBackupPreservesExistingAndConcurrentFile(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		t.Run(map[bool]string{false: "existing", true: "concurrent"}[concurrent], func(t *testing.T) {
			name := filepath.Join(t.TempDir(), "backup.tar.gz")
			old := []byte("previous verified backup")
			if !concurrent {
				if err := os.WriteFile(name, old, 0600); err != nil {
					t.Fatal(err)
				}
			}
			err := atomicFile(name, func(w io.Writer) error {
				if err := os.WriteFile(name, old, 0600); err != nil {
					return err
				}
				_, err := w.Write([]byte("new archive"))
				return err
			})
			if err == nil {
				t.Fatal("overwrote an existing backup")
			}
			got, err := os.ReadFile(name)
			if err != nil || !bytes.Equal(got, old) {
				t.Fatalf("backup lost: %q %v", got, err)
			}
			files, _ := os.ReadDir(filepath.Dir(name))
			if len(files) != 1 {
				t.Fatal("temporary file leaked")
			}
		})
	}
}

func TestAtomicBackupPublishesReadableArchive(t *testing.T) {
	name := filepath.Join(t.TempDir(), "backup.tar.gz")
	data := archive(t, "SELECT 1;")
	if err := atomicFile(name, func(w io.Writer) error { _, err := w.Write(data); return err }); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("wrong published data: %v", err)
	}
}

type failedWriter struct{}

func (failedWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestBackupWriterFailureAndCancellation(t *testing.T) {
	if _, err := writeArchive(context.Background(), localStorage(t), failedWriter{}, strings.NewReader("SQL"), 3, nil); err == nil {
		t.Fatal("write failure ignored")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := writeArchive(ctx, localStorage(t), io.Discard, strings.NewReader("SQL"), 3, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation ignored: %v", err)
	}
}
