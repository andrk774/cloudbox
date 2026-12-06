package syncclient

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestIncompleteTreeDoesNotDeleteLocalFiles(t *testing.T) {
	for _, body := range []string{`{}`, `{"etag":"new"}`, `{"etag":"new","entries":null}`, `{"unchanged":true}`, `{"etag":"different","unchanged":true}`} {
		t.Run(body, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, "keep.txt")
			if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			info, _ := os.Stat(file)
			sum, _ := hashFile(file)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
			defer srv.Close()
			s := &syncer{c: &client{base: srv.URL, user: "alice", http: srv.Client()}, local: root, st: state{Etag: "old", Entries: map[string]entry{"keep.txt": {Size: 4, MTime: info.ModTime().UnixNano(), SHA: sum, Ver: "old"}}}, log: func(string, ...any) {}}
			if err := s.run(); err == nil {
				t.Error("incomplete tree accepted")
			}
			if b, err := os.ReadFile(file); err != nil || string(b) != "keep" {
				t.Fatal("local file not preserved")
			}
		})
	}
}

func TestRemoteTreeRejectsUnsafePathsBeforeWriting(t *testing.T) {
	for _, p := range []string{"../outside.txt", "safe/../../outside.txt", "/absolute.txt", `C:\outside.txt`, `.cloudbox-sync.json`, `.cloudbox-trash/file.txt`, "a//b", "a/./b", "name:stream", "CON", "a/NUL.txt"} {
		t.Run(p, func(t *testing.T) {
			root := t.TempDir()
			local := filepath.Join(root, "sync")
			if err := os.Mkdir(local, 0700); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/sync/tree" {
					json.NewEncoder(w).Encode(map[string]any{"etag": "new", "entries": []remoteEntry{{ID: "file", Path: p, Size: 6}}})
					return
				}
				if r.URL.Path == "/api/files/file/content" {
					w.Write([]byte("marker"))
					return
				}
				http.NotFound(w, r)
			}))
			defer srv.Close()
			s := &syncer{c: &client{base: srv.URL, user: "alice", http: srv.Client()}, local: local, st: state{Entries: map[string]entry{}}, log: func(string, ...any) {}}
			if err := s.run(); err == nil {
				t.Fatal("unsafe remote path accepted")
			}
			if _, err := os.Stat(filepath.Join(root, "outside.txt")); !os.IsNotExist(err) {
				t.Fatal("out-of-root file created")
			}
			entries, err := os.ReadDir(local)
			if err != nil || len(entries) != 0 {
				t.Fatal("invalid tree mutated local files")
			}
		})
	}
}

func TestRemoteTreeOrdinaryUnicodePath(t *testing.T) {
	root := t.TempDir()
	p := "Фото/поход 🥭.txt"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sync/tree" {
			json.NewEncoder(w).Encode(map[string]any{"etag": "new", "entries": []remoteEntry{{ID: "folder", Path: "Фото", IsDir: true}, {ID: "file", Path: p, Size: 6}}})
			return
		}
		if r.URL.Path == "/api/files/file/content" {
			w.Write([]byte("marker"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	s := &syncer{c: &client{base: srv.URL, user: "alice", http: srv.Client()}, local: root, st: state{Entries: map[string]entry{}}, log: func(string, ...any) {}}
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
	if err != nil || string(b) != "marker" {
		t.Fatalf("normal download failed: %v", err)
	}
}

func TestRemoteTreeEmptySnapshotIsValid(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"etag":"empty","entries":[]}`)
	}))
	defer srv.Close()
	s := &syncer{c: &client{base: srv.URL, http: srv.Client()}, local: t.TempDir(), st: state{Entries: map[string]entry{}}, log: func(string, ...any) {}}
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteAuthorizationFailurePreservesFiles(t *testing.T) {
	for _, status := range []int{401, 403, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, "keep.txt")
			if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
			defer srv.Close()
			s := &syncer{c: &client{base: srv.URL, http: srv.Client()}, local: root, st: state{Entries: map[string]entry{}}, log: func(string, ...any) {}}
			if err := s.run(); err == nil {
				t.Fatal("failed server response accepted")
			}
			if b, err := os.ReadFile(file); err != nil || string(b) != "keep" {
				t.Fatal("local file not preserved")
			}
		})
	}
}
