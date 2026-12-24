package api

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/andrk774/cloudbox/internal/secure"
)

var mobileValue = regexp.MustCompile(`^[A-Za-z0-9_-]{43,128}$`)

func (s *Server) mobileCipher() cipher.AEAD {
	key := sha256.Sum256([]byte("cloudbox-mobile-login-v1\x00" + s.Cfg.Secret))
	block, _ := aes.NewCipher(key[:])
	gcm, _ := cipher.NewGCM(block)
	return gcm
}

func validDesktopPort(raw string) bool {
	p, err := strconv.Atoi(raw)
	return err == nil && p >= 1024 && p <= 65535 && strconv.Itoa(p) == raw
}

func deviceReturn(state string) (target, original string) {
	if mobileValue.MatchString(state) {
		return "ru.mangoecosystem.cloudbox://login", state
	}
	fields := strings.Split(state, ".")
	if len(fields) == 3 && fields[0] == "desktop" && validDesktopPort(fields[1]) && mobileValue.MatchString(fields[2]) {
		return "http://127.0.0.1:" + fields[1] + "/mango/callback", fields[2]
	}
	return "", ""
}

// The browser receives only a short-lived single-use code. The native client
// must prove possession of its own verifier before it can obtain a session.
func (s *Server) finishMobileLogin(w http.ResponseWriter, r *http.Request, token, challenge, state string) {
	target, state := deviceReturn(state)
	if target == "" {
		s.Auth.DeleteSession(r.Context(), token)
		writeErr(w, 400, "invalid device return")
		return
	}
	code := secure.Token(32)
	gcm := s.mobileCipher()
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		s.Auth.DeleteSession(r.Context(), token)
		fail(w, err)
		return
	}
	encrypted := gcm.Seal(nonce, nonce, []byte(token), []byte(code))
	_, err := s.DB.ExecContext(r.Context(), `INSERT INTO mobile_login_codes(code_hash,challenge,session_hash,encrypted_token,expires_at) VALUES($1,$2,$3,$4,now()+interval '5 minutes')`, secure.SHA256Hex(code), challenge, secure.SHA256Hex(token), encrypted)
	if err != nil {
		s.Auth.DeleteSession(r.Context(), token)
		fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, target+"?"+url.Values{"code": {code}, "state": {state}}.Encode(), http.StatusFound)
}

func (s *Server) exchangeMobileLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.allow(r, "mobile-exchange", 30, time.Minute) {
		writeErr(w, 429, "Слишком много попыток")
		return
	}
	var in struct {
		Code     string `json:"code"`
		Verifier string `json:"verifier"`
	}
	if readJSON(r, &in) != nil || !mobileValue.MatchString(in.Code) || !mobileValue.MatchString(in.Verifier) {
		writeErr(w, 400, "Неверный код входа")
		return
	}
	hash := sha256.Sum256([]byte(in.Verifier))
	challenge := base64.RawURLEncoding.EncodeToString(hash[:])
	var encrypted []byte
	err := s.DB.QueryRowContext(r.Context(), `DELETE FROM mobile_login_codes WHERE code_hash=$1 AND challenge=$2 AND expires_at>now() RETURNING encrypted_token`, secure.SHA256Hex(in.Code), challenge).Scan(&encrypted)
	if err != nil {
		writeErr(w, 401, "Вход истёк или уже использован. Повторите вход с Mango ID.")
		return
	}
	gcm := s.mobileCipher()
	if len(encrypted) < gcm.NonceSize() {
		writeErr(w, 401, "Неверный код входа")
		return
	}
	token, err := gcm.Open(nil, encrypted[:gcm.NonceSize()], encrypted[gcm.NonceSize():], []byte(in.Code))
	if err != nil {
		writeErr(w, 401, "Неверный код входа")
		return
	}
	u, err := s.Auth.UserBySession(r.Context(), string(token))
	if err != nil {
		writeErr(w, 401, "Сеанс завершён")
		return
	}
	writeJSON(w, 200, map[string]string{"access_token": string(token), "token_type": "Bearer", "username": u.Username, "profile": secure.SHA256Hex(strconv.FormatInt(u.ID, 10) + "/" + u.CreatedAt.UTC().Format(time.RFC3339Nano))})
}
