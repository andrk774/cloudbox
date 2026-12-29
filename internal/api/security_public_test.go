package api

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andrk774/cloudbox/internal/antivirus"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
)

func TestPrivatePublicLinkPostgres(t *testing.T) {
	t.Setenv("MANGO_ENV", "TEST")
	t.Setenv("MANGO_ANTIVIRUS_MODE", "disabled")
	d := isolatedAPIDatabase(t)
	if _, err := d.Exec("INSERT INTO users(id,username,password_hash) VALUES (1,'test_user','disabled')"); err != nil {
		t.Fatal(err)
	}
	st, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: d, Files: &files.Service{DB: d, St: st, TmpDir: t.TempDir()}}
	s.Cfg.Secret = "unit-test"
	s.Cfg.PublicURL = "https://cloud.example"
	ctx := t.Context()
	n, err := s.Files.Write(ctx, 1, nil, "private.txt", strings.NewReader("first version"))
	if err != nil {
		t.Fatal(err)
	}
	sh, err := s.Files.CreateShare(ctx, 1, n.ID, "demo-password", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var cookie *http.Cookie
	request := func(h http.HandlerFunc, method, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/public/"+sh.Token, strings.NewReader(body))
		r.SetPathValue("token", sh.Token)
		if method == "GET" {
			r.Header.Set("Range", "bytes=0-4")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != want {
			t.Fatalf("expected %d, got %d (%s)", want, w.Code, w.Body.String())
		}
		return w
	}
	w := request(s.pubInfo, "GET", "", 200)
	for _, secret := range []string{n.Name, n.ID, "expires_at", "allow_upload", "is_dir", "first version"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("locked link leaked %q", secret)
		}
	}
	request(s.pubThumb, "GET", "", 401)
	request(s.pubContent, "GET", "", 401)
	request(s.pubAuth, "POST", "{\"password\":\"invalid\"}", 401)
	w = request(s.pubAuth, "POST", "{\"password\":\"demo-password\"}", 200)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].Path != "/api/public/"+sh.Token {
		t.Fatal("missing scoped HTTPS cookie")
	}
	cookie = cookies[0]
	w = request(s.pubContent, "GET", "", 206)
	if w.Body.String() != "first" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("private range response missing controls")
	}
	// Hold an INSTREAM reply while reading a range. Until a clean decision,
	// the old version is the only version visible to the authorized guest.
	t.Setenv("MANGO_ANTIVIRUS_MODE", "required")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("MANGO_ANTIVIRUS_ADDR", listener.Addr().String())
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	const candidate = "second version"
	done := make(chan error, 1)
	go func() {
		_, err := s.Files.Write(ctx, 1, nil, n.Name, strings.NewReader(candidate))
		done <- err
	}()
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	frame := make([]byte, len("zINSTREAM\x00")+4+len(candidate)+4)
	if _, err := io.ReadFull(conn, frame); err != nil || !bytes.Contains(frame, []byte(candidate)) {
		t.Fatalf("expected harmless fixture on isolated scanner: %v", err)
	}
	if w = request(s.pubContent, "GET", "", 206); w.Body.String() != "first" {
		t.Fatal("pending bytes leaked")
	}
	if _, err := io.WriteString(conn, "stream: UnitTest.Marker FOUND\x00"); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if err := <-done; !errors.Is(err, antivirus.ErrRejected) {
		t.Fatalf("missing rejection: %v", err)
	}
	if w = request(s.pubContent, "GET", "", 206); w.Body.String() != "first" {
		t.Fatal("rejected bytes leaked")
	}
	if err := s.Files.DeleteShare(ctx, 1, sh.ID); err != nil {
		t.Fatal(err)
	}
	request(s.pubContent, "GET", "", 404)
}
