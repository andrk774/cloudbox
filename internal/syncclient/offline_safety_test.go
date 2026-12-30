package syncclient

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func localPair(t *testing.T, serve http.HandlerFunc) *syncer {
	t.Helper()
	server := httptest.NewServer(serve)
	t.Cleanup(server.Close)
	return &syncer{c: &client{base: server.URL, user: "test", http: server.Client()}, local: t.TempDir(), st: state{Entries: map[string]entry{}}, log: func(string, ...any) {}}
}

func TestDigestRetryNeverPublishesBadBytes(t *testing.T) {
	for _, success := range []bool{false, true} {
		t.Run(fmt.Sprint(success), func(t *testing.T) {
			var calls atomic.Int32
			s := localPair(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/api/files/id/content" {
					t.Error("wrong request")
				}
				if calls.Add(1) == 2 && success {
					io.WriteString(w, "good")
					return
				}
				io.WriteString(w, "junk")
			})
			const path = "report.txt"
			if err := os.WriteFile(s.abs(path), []byte("kept"), 0600); err != nil {
				t.Fatal(err)
			}
			s.st.Entries[path] = entry{Ver: "old"}
			sum, _ := hashFile(s.abs(path))
			err := s.download(path, remoteEntry{ID: "id", VersionID: "new", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("good")))}, sum)
			if calls.Load() != 2 || (success && err != nil) || (!success && !errors.Is(err, errDigestMismatch)) {
				t.Fatalf("unexpected result %d / %v", calls.Load(), err)
			}
			data, e := os.ReadFile(s.abs(path))
			want, version := "kept", "old"
			if success {
				want, version = "good", "new"
			}
			if e != nil || string(data) != want || s.st.Entries[path].Ver != version {
				t.Fatal("wrong file or changed baseline")
			}
			entries, e := os.ReadDir(s.local)
			if e != nil || len(entries) != 1 {
				t.Fatal("temporary file left behind")
			}
		})
	}
}

func TestOfflineEditsStayLocalAfterServerDeletion(t *testing.T) {
	for _, nested := range []bool{false, true} {
		t.Run(fmt.Sprint(nested), func(t *testing.T) {
			s := localPair(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/api/sync/tree" {
					t.Errorf("unexpected network mutation %s", r.Method)
				}
				io.WriteString(w, `{"etag":"new","entries":[]}`)
			})
			path := "notes.txt"
			if nested {
				path = "project/" + path
				if err := os.Mkdir(s.abs("project"), 0700); err != nil {
					t.Fatal(err)
				}
				s.st.Entries["project"] = entry{Dir: true}
			}
			s.st.Entries[path] = entry{SHA: "before", Ver: "old"}
			if err := os.WriteFile(s.abs(path), []byte("private edit"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := s.run(); err != nil {
				t.Fatal(err)
			}
			if s.stats.conflicts != 1 || s.stats.up != 0 {
				t.Fatal("missing conflict")
			}
			if err := s.run(); err != nil {
				t.Fatal(err)
			}
			matches, err := filepath.Glob(filepath.Join(s.local, recoveryDir, "offline-*", filepath.FromSlash(path)))
			if err != nil || len(matches) != 1 {
				t.Fatal("missing recovery file")
			}
			b, e := os.ReadFile(matches[0])
			if e != nil || string(b) != "private edit" {
				t.Fatal("local changes lost")
			}
			if _, e = os.Stat(s.abs(path)); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("file remained eligible for upload")
			}
		})
	}
}

func TestRetainedEditsRejectRedirect(t *testing.T) {
	s := localPair(t, func(http.ResponseWriter, *http.Request) { t.Error("network request") })
	if err := os.WriteFile(s.abs("draft"), []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.Symlink(other, s.abs(recoveryDir)); err != nil {
		t.Skip("symlink unavailable")
	}
	if s.recoverOffline("draft") == nil {
		t.Fatal("redirect accepted")
	}
	if _, err := os.Stat(s.abs("draft")); err != nil {
		t.Fatal("lost edits")
	}
}

func TestLockFilesAndStableUpload(t *testing.T) {
	var calls atomic.Int32
	s := localPair(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Query().Get("name") != "report.docx" {
			t.Error("unexpected upload")
		}
		calls.Add(1)
		got, err := io.ReadAll(r.Body)
		if err != nil || string(got) != "ready" {
			t.Errorf("unexpected body %q", got)
		}
		io.WriteString(w, `{"version_id":"saved"}`)
	})
	for _, name := range []string{"~$report.docx", ".~lock.report.odt#", "report.docx"} {
		if err := os.WriteFile(s.abs(name), []byte("draft"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := s.scanLocal()
	if err != nil || len(files) != 1 || files["report.docx"].SHA == "" {
		t.Fatal("invalid lock filtering")
	}
	if err = os.WriteFile(s.abs("report.docx"), []byte("ready"), 0600); err != nil {
		t.Fatal(err)
	}
	roots := map[string]string{"": ""}
	if err = s.upload("report.docx", roots, files["report.docx"]); err == nil || calls.Load() != 0 {
		t.Fatal("changed file sent")
	}
	files, err = s.scanLocal()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.upload("report.docx", roots, files["report.docx"]); err != nil || calls.Load() != 1 {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(s.local)
	if err != nil || len(entries) != 3 {
		t.Fatal("left a snapshot or removed the editor locks")
	}
}

func TestOfflineChangesNotSentAfterRevocation(t *testing.T) {
	var writes atomic.Int32
	s := localPair(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			writes.Add(1)
		}
		http.Error(w, "denied", http.StatusForbidden)
	})
	s.st.RemoteRoot = "shared"
	s.st.Entries["report"] = entry{Ver: "old", SHA: "before"}
	if err := os.WriteFile(s.abs("report"), []byte("local changes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.run(); err == nil || writes.Load() != 0 {
		t.Fatal("revoked client sent offline changes")
	}
	b, err := os.ReadFile(s.abs("report"))
	if err != nil || string(b) != "local changes" {
		t.Fatal("local changes not preserved")
	}
}

func TestFreeSpaceGuardBeforeDownload(t *testing.T) {
	var calls atomic.Int32
	s := localPair(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.WriteString(w, "ok")
	})
	for _, value := range []string{"-1", "abc", "8796093022207"} {
		t.Setenv("CLOUDBOX_MIN_FREE_MIB", value)
		if s.download("check", remoteEntry{ID: "id", Size: 2}, "") == nil || calls.Load() != 0 {
			t.Fatal("insufficient or malformed reserve accepted")
		}
	}
	t.Setenv("CLOUDBOX_MIN_FREE_MIB", "0")
	if err := s.download("check", remoteEntry{ID: "id", Size: 2}, ""); err != nil || calls.Load() != 1 {
		t.Fatal("disabled reserve blocked download", err)
	}
}

func TestBlankOrRenamedBatchStopsBeforeServerChanges(t *testing.T) {
	for _, mode := range []string{"blank", "appended", "changed"} {
		t.Run(mode, func(t *testing.T) {
			s := &syncer{c: &client{user: "demo"}, st: state{Entries: map[string]entry{}}}
			local := map[string]localEntry{}
			remote := map[string]remoteEntry{}
			for i := 0; i < 25; i++ {
				base := fmt.Sprintf("group%d/item%d", i%2, i)
				name := base + []string{".txt", ".jpg"}[i%2]
				s.st.Entries[name] = entry{SHA: "previous", Ver: "v1", Size: 3}
				remote[name] = remoteEntry{VersionID: "v1", SHA256: "previous", Size: 3}
				if i >= 5 {
					local[name] = localEntry{SHA: "previous", Size: 3}
					continue
				}
				switch mode {
				case "blank":
					local[name] = localEntry{SHA: "empty"}
				case "appended":
					local[name+".new"] = localEntry{SHA: "different", Size: 7}
				case "changed":
					local[base+".new"] = localEntry{SHA: "different", Size: 7}
				}
			}
			var review *DeletionReviewError
			if !errors.As(s.reviewDeletions(local, remote, "1"), &review) {
				t.Fatal("batch not stopped")
			}
			if mode == "blank" && review.BlankUploads != 5 || mode != "blank" && review.RenamedUploads != 5 {
				t.Fatal("wrong batch size")
			}
			s.deleteApproval = review.Token
			if s.reviewDeletions(local, remote, "2") == nil {
				t.Fatal("outdated approval")
			}
			if s.reviewDeletions(local, remote, "1") != nil || s.reviewDeletions(local, remote, "1") == nil {
				t.Fatal("approval not consumed once")
			}
		})
	}
}
