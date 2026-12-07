package api

import (
	"github.com/andrk774/cloudbox/internal/config"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEcosystemRejectsLocalEndpointsBeforeDatabase(t *testing.T) {
	s := &Server{Cfg: config.Config{AuthMode: "ecosystem", PasswordLogin: true}}
	for name, handler := range map[string]http.HandlerFunc{"password": s.login, "totp": s.loginTOTP} {
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest("POST", "/", nil))
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s allowed: %d", name, w.Code)
		}
	}
	if s.recoveryEnabled() {
		t.Fatal("password recovery enabled in ecosystem")
	}
}
