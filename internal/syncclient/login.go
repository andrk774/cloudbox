package syncclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/andrk774/cloudbox/internal/secure"
)

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
func validateOrigin(base string) error {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != "" && u.Path != "/" || strings.ContainsAny(base, "#\\") {
		return errors.New("для Mango ID укажите HTTPS-адрес CloudBox без пути")
	}
	return nil
}
func (c *client) authorize(req *http.Request) {
	if c.bearer {
		req.Header.Set("Authorization", "Bearer "+c.pass)
	} else {
		req.SetBasicAuth(c.user, c.pass)
	}
}

// BrowserLogin reuses the registered cloudbox-web client. The loopback listener
// sees only the single-use proof-bound code. Only the caller gets the session.
func BrowserLogin(ctx context.Context, base string, open func(string) error) (user, token, profile string, err error) {
	return browserLogin(ctx, base, open, &http.Client{Timeout: 20 * time.Second, CheckRedirect: noRedirect})
}
func browserLogin(ctx context.Context, base string, open func(string) error, hc *http.Client) (string, string, string, error) {
	if err := validateOrigin(base); err != nil {
		return "", "", "", err
	}
	base = strings.TrimSuffix(base, "/")
	verifier, state := secure.Token(32), secure.Token(32)
	sum := sha256.Sum256([]byte(verifier))
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", "", "", err
	}
	defer listener.Close()
	host := listener.Addr().String()
	_, port, _ := net.SplitHostPort(host)
	params := url.Values{"mobile_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "mobile_state": {state}, "desktop_port": {port}}
	codes := make(chan string, 1)
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 8192, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		q := r.URL.Query()
		code := q.Get("code")
		raw, e := base64.RawURLEncoding.DecodeString(code)
		if r.Host != host || r.Method != "GET" || r.URL.Path != "/mango/callback" || len(q["state"]) != 1 || q.Get("state") != state || len(q["code"]) != 1 || e != nil || len(raw) != 32 {
			http.Error(w, "Неверный ответ", 400)
			return
		}
		select {
		case codes <- code:
			io.WriteString(w, "Код передан CloudBox. Вернитесь в приложение для проверки входа.")
		default:
			http.Error(w, "Код уже передан", 409)
		}
	})}
	go srv.Serve(listener)
	defer srv.Close()
	if err := open(base + "/api/auth/oidc/mango/start?" + params.Encode()); err != nil {
		return "", "", "", errors.New("не удалось открыть браузер")
	}
	var code string
	select {
	case <-ctx.Done():
		return "", "", "", ctx.Err()
	case <-time.After(5 * time.Minute):
		return "", "", "", errors.New("время входа истекло")
	case code = <-codes:
	}
	payload, _ := json.Marshal(map[string]string{"code": code, "verifier": verifier})
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/api/auth/mobile/exchange", bytes.NewReader(payload))
	if err != nil {
		return "", "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	var result struct {
		Token   string `json:"access_token"`
		Type    string `json:"token_type"`
		User    string `json:"username"`
		Profile string `json:"profile"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&result) != nil || result.Type != "Bearer" || result.User == "" || len(result.Profile) != 64 || result.Token == "" {
		return "", "", "", errors.New("CloudBox не подтвердил сеанс Mango ID")
	}
	return result.User, result.Token, result.Profile, nil
}
