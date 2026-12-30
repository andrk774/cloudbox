package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
)

// Drop the acknowledgement after the second chunk has been persisted. The
// client must resume from the server's cursor without appending a chunk twice.
// Only a loopback Toxiproxy and a fresh test schema are used.
func TestToxiproxyResumeUpload(t *testing.T) {
	port := os.Getenv("CB_TOXIPROXY_PORT")
	if port == "" {
		t.Skip("set CB_TOXIPROXY_PORT for local interruption test")
	}
	if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
		t.Fatal("invalid Toxiproxy port")
	}
	db := isolatedAPIDatabase(t)
	if _, err := db.Exec("INSERT INTO users(id,username,password_hash) VALUES (1,'fixture','disabled')"); err != nil {
		t.Fatal(err)
	}
	st, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := Server{DB: db, Files: &files.Service{DB: db, St: st, TmpDir: t.TempDir(), MaxVersions: 2}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/uploads", s.createUpload)
	mux.HandleFunc("PUT /api/uploads/{id}", s.appendUpload)
	mux.HandleFunc("GET /api/uploads/{id}", s.getUpload)
	mux.HandleFunc("POST /api/uploads/{id}/complete", s.completeUpload)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), ctxKey{}, &auth.User{ID: 1, Username: "fixture"})
		mux.ServeHTTP(w, r.WithContext(ctx))
	}))
	defer srv.Close()
	client := http.Client{Timeout: 6 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	do := func(method, url string, body []byte, status int, out any) {
		t.Helper()
		req, err := http.NewRequest(method, url, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("%s %s: status %d", method, url, resp.StatusCode)
		}
		if out != nil {
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	control := "http://127.0.0.1:" + port + "/proxies"
	name := "cloudbox-" + files.NewID()
	var proxy struct{ Listen string }
	config, _ := json.Marshal(map[string]string{"name": name, "listen": "127.0.0.1:0", "upstream": srv.Listener.Addr().String()})
	do("POST", control, config, 201, &proxy)
	defer do("DELETE", control+"/"+name, nil, 204, nil)
	url := "http://" + proxy.Listen + "/api/uploads"
	payload := bytes.Repeat([]byte("resume sample 1234567"), 15000)
	n := len(payload) / 3
	var u files.Upload
	do("POST", url, []byte(fmt.Sprintf(`{"size":%d,"name":"fixture.bin"}`, len(payload))), 201, &u)
	url += "/" + u.ID
	do("PUT", url+"?offset=0", payload[:n], 200, nil)
	do("POST", control+"/"+name+"/toxics", []byte(`{"name":"lost-ack","type":"limit_data","stream":"downstream","attributes":{"bytes":7}}`), 200, nil)
	req, err := http.NewRequest("PUT", url+"?offset="+strconv.Itoa(n), bytes.NewReader(payload[n:2*n]))
	if err != nil {
		t.Fatal(err)
	}
	if r, err := client.Do(req); err == nil {
		r.Body.Close()
		t.Fatal("expected an interrupted response")
	}
	do("DELETE", control+"/"+name+"/toxics/lost-ack", nil, 204, nil)
	do("GET", url, nil, 200, &u)
	if u.Received != int64(2*n) {
		t.Fatalf("unexpected cursor %d", u.Received)
	}
	// A duplicate send is harmless even when the client missed the status.
	do("PUT", url+"?offset="+strconv.Itoa(n), payload[n:2*n], 409, nil)
	do("PUT", url+"?offset="+strconv.FormatInt(u.Received, 10), payload[u.Received:], 200, nil)
	var node files.Node
	do("POST", url+"/complete", nil, 201, &node)
	do("GET", url, nil, 404, nil)
	b, v, err := s.Files.Open(t.Context(), 1, node.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	got, err := io.ReadAll(b)
	if err != nil || !bytes.Equal(payload, got) || v.SHA256 != fmt.Sprintf("%x", sha256.Sum256(payload)) {
		t.Fatal("resumed file changed")
	}
	var versions int
	if err = db.QueryRow("SELECT count(*) FROM versions WHERE node_id=$1", node.ID).Scan(&versions); err != nil || versions != 1 {
		t.Fatal("unexpected version count", versions, err)
	}
}
