package syncclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestEmptySnapshotNeedsExplicitApprovalAcrossRestart(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "keep.txt")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(file)
	sum, _ := hashFile(file)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"etag":"empty","entries":[]}`) }))
	defer srv.Close()
	cfg := Config{Server: srv.URL, User: "alice", Password: "test", Local: root, Remote: "/"}
	x, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	x.s.st.Entries["keep.txt"] = entry{Size: 4, MTime: info.ModTime().UnixNano(), SHA: sum, Ver: "old"}
	x.s.st.Etag = "old"
	if err = x.s.saveState(); err != nil {
		t.Fatal(err)
	}
	var token string
	for i := 0; i < 3; i++ {
		x, err = New(cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = x.Run()
		var review *DeletionReviewError
		if !errors.As(err, &review) {
			t.Fatalf("wanted review, got %v", err)
		}
		if token != "" && token != review.Token {
			t.Fatal("unstable plan")
		}
		token = review.Token
		if b, e := os.ReadFile(file); e != nil || string(b) != "keep" {
			t.Fatal("file lost")
		}
		if x.s.st.Etag != "old" {
			t.Fatal("baseline advanced before approval")
		}
	}
	cfg.DeleteApproval = token
	x, err = New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	st, err := x.Run()
	if err != nil || st.DelLocal != 1 {
		t.Fatalf("approval: %+v %v", st, err)
	}
	matches, _ := filepath.Glob(filepath.Join(root, trashDir, "*", "keep.txt"))
	if len(matches) != 1 {
		t.Fatal("deleted file not recoverable in trash")
	}
}

func TestDeletionApprovalBoundToCurrentPlan(t *testing.T) {
	s := &syncer{c: &client{base: "https://example.invalid", user: "alice"}, st: state{Entries: map[string]entry{}}, local: "root"}
	local := map[string]localEntry{}
	remote := map[string]remoteEntry{}
	for i := 0; i < 10; i++ {
		p := fmt.Sprint(i)
		s.st.Entries[p] = entry{SHA: "old", Ver: "1"}
		local[p] = localEntry{SHA: "old"}
	}
	var review *DeletionReviewError
	if !errors.As(s.reviewDeletions(local, remote, "a"), &review) {
		t.Fatal("mass deletion allowed")
	}
	s.deleteApproval = review.Token
	if s.reviewDeletions(local, remote, "b") == nil {
		t.Fatal("stale approval allowed")
	}
	if s.reviewDeletions(local, remote, "a") != nil {
		t.Fatal("exact approval rejected")
	}
	if s.reviewDeletions(local, remote, "a") == nil {
		t.Fatal("approval was not consumed")
	}
}

func TestMissingLocalTreeDoesNotDeleteRemote(t *testing.T) {
	writes := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			writes++
			w.WriteHeader(204)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"etag": "new", "entries": []remoteEntry{{ID: "id", Path: "keep.txt", VersionID: "1"}}})
	}))
	defer srv.Close()
	s := &syncer{c: &client{base: srv.URL, http: srv.Client()}, local: t.TempDir(), st: state{Entries: map[string]entry{"keep.txt": {Ver: "1"}}}, log: func(string, ...any) {}}
	if s.run() == nil {
		t.Fatal("local disappearance accepted")
	}
	if writes != 0 {
		t.Fatal("mutated server before approval")
	}
}

func TestAccountChangeDiscardsDeletionBaseline(t *testing.T) {
	root := t.TempDir()
	cfg := Config{Server: "https://example.invalid", User: "alice", Password: "test", Local: root}
	x, _ := New(cfg, nil)
	x.s.st.Entries["private.txt"] = entry{Ver: "1"}
	if err := x.s.saveState(); err != nil {
		t.Fatal(err)
	}
	cfg.User = "bob"
	y, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(y.s.st.Entries) != 0 || y.s.st.User != "bob" {
		t.Fatal("account baseline reused")
	}
}

func TestMissingRemoteRootDoesNotRecreateOrUpload(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++; w.WriteHeader(404) }))
	defer srv.Close()
	s := &syncer{c: &client{base: srv.URL, http: srv.Client()}, local: t.TempDir(), remote: "/docs", st: state{RemoteRoot: "missing", Entries: map[string]entry{"keep": {Ver: "1"}}}, log: func(string, ...any) {}}
	if s.run() == nil || requests != 1 || s.st.RemoteRoot != "missing" || len(s.st.Entries) != 1 {
		t.Fatal("missing root changed baseline or retried writes")
	}
}
