package api

import (
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/dav"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
	"github.com/andrk774/cloudbox/internal/syncclient"
	"github.com/andrk774/cloudbox/internal/wopi"
)

// The identity here represents a completed OIDC login. No production account
// or IdP is used. All HTTP calls after the login go through real handlers.
func TestEcosystemWorkspace(t *testing.T) {
	db := isolatedAPIDatabase(t)
	st, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &auth.Service{DB: db}
	u, err := a.CreateUser(t.Context(), "fixture", "local-integration-only", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	a.DisableBasic = true
	a.NoPasswordLogin = true
	token, err := a.CreateSession(t.Context(), u.ID, "Mango Desk", "127.0.0.1", "oidc")
	if err != nil {
		t.Fatal(err)
	}
	f := &files.Service{DB: db, St: st, TmpDir: t.TempDir(), MaxVersions: 10, MaxUpload: 1 << 20, Loc: time.UTC}
	s := &Server{DB: db, Auth: a, Files: f, Web: fstest.MapFS{}, WOPI: &wopi.Server{}, DAV: &dav.Handler{Auth: a, Files: f, TmpDir: t.TempDir()}}
	s.Cfg.AuthMode = "ecosystem"
	s.Cfg.MaxUploadMB = 1
	s.Cfg.TmpDir = t.TempDir()
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	old := http.DefaultTransport
	http.DefaultTransport = ts.Client().Transport
	defer func() { http.DefaultTransport = old }()
	call := func(method, scheme string, want int) string {
		req, _ := http.NewRequest(method, ts.URL+"/dav/sample.txt", strings.NewReader("demo"))
		if method == "PUT" {
			req.Header.Set("If-None-Match", "*")
		}
		if scheme == "Basic" {
			req.SetBasicAuth("fixture", "local-integration-only")
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s: %d want %d", method, resp.StatusCode, want)
		}
		return string(b)
	}
	call("PUT", "Basic", 401)
	call("PUT", "Bearer", 201)
	call("PUT", "Bearer", 412)
	if call("GET", "Bearer", 200) != "demo" {
		t.Fatal("wrong bytes")
	}
	if agent := os.Getenv("TEST_MANGO_AGENT"); agent != "" {
		cert := filepath.Join(t.TempDir(), "test-ca.pem")
		if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw}), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Getenv("TEST_MANGO_PYTHON"), "-c", `import asyncio,workspace6
r=asyncio.run(workspace6.remote('cloudbox','Agent.txt',b'from agent'))
assert r['created']`)
		cmd.Dir = agent
		cmd.Env = []string{"PYTHONDONTWRITEBYTECODE=1", "PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "SSL_CERT_FILE=" + cert, "MANGO_CLOUDBOX_SESSION=" + token, "MANGO_CLOUDBOX_DAV=" + ts.URL + "/dav"}
		if result, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Agent: %v %s", err, result)
		}
		t.Log("Web Agent upload passed")
	}
	makeClient := func() (string, *syncclient.Syncer) {
		root := t.TempDir()
		client, err := syncclient.New(syncclient.Config{Server: ts.URL, User: u.Username, Password: token, MangoID: true, Local: root, Remote: "/Mango Ecosystem"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return root, client
	}
	left, l := makeClient()
	right, r := makeClient()
	sync := func(x *syncclient.Syncer) {
		if _, err := x.Run(); err != nil {
			t.Fatal(err)
		}
	}
	transfer := func(from, to string, sender, receiver *syncclient.Syncer, name string) {
		if err := os.WriteFile(filepath.Join(from, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		sync(sender)
		sync(receiver)
		b, err := os.ReadFile(filepath.Join(to, name))
		if err != nil || string(b) != name {
			t.Fatalf("copy %s %v", name, err)
		}
	}
	transfer(left, right, l, r, "one.txt")
	transfer(right, left, r, l, "two.txt")
	a.DeleteSession(t.Context(), token)
	call("GET", "Bearer", 401)
	if _, err := l.Run(); err == nil {
		t.Fatal("session not revoked")
	}
}
