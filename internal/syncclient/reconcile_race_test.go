package syncclient

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// A second client can publish a change between our upload and the old
// post-upload request for the latest ETag.
func TestConcurrentRemoteFileAfterUpload(t *testing.T) {
	var uploaded atomic.Bool
	localHash := sha256.Sum256([]byte("local"))
	remoteHash := sha256.Sum256([]byte("remote"))
	s := localPair(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/files/upload":
			uploaded.Store(true)
			io.WriteString(w, `{"version_id":"v1"}`)
		case "/api/sync/tree":
			if !uploaded.Load() {
				io.WriteString(w, `{"etag":"before","entries":[]}`)
				return
			}
			switch r.URL.Query().Get("etag") {
			case "after":
				io.WriteString(w, `{"etag":"after","unchanged":true}`)
			default:
				fmt.Fprintf(w, `{"etag":"after","entries":[{"id":"a","path":"local","version_id":"v1","size":5,"sha256":"%x"},{"id":"b","path":"remote","version_id":"v2","size":6,"sha256":"%x"}]}`, localHash, remoteHash)
			}
		case "/api/files/b/content":
			io.WriteString(w, "remote")
		default:
			t.Errorf("unexpected request: %v", r.URL)
		}
	})
	if err := os.WriteFile(s.abs("local"), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := s.run(); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := os.ReadFile(s.abs("remote")); err != nil || string(data) != "remote" {
		t.Fatal("remote edit was silently skipped", err)
	}
}

func TestConcurrentEditDuringDownload(t *testing.T) {
	for _, old := range []bool{false, true} {
		t.Run(fmt.Sprint(old), func(t *testing.T) {
			var path string
			s := localPair(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/sync/tree":
					fmt.Fprintf(w, `{"etag":"latest","entries":[{"id":"id","path":"report","version_id":"new","size":6,"sha256":"%x"}]}`, sha256.Sum256([]byte("remote")))
				case "/api/files/id/content":
					if err := os.WriteFile(path, []byte("unsaved"), 0600); err != nil {
						t.Error(err)
					}
					io.WriteString(w, "remote")
				default:
					t.Errorf("unexpected request: %v", r.URL)
				}
			})
			path = s.abs("report")
			if old {
				if err := os.WriteFile(path, []byte("initial"), 0600); err != nil {
					t.Fatal(err)
				}
				s.st.Entries["report"] = entry{Ver: "old", SHA: fmt.Sprintf("%x", sha256.Sum256([]byte("initial")))}
			}
			if err := s.run(); err == nil {
				t.Error("concurrent change not detected")
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != "unsaved" {
				t.Errorf("lost edits: %s %v", got, err)
			}
			if s.st.Entries["report"].Ver == "new" {
				t.Fatal("advanced baseline")
			}
		})
	}
}

func TestCreatingFolderRequiresResolvedParentBeforeUpload(t *testing.T) {
	for _, status := range []int{http.StatusConflict, http.StatusCreated, http.StatusOK} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var uploads atomic.Int32
			s := localPair(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/sync/tree":
					if status == http.StatusOK {
						io.WriteString(w, `{"etag":"work","entries":[{"is_dir":true,"path":"work"}]}`)
					} else {
						io.WriteString(w, `{"etag":"empty","entries":[]}`)
					}
				case "/api/files/folder":
					w.WriteHeader(status)
					io.WriteString(w, `{}`)
				case "/api/files/upload":
					uploads.Add(1)
					io.WriteString(w, `{"version_id":"wrong"}`)
				default:
					t.Errorf("unexpected request: %v", r.URL)
				}
			})
			if err := os.Mkdir(s.abs("work"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(s.abs("work/file"), []byte("draft"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := s.run(); err == nil || uploads.Load() != 0 {
				t.Fatalf("unresolved parent: %d uploads, error %v", uploads.Load(), err)
			}
		})
	}
}

func TestRemoteFolderDeletionMovesIntactTree(t *testing.T) {
	s := localPair(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/sync/tree" {
			t.Errorf("unexpected mutation %v", r.URL)
		}
		fmt.Fprintf(w, `{"etag":"latest","entries":[{"id":"k","path":"keep","version_id":"k1","size":5,"sha256":"%x"}]}`, sha256.Sum256([]byte("hello")))
	})
	if err := os.MkdirAll(s.abs("work/nested"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"keep", "work/nested/file"} {
		if err := os.WriteFile(s.abs(p), []byte("hello"), 0600); err != nil {
			t.Fatal(err)
		}
		s.st.Entries[p] = entry{Ver: "k1", SHA: fmt.Sprintf("%x", sha256.Sum256([]byte("hello")))}
	}
	s.st.Entries["work"] = entry{Dir: true}
	s.st.Entries["work/nested"] = entry{Dir: true}
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	if s.stats.delL != 1 {
		t.Fatalf("wanted one subtree move, got %d", s.stats.delL)
	}
	matches, err := filepath.Glob(filepath.Join(s.local, trashDir, "*", "work", "nested", "file"))
	if err != nil || len(matches) != 1 {
		t.Fatal("missing deleted tree", err)
	}
	if data, err := os.ReadFile(matches[0]); err != nil || string(data) != "hello" {
		t.Fatal("deleted file not recoverable", err)
	}
	if len(s.st.Entries) != 1 || s.st.Entries["keep"].Ver != "k1" {
		t.Fatal("incorrect baseline")
	}
}
