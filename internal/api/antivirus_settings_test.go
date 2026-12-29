package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andrk774/cloudbox/internal/auth"
)

func TestAntivirusAdminAPI(t *testing.T) {
	t.Setenv("MANGO_ANTIVIRUS_MODE", "disabled")
	t.Setenv("MANGO_ENV", "PRODUCTION")
	t.Setenv("MANGO_ANTIVIRUS_ADDR", "scanner.invalid:3310")
	t.Setenv("MANGO_ANTIVIRUS_TARGETS", "other.invalid:3310")
	t.Setenv("MANGO_ANTIVIRUS_SCOPE", "")
	s := &Server{}
	s.Cfg.DataDir = t.TempDir()
	handler := s.admin(s.antivirusSettings)
	request := func(method, body string, user *auth.User, want int) *httptest.ResponseRecorder {
		t.Helper()
		path := "/api/admin/antivirus"
		if method == http.MethodPost {
			path += "/test"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if user != nil {
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, user))
		}
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != want {
			t.Errorf("%s %q returned %d, want %d", method, body, w.Code, want)
		}
		return w
	}
	admin := &auth.User{ID: 1, IsAdmin: true}
	for _, method := range []string{"GET", "PUT", "POST"} {
		request(method, "{}", nil, 401)
		request(method, "{}", &auth.User{ID: 2}, 403)
	}
	request("HEAD", "", admin, 200)
	const valid = `{"target":"scanner.invalid:3310","timeout":60}`
	for _, body := range []string{valid + " {}", valid + " trailing", `{"target":"scanner.invalid:3310","timeout":60,"mode":"disabled"}`} {
		request("PUT", body, admin, 422)
	}
	request("PUT", valid, admin, 503)
	s.Cfg.AuthMode = "ecosystem"
	w := request("GET", "", admin, 200)
	if w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), ".invalid") {
		t.Fatal("scanner configuration should be private")
	}
	request("PUT", valid, admin, 403)
	request("POST", valid, admin, 403)
	request("POST", "null", admin, 422)
	request("POST", "{}", admin, 503)
}
