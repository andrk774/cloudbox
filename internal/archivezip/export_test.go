package archivezip

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
)

type fixtureSource struct {
	children                    []Entry
	data                        map[string]string
	missing, corrupt, listError bool
}

func (s fixtureSource) List(context.Context, Entry) ([]Entry, error) {
	if s.listError {
		return nil, errors.New("db failed")
	}
	return s.children, nil
}
func (s fixtureSource) Open(_ context.Context, e Entry) (io.ReadCloser, int64, string, error) {
	if s.missing && e.ID == "2" {
		return nil, 0, "", errors.New("missing blob")
	}
	data := s.data[e.ID]
	hash := sha256.Sum256([]byte(data))
	if s.corrupt && e.ID == "2" {
		data = strings.Repeat("x", len(data))
	}
	return io.NopCloser(strings.NewReader(data)), int64(len(data)), hex.EncodeToString(hash[:]), nil
}
func TestExportCompletenessAndIntegrity(t *testing.T) {
	base := fixtureSource{children: []Entry{{ID: "1", Name: "first.txt"}, {ID: "2", Name: "second.txt"}}, data: map[string]string{"1": "first", "2": "second"}}
	for _, name := range []string{"complete", "missing", "corrupt", "encrypted", "list-failed", "unsafe-name", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			src := base
			src.children = append([]Entry{}, base.children...)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch name {
			case "missing":
				src.missing = true
			case "corrupt":
				src.corrupt = true
			case "encrypted":
				src.children[1].Encrypted = true
			case "list-failed":
				src.listError = true
			case "unsafe-name":
				src.children[1].Name = "../escape"
			case "cancelled":
				cancel()
			}
			var out bytes.Buffer
			report, err := Build(ctx, src, Entry{Name: "Folder", Directory: true}, &out)
			if name != "complete" {
				if report.Complete || len(report.Errors) == 0 {
					t.Fatalf("incomplete export accepted: %+v, %v", report, err)
				}
				return
			}
			if err != nil || !report.Complete || len(report.Files) != 2 {
				t.Fatalf("%+v %v", report, err)
			}
			archive, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
			if err != nil {
				t.Fatal(err)
			}
			if len(archive.File) != 4 {
				t.Fatalf("entries: %d", len(archive.File))
			}
			for _, file := range archive.File {
				r, err := file.Open()
				if err != nil {
					t.Fatal(err)
				}
				_, err = io.Copy(io.Discard, r)
				r.Close()
				if err != nil {
					t.Fatal("CRC", err)
				}
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }
func TestExportDiskFailureCannotSucceed(t *testing.T) {
	r, e := Build(context.Background(), fixtureSource{}, Entry{Name: "Folder", Directory: true}, failingWriter{})
	if e == nil || r.Complete {
		t.Fatal("disk failure accepted")
	}
}

type nestedFolders struct {
	fixtureSource
	left int
}

func (s *nestedFolders) List(context.Context, Entry) ([]Entry, error) {
	if s.left == 0 {
		return nil, nil
	}
	s.left--
	return []Entry{{Name: "d", Directory: true}}, nil
}

func TestExportDepthLimit(t *testing.T) {
	for _, depth := range []int{128, 129} {
		source := &nestedFolders{left: depth}
		report, err := Build(t.Context(), source, Entry{Name: "Root", Directory: true}, io.Discard)
		if (err == nil) != (depth == 128) || report.Complete != (depth == 128) || report.Scanned != depth+1 {
			t.Fatalf("depth %d: complete=%v, checked=%d, error=%v", depth, report.Complete, report.Scanned, err)
		}
	}
}
