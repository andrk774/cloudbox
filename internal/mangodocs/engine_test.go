package mangodocs

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const ooTestSecret = "test-only-secret-not-for-production-0123456789"

func ooTestEngine(t *testing.T, base string, limit int64) *OnlyOffice {
	t.Helper()
	o, err := NewOnlyOffice(EngineConfig{InternalURL: base, CallbackBaseURL: "https://docs.example.test", Secret: ooTestSecret, MaxFileBytes: limit})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func ooTestToken(t *testing.T, p map[string]any, secret []byte) string {
	t.Helper()
	token, err := ooSign(p, secret)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func ooTestCallback(t *testing.T, o *OnlyOffice, p map[string]any, mode string) (*http.Request, []byte) {
	t.Helper()
	body := map[string]any{}
	for k, v := range p {
		body[k] = v
	}
	r := httptest.NewRequest(http.MethodPost, "https://docs.example.test/docs/callback", nil)
	if mode == "header" || mode == "both" {
		token := ooTestToken(t, map[string]any{"operation": "callback", "payload": p}, o.outboxSecret)
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if mode == "body" || mode == "both" {
		claims := map[string]any{"operation": "callback"}
		for k, v := range p {
			claims[k] = v
		}
		token := ooTestToken(t, claims, o.outboxSecret)
		if mode == "body" {
			body = map[string]any{"token": token}
		} else {
			body["token"] = token
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return r, b
}

func TestOfficeCallbackAuthenticatedVariants(t *testing.T) {
	o := ooTestEngine(t, "http://office:80", 0)
	for _, mode := range []string{"header", "body", "both"} {
		t.Run(mode, func(t *testing.T) {
			p := map[string]any{"key": "doc-1", "status": 6, "url": "http://office:80/cache/files/data/doc-1_42/output.docx/output.docx", "userdata": "save-1"}
			r, b := ooTestCallback(t, o, p, mode)
			verified, err := o.VerifyCallback(r, b)
			if err != nil || verified["userdata"] != "save-1" || verified["key"] != "doc-1" {
				t.Fatalf("verified=%v err=%v", verified, err)
			}
			if _, ok := verified["token"]; ok {
				t.Fatal("leaked body token")
			}
		})
	}
}

func TestOfficeCallbackRejectsTamperingAndWrongPurpose(t *testing.T) {
	o := ooTestEngine(t, "http://office:80", 0)
	p := map[string]any{"key": "doc-1", "status": 6, "url": "http://office:80/cache/files/doc-1/output.docx"}
	r, b := ooTestCallback(t, o, p, "header")
	if _, err := o.VerifyCallback(r, bytes.Replace(b, []byte("doc-1"), []byte("other"), 1)); err == nil {
		t.Fatal("tampered key accepted")
	}
	if _, err := o.VerifyCallback(r, append(b, []byte(` {}`)...)); err == nil {
		t.Fatal("trailing JSON accepted")
	}
	if _, err := o.VerifyCallback(r, []byte(`{"key":"wrong","key":"doc-1","status":6}`)); err == nil {
		t.Fatal("duplicate keys accepted")
	}
	for _, op := range []string{"download", "command", ""} {
		token := ooTestToken(t, map[string]any{"operation": op, "payload": p}, o.outboxSecret)
		r.Header.Set("Authorization", "Bearer "+token)
		if _, err := o.VerifyCallback(r, b); err == nil {
			t.Fatalf("purpose %q accepted", op)
		}
	}
	token := ooTestToken(t, map[string]any{"operation": "callback", "payload": p, "exp": time.Now().Add(-time.Second).Unix()}, o.outboxSecret)
	r.Header.Set("Authorization", "Bearer "+token)
	if _, err := o.VerifyCallback(r, b); err == nil {
		t.Fatal("expired JWT accepted")
	}
	r.Header.Set("Authorization", "Bearer "+ooTestToken(t, map[string]any{"operation": "callback", "payload": p}, []byte("another-secret")))
	if _, err := o.VerifyCallback(r, b); err == nil {
		t.Fatal("wrong secret accepted")
	}
	r.Header.Del("Authorization")
	if _, err := o.VerifyCallback(r, b); err == nil {
		t.Fatal("unsigned callback accepted")
	}
}

func TestOfficeCallbackDoesNotTrustUnsignedHistory(t *testing.T) {
	o := ooTestEngine(t, "http://office:80", 0)
	p := map[string]any{"key": "doc-1", "status": 2}
	r, _ := ooTestCallback(t, o, p, "header")
	b := []byte(`{"key":"doc-1","status":2,"history":{"user":"forged"}}`)
	got, err := o.VerifyCallback(r, b)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["history"]; ok {
		t.Fatal("unsigned history returned")
	}
	r, b = ooTestCallback(t, o, p, "both")
	r.Header.Set("Authorization", "Bearer "+ooTestToken(t, map[string]any{"operation": "callback", "payload": map[string]any{"key": "doc-2", "status": 2}}, o.outboxSecret))
	if _, err := o.VerifyCallback(r, b); err == nil {
		t.Fatal("conflicting signatures accepted")
	}
}

func TestOfficeJWTRejectsAmbiguousClaimsAndAlgorithm(t *testing.T) {
	signRaw := func(header, claims string) string {
		u := base64.RawURLEncoding.EncodeToString([]byte(header)) + "." + base64.RawURLEncoding.EncodeToString([]byte(claims))
		m := hmac.New(sha256.New, []byte(ooTestSecret))
		m.Write([]byte(u))
		return u + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
	}
	for _, token := range []string{
		signRaw(`{"alg":"HS256"}`, `{"exp":9999999999,"exp":9999999999}`),
		signRaw(`{"alg":"none"}`, `{"exp":9999999999}`),
		signRaw(`{"alg":"HS256","jku":"https://attacker.invalid/keys"}`, `{"exp":9999999999}`),
		signRaw(`{"alg":"HS256"}`, `{"iat":1}`),
		signRaw(`{"alg":"HS256"}`, `{"exp":9999999999,"nbf":9999999998}`),
	} {
		if _, err := ooVerify(token, []byte(ooTestSecret)); err == nil {
			t.Fatal("invalid JWT accepted")
		}
	}
}

func TestOfficeSecretsAreSeparated(t *testing.T) {
	o, err := NewOnlyOffice(EngineConfig{InternalURL: "http://office:80", BrowserSecret: strings.Repeat("b", 32), InboxSecret: strings.Repeat("i", 32), OutboxSecret: strings.Repeat("o", 32)})
	if err != nil {
		t.Fatal(err)
	}
	token, err := o.Sign(map[string]any{"operation": "callback", "payload": map[string]any{"key": "doc-1", "status": 4}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "https://docs.example.test/callback", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	if _, err = o.VerifyCallback(r, []byte(`{"key":"doc-1","status":4}`)); err == nil {
		t.Fatal("browser secret authenticates callback")
	}
}

func TestOfficeDownloadRequiresSignedExactURL(t *testing.T) {
	o := ooTestEngine(t, "http://office:80", 0)
	expected := "https://docs.example.test/docs/source/doc-1?access=opaque"
	r := httptest.NewRequest(http.MethodGet, expected, nil)
	token := ooTestToken(t, map[string]any{"operation": "download", "payload": map[string]any{"url": expected}}, o.outboxSecret)
	r.Header.Set("Authorization", "Bearer "+token)
	if err := o.VerifyDownload(r, expected); err != nil {
		t.Fatal(err)
	}
	r.URL.RawQuery = "access=wrong"
	if err := o.VerifyDownload(r, expected); err == nil {
		t.Fatal("changed source URL accepted")
	}
	r.URL.RawQuery = "access=opaque"
	if err := o.VerifyDownload(r, strings.Replace(expected, "doc-1", "doc-2", 1)); err == nil {
		t.Fatal("different generation accepted")
	}
	r.Header.Set("Authorization", "Bearer "+ooTestToken(t, map[string]any{"operation": "callback", "payload": map[string]any{"url": expected}}, o.outboxSecret))
	if err := o.VerifyDownload(r, expected); err == nil {
		t.Fatal("callback token used for download")
	}
}

func TestOfficeCachePathBoundary(t *testing.T) {
	for _, p := range []string{"/cache/files/doc-1/Editor.bin/Editor.bin", "/cache/files/data/doc-1_1234/output.docx/output.docx", "/cache/files/data/doc-1_1/output.docx/My%20document.docx"} {
		if !validCachePath(p, "doc-1") {
			t.Fatalf("valid cache path denied: %s", p)
		}
	}
	for _, p := range []string{"/cache/files/doc-10/output.docx", "/cache/files/doc-1_other/output.docx", "/cache/files/doc-1_123abc/output.docx", "/cache/files/doc-1/../doc-2/output.docx", "/cache/files/doc-1/%2e%2e/doc-2/output.docx", "/cache/files/doc-1/%252e%252e/output.docx", "/cache/files/doc-1%2fother/output.docx", "/cache/files/doc-1//output.docx", "/command", "/cache/files/doc-1/\\other", "/cache/files/doc-1/output.docx%00"} {
		if validCachePath(p, "doc-1") {
			t.Fatalf("invalid cache path accepted: %s", p)
		}
	}
}

func TestOfficeFetchOriginRedirectAndSizeLimits(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Query().Get("case") {
		case "redirect":
			http.Redirect(w, r, "/cache/files/doc-1/other", http.StatusFound)
		case "large":
			w.Header().Set("Content-Length", "5")
			w.Write([]byte("12345"))
		case "chunked":
			w.(http.Flusher).Flush()
			w.Write([]byte("12345"))
		default:
			w.Write([]byte("1234"))
		}
	}))
	defer server.Close()
	o := ooTestEngine(t, server.URL, 4)
	base := server.URL + "/cache/files/data/doc-1_123/output.docx/output.docx"
	b, err := o.FetchResult(context.Background(), base, "doc-1")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(b)
	b.Close()
	if err != nil || string(data) != "1234" {
		t.Fatalf("data=%q err=%v", data, err)
	}
	for _, q := range []string{"redirect", "large"} {
		if body, err := o.FetchResult(context.Background(), base+"?case="+q, "doc-1"); err == nil {
			body.Close()
			t.Fatalf("accepted %s", q)
		}
	}
	b, err = o.FetchResult(context.Background(), base+"?case=chunked", "doc-1")
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(b)
	b.Close()
	if !errors.Is(err, ErrResultTooLarge) {
		t.Fatalf("chunked oversized result: %v", err)
	}
	before := hits.Load()
	for _, u := range []string{strings.Replace(base, "127.0.0.1", "localhost", 1), base + "#fragment", strings.Replace(base, "/doc-1_123/", "/doc-2_123/", 1), "http://169.254.169.254/cache/files/doc-1/x"} {
		if b, err := o.FetchResult(context.Background(), u, "doc-1"); err == nil {
			b.Close()
			t.Fatalf("unsafe URL accepted: %s", u)
		}
	}
	if hits.Load() != before {
		t.Fatal("rejected URLs reached server")
	}
}

func TestOfficePinnedIPCommandAndHealth(t *testing.T) {
	var code atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthcheck" {
			io.WriteString(w, "true")
			return
		}
		if r.URL.Path != "/command" || r.Method != "POST" {
			t.Error("unexpected engine endpoint")
			w.WriteHeader(404)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var p map[string]string
		if err := json.Unmarshal(b, &p); err != nil {
			t.Error(err)
		}
		claims, err := ooVerify(p["token"], []byte(ooTestSecret))
		if err != nil || claims["operation"] != "command" || claims["key"] != "doc-1" || claims["userdata"] != "save-1" {
			t.Errorf("bad command claims %v %v", claims, err)
		}
		json.NewEncoder(w).Encode(map[string]int32{"error": code.Load()})
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	o, err := NewOnlyOffice(EngineConfig{InternalURL: "http://office.invalid:" + u.Port(), PinnedIP: "127.0.0.1", Secret: ooTestSecret})
	if err != nil {
		t.Fatal(err)
	}
	if !o.Healthy(context.Background()) {
		t.Fatal("health check through pinned IP failed")
	}
	if err = o.Command(context.Background(), "doc-1", "forcesave", "save-1"); err != nil {
		t.Fatal(err)
	}
	code.Store(4)
	if err = o.Command(context.Background(), "doc-1", "forcesave", "save-1"); !errors.Is(err, ErrNoChanges) {
		t.Fatalf("no changes result: %v", err)
	}
	code.Store(-8)
	if err = o.Command(context.Background(), "doc-1", "forcesave", "save-1"); err == nil || errors.Is(err, ErrNoChanges) {
		t.Fatalf("engine failure masked: %v", err)
	}
	if err = o.Command(context.Background(), "doc-1", "deleteForgotten", "save-1"); err == nil {
		t.Fatal("unsupported destructive command accepted")
	}
}

func TestOfficeConfigValidation(t *testing.T) {
	for _, base := range []string{"http://user:pass@office", "file:///office", "https://office/path", "https://office?x=1", "https://office#x"} {
		if _, err := NewOnlyOffice(EngineConfig{InternalURL: base, Secret: ooTestSecret}); err == nil {
			t.Fatalf("invalid origin accepted: %s", base)
		}
	}
	if _, err := NewOnlyOffice(EngineConfig{InternalURL: "http://office:80", Secret: "short"}); err == nil {
		t.Fatal("weak secret accepted")
	}
	if _, err := NewOnlyOffice(EngineConfig{InternalURL: "http://office:80", Secret: ooTestSecret, PinnedIP: "169.254.169.254"}); err == nil {
		t.Fatal("metadata IP accepted")
	}
}
