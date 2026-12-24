package syncclient

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrowserFlow(t *testing.T) {
	var challenge string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth/mobile/exchange" || r.Method != "POST" {
			t.Error("bad exchange")
		}
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		h := sha256.Sum256([]byte(in["verifier"]))
		if challenge != base64.RawURLEncoding.EncodeToString(h[:]) || in["code"] != strings.Repeat("a", 43) {
			t.Error("proof mismatch")
		}
		w.Write([]byte(`{"username":"demo","access_token":"session","profile":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","token_type":"Bearer"}`))
	}))
	defer srv.Close()
	launch := func(target string) error {
		u, err := url.Parse(target)
		if err != nil {
			return err
		}
		q := u.Query()
		challenge = q.Get("mobile_challenge")
		if u.Path != "/api/auth/oidc/mango/start" {
			t.Fatal(u.Path)
		}
		cb := "http://127.0.0.1:" + q.Get("desktop_port") + "/mango/callback?code=" + strings.Repeat("a", 43) + "&state="
		for _, v := range []string{"bad", q.Get("mobile_state")} {
			resp, e := http.Get(cb + v)
			if e != nil {
				return e
			}
			resp.Body.Close()
			if (v == "bad") != (resp.StatusCode == 400) {
				t.Fatal("state handling")
			}
		}
		return nil
	}
	user, token, profile, err := browserLogin(context.Background(), srv.URL, launch, srv.Client())
	if err != nil || user != "demo" || token != "session" || profile != strings.Repeat("a", 64) {
		t.Fatal(err)
	}
	for _, raw := range []string{"http://test", "https://me:password@test", "https://test/admin", "https://test?next=1"} {
		if validateOrigin(raw) == nil {
			t.Error(raw)
		}
	}
}
func TestProjectIsolation(t *testing.T) {
	root := t.TempDir()
	a, err := ProjectRoot(root, "https://cloud.localhost", "a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ProjectRoot(root, "https://cloud.localhost", "b")
	if err != nil || a == b {
		t.Fatal("separate profiles")
	}
	if _, err = os.Stat(filepath.Join(a, "Web-Agent")); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(b, "Forma")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(b, "Forma")
	if err = os.WriteFile(link, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = ProjectRoot(root, "https://cloud.localhost", "b"); err == nil {
		t.Fatal("ordinary file accepted")
	}
	if err = os.Remove(link); err != nil {
		t.Fatal(err)
	}
	t.Run("real_symlink", func(t *testing.T) {
		if e := os.Symlink(a, link); e != nil {
			t.Skip("cannot create link", e)
		}
		// Wine may report success without actually creating a filesystem entry.
		if _, e := os.Lstat(link); os.IsNotExist(e) {
			t.Skip("no link created by OS")
		} else if e != nil {
			t.Fatal(e)
		}
		if _, e := ProjectRoot(root, "https://cloud.localhost", "b"); e == nil {
			t.Fatal("symlink accepted")
		}
		if _, e := ProjectRoot(link, "https://cloud.localhost", "b"); e == nil {
			t.Fatal("redirected parent accepted")
		}
	})
}
func TestBearerOnly(t *testing.T) {
	c := client{user: "alice", pass: "test", bearer: true}
	r := httptest.NewRequest("GET", "https://example.org", nil)
	c.authorize(r)
	if r.Header.Get("Authorization") != "Bearer test" {
		t.Fatal("wrong method")
	}
}
