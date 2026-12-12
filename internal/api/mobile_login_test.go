package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"github.com/andrk774/cloudbox/internal/auth"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestMobileLoginProofReplayAndRevocation(t *testing.T) {
	database := isolatedAPIDatabase(t)
	ctx := context.Background()
	var err error
	if _, err = database.Exec(`INSERT INTO users(id,username,password_hash) VALUES(1,'alice','disabled')`); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: database, Auth: &auth.Service{DB: database}}
	s.Cfg.Secret = "test-only"
	verifier := strings.Repeat("v", 43)
	hash := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(hash[:])
	issue := func() (string, string) {
		token, err := s.Auth.CreateSession(ctx, 1, "CloudBox Android", "127.0.0.1", "oidc")
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		s.finishMobileLogin(w, httptest.NewRequest("GET", "/", nil), token, challenge, strings.Repeat("s", 43))
		target, err := url.Parse(w.Header().Get("Location"))
		if err != nil || w.Code != 302 || target.Scheme != "ru.mangoecosystem.cloudbox" {
			t.Fatal("callback failed")
		}
		if strings.Contains(w.Header().Get("Location"), token) {
			t.Fatal("session leaked into callback")
		}
		return target.Query().Get("code"), token
	}
	exchange := func(code, proof string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"code": code, "verifier": proof})
		w := httptest.NewRecorder()
		s.exchangeMobileLogin(w, httptest.NewRequest("POST", "/api/auth/mobile/exchange", bytes.NewReader(body)))
		return w
	}
	code, token := issue()
	if exchange(code, strings.Repeat("x", 43)).Code != 401 {
		t.Fatal("wrong proof accepted")
	}
	w := exchange(code, verifier)
	var result map[string]string
	json.Unmarshal(w.Body.Bytes(), &result)
	if w.Code != 200 || result["access_token"] != token || result["username"] != "alice" {
		t.Fatal("valid exchange failed")
	}
	if exchange(code, verifier).Code != 401 {
		t.Fatal("replay accepted")
	}
	code, token = issue()
	s.Auth.DeleteSession(ctx, token)
	if exchange(code, verifier).Code != 401 {
		t.Fatal("revoked session accepted")
	}
	code, _ = issue()
	database.Exec(`UPDATE mobile_login_codes SET expires_at=now()-interval '1 second'`)
	if exchange(code, verifier).Code != 401 {
		t.Fatal("expired code accepted")
	}
}
