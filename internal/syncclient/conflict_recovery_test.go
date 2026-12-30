package syncclient

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestConflictCopiesNeverOverwrite(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "file.txt"), filepath.Join(root, "copy.txt")
	for _, content := range []string{"first", "second", "third"} {
		if err := os.WriteFile(src, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if err := preserveConflict(src, dst); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{"copy.txt": "first", "copy-1.txt": "second", "copy-2.txt": "third", "file.txt": "third"} {
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s: %s %v", name, got, err)
		}
	}
}

func TestInterruptedConflictDownloadPreservesOriginalAndBaseline(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("local changes"), 0600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		fmt.Fprint(w, "truncated")
	}))
	defer srv.Close()
	s := &syncer{local: root, log: func(string, ...any) {}, c: &client{base: srv.URL, http: srv.Client()}, st: state{Entries: map[string]entry{"file.txt": {Ver: "old"}}}}
	sum, _ := hashFile(s.abs("file.txt"))
	if err := s.conflict("file.txt", remoteEntry{ID: "file", VersionID: "new"}, sum); err == nil {
		t.Fatal("accepted incomplete download")
	}
	got, err := os.ReadFile(filepath.Join(root, "file.txt"))
	if err != nil || string(got) != "local changes" {
		t.Fatal("original lost")
	}
	if s.st.Entries["file.txt"].Ver != "old" {
		t.Fatal("baseline changed")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected original and conflict copy: %v %v", entries, err)
	}
}
