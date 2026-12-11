package mangodocs

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ErrNoChanges means that forcesave found no new changes; it is not a new version.
var ErrNoChanges = errors.New("office engine: no changes")
var ErrResultTooLarge = errors.New("office engine: result exceeds size limit")

type EngineConfig struct {
	InternalURL, CallbackBaseURL, Secret string
	// Separate keys prevent reuse of a browser token on server-to-server APIs.
	BrowserSecret, InboxSecret, OutboxSecret string
	// PinnedIP is optional. Without it, the configured engine is resolved once,
	// and the selected address is retained for the lifetime of the adapter.
	PinnedIP     string
	MaxFileBytes int64
}

type OnlyOffice struct {
	origin                                   *url.URL
	callbackBase                             *url.URL
	browserSecret, inboxSecret, outboxSecret []byte
	client                                   *http.Client
	maxFileBytes                             int64
}

func NewOnlyOffice(cfg EngineConfig) (*OnlyOffice, error) {
	origin, err := ooOrigin(cfg.InternalURL)
	if err != nil {
		return nil, fmt.Errorf("office internal URL: %w", err)
	}
	var callbackBase *url.URL
	if cfg.CallbackBaseURL != "" {
		callbackBase, err = url.Parse(cfg.CallbackBaseURL)
		if err != nil || callbackBase.User != nil || callbackBase.Host == "" || (callbackBase.Scheme != "http" && callbackBase.Scheme != "https") || callbackBase.RawQuery != "" || callbackBase.Fragment != "" {
			return nil, errors.New("office callback base URL is invalid")
		}
	}
	secrets := []*string{&cfg.BrowserSecret, &cfg.InboxSecret, &cfg.OutboxSecret}
	for _, key := range secrets {
		if *key == "" {
			*key = cfg.Secret
		}
		if len(*key) < 32 {
			return nil, errors.New("office JWT secrets must contain at least 32 bytes")
		}
	}
	if cfg.MaxFileBytes <= 0 {
		cfg.MaxFileBytes = 100 << 20
	}
	var pinned net.IP
	if cfg.PinnedIP != "" {
		pinned = net.ParseIP(cfg.PinnedIP)
		if !ooDialableIP(pinned) {
			return nil, errors.New("office pinned IP is invalid")
		}
	}
	var mu sync.Mutex
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy: nil, DisableCompression: true,
		TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout: 60 * time.Second, MaxIdleConns: 8, MaxIdleConnsPerHost: 4,
	}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || !strings.EqualFold(host, origin.Hostname()) || port != ooPort(origin) {
			return nil, errors.New("office dial target denied")
		}
		mu.Lock()
		if pinned == nil {
			ips, resolveErr := net.DefaultResolver.LookupIPAddr(ctx, host)
			if resolveErr != nil {
				mu.Unlock()
				return nil, errors.New("office name resolution failed")
			}
			for _, ip := range ips {
				if ooDialableIP(ip.IP) {
					pinned = append(net.IP(nil), ip.IP...)
					break
				}
			}
		}
		ip := append(net.IP(nil), pinned...)
		mu.Unlock()
		if ip == nil {
			return nil, errors.New("office resolved no permitted address")
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}
	o := &OnlyOffice{origin: origin, callbackBase: callbackBase, browserSecret: []byte(cfg.BrowserSecret), inboxSecret: []byte(cfg.InboxSecret), outboxSecret: []byte(cfg.OutboxSecret), maxFileBytes: cfg.MaxFileBytes}
	o.client = &http.Client{Transport: transport, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("office redirects are forbidden") }}
	return o, nil
}

func ooDialableIP(ip net.IP) bool {
	return ip != nil && !ip.IsUnspecified() && !ip.IsMulticast() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast()
}

func ooOrigin(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(u.Host, "\\\r\n\t") {
		return nil, errors.New("expected an HTTP(S) origin without credentials or path")
	}
	u.Path = ""
	return u, nil
}

func ooPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

func (o *OnlyOffice) Sign(payload map[string]any) (string, error) {
	claims := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		claims[k] = v
	}
	claims["exp"] = time.Now().Add(2 * time.Hour).Unix()
	return ooSign(claims, o.browserSecret)
}

func ooSign(payload map[string]any, secret []byte) (string, error) {
	claims := make(map[string]any, len(payload)+2)
	for k, v := range payload {
		claims[k] = v
	}
	if _, ok := claims["iat"]; !ok {
		claims["iat"] = time.Now().Unix()
	}
	if _, ok := claims["exp"]; !ok {
		claims["exp"] = time.Now().Add(5 * time.Minute).Unix()
	}
	b, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	h := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	unsigned := h + "." + base64.RawURLEncoding.EncodeToString(b)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(unsigned))
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// ooDecodeJSON rejects duplicate keys recursively: ambiguous signed JSON must
// not be interpreted differently by the engine and by the storage backend.
func ooDecodeJSON(b []byte) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	var walk func() error
	walk = func() error {
		t, err := d.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('{'):
			seen := map[string]bool{}
			for d.More() {
				key, e := d.Token()
				if e != nil {
					return e
				}
				s, ok := key.(string)
				if !ok || seen[s] {
					return errors.New("duplicate JSON key")
				}
				seen[s] = true
				if e = walk(); e != nil {
					return e
				}
			}
			end, e := d.Token()
			if e != nil || end != json.Delim('}') {
				return errors.New("invalid JSON object")
			}
		case json.Delim('['):
			for d.More() {
				if err := walk(); err != nil {
					return err
				}
			}
			end, e := d.Token()
			if e != nil || end != json.Delim(']') {
				return errors.New("invalid JSON array")
			}
		case json.Delim('}'), json.Delim(']'):
			return errors.New("invalid JSON delimiter")
		}
		return nil
	}
	if err := walk(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("trailing JSON data")
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil || out == nil {
		return nil, errors.New("expected JSON object")
	}
	return out, nil
}

func ooVerify(token string, secret []byte) (map[string]any, error) {
	if len(token) == 0 || len(token) > 256<<10 {
		return nil, errors.New("invalid office token length")
	}
	p := strings.Split(token, ".")
	if len(p) != 3 {
		return nil, errors.New("invalid office token")
	}
	header, err := base64.RawURLEncoding.Strict().DecodeString(p[0])
	if err != nil {
		return nil, errors.New("invalid office token header")
	}
	h, err := ooDecodeJSON(header)
	if err != nil || h["alg"] != "HS256" {
		return nil, errors.New("office token algorithm denied")
	}
	for key := range h {
		if key != "alg" && key != "typ" {
			return nil, errors.New("unsupported office token header")
		}
	}
	if typ, ok := h["typ"]; ok && typ != "JWT" {
		return nil, errors.New("invalid office token type")
	}
	sig, err := base64.RawURLEncoding.Strict().DecodeString(p[2])
	if err != nil {
		return nil, errors.New("invalid office signature")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(p[0] + "." + p[1]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, errors.New("invalid office signature")
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(p[1])
	if err != nil {
		return nil, errors.New("invalid office claims")
	}
	claims, err := ooDecodeJSON(b)
	if err != nil {
		return nil, errors.New("invalid office claims")
	}
	now := float64(time.Now().Unix())
	exp, ok := claims["exp"].(float64)
	if !ok || exp != float64(int64(exp)) || exp <= now {
		return nil, errors.New("office token is expired or missing expiration")
	}
	if v, exists := claims["nbf"]; exists {
		nbf, ok := v.(float64)
		if !ok || nbf != float64(int64(nbf)) || nbf > now {
			return nil, errors.New("office token is not yet valid")
		}
	}
	if v, exists := claims["iat"]; exists {
		iat, ok := v.(float64)
		if !ok || iat != float64(int64(iat)) || iat > now+5 {
			return nil, errors.New("office token issued in future")
		}
	}
	return claims, nil
}

func ooHeaderToken(r *http.Request) (string, error) {
	values := r.Header.Values("Authorization")
	if len(values) == 0 {
		return "", nil
	}
	if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") || strings.ContainsAny(strings.TrimPrefix(values[0], "Bearer "), " ,\t\r\n") {
		return "", errors.New("invalid office authorization header")
	}
	return strings.TrimPrefix(values[0], "Bearer "), nil
}

func ooPayload(claims map[string]any, operation string, header bool) (map[string]any, error) {
	if claims["operation"] != operation {
		return nil, errors.New("wrong office token operation")
	}
	if header {
		p, ok := claims["payload"].(map[string]any)
		if !ok {
			return nil, errors.New("office header token requires payload")
		}
		return p, nil
	}
	p := make(map[string]any, len(claims))
	for k, v := range claims {
		if k != "operation" && k != "exp" && k != "iat" && k != "nbf" {
			p[k] = v
		}
	}
	return p, nil
}

// VerifyCallback returns only authenticated data. Callers must use this map,
// not parse the unsigned request body again. A legacy header can omit history;
// this unsigned metadata is deliberately discarded.
func (o *OnlyOffice) VerifyCallback(r *http.Request, body []byte) (map[string]any, error) {
	if r.Method != http.MethodPost || len(body) > 2<<20 {
		return nil, errors.New("invalid office callback request")
	}
	actual, err := ooDecodeJSON(body)
	if err != nil {
		return nil, err
	}
	headerToken, err := ooHeaderToken(r)
	if err != nil {
		return nil, err
	}
	bodyToken, hasBodyToken := actual["token"].(string)
	if _, exists := actual["token"]; exists && !hasBodyToken {
		return nil, errors.New("invalid office body token")
	}
	var signed map[string]any
	if hasBodyToken {
		claims, e := ooVerify(bodyToken, o.outboxSecret)
		if e != nil {
			return nil, e
		}
		signed, e = ooPayload(claims, "callback", false)
		if e != nil {
			return nil, e
		}
	}
	if headerToken != "" {
		claims, e := ooVerify(headerToken, o.outboxSecret)
		if e != nil {
			return nil, e
		}
		hp, e := ooPayload(claims, "callback", true)
		if e != nil {
			return nil, e
		}
		if signed == nil {
			signed = hp
		} else {
			for k, v := range hp {
				if !reflect.DeepEqual(signed[k], v) {
					return nil, errors.New("office callback tokens disagree")
				}
			}
		}
	}
	if signed == nil {
		return nil, errors.New("office callback signature required")
	}
	for k, v := range actual {
		if k == "token" {
			continue
		}
		if !hasBodyToken && k == "history" {
			if _, ok := signed[k]; !ok {
				continue
			}
		}
		if !reflect.DeepEqual(signed[k], v) {
			return nil, errors.New("office callback body differs from signed payload")
		}
	}
	if !hasBodyToken {
		for k := range signed {
			if _, ok := actual[k]; !ok {
				return nil, errors.New("office callback body is incomplete")
			}
		}
	}
	key, ok := signed["key"].(string)
	if !ok || !ooValidKey(key) {
		return nil, errors.New("invalid office document key")
	}
	status, ok := signed["status"].(float64)
	if !ok || (status != 1 && status != 2 && status != 3 && status != 4 && status != 6 && status != 7) {
		return nil, errors.New("invalid office callback status")
	}
	return signed, nil
}

func (o *OnlyOffice) VerifyDownload(r *http.Request, expectedURL string) error {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return errors.New("invalid office download method")
	}
	u, err := url.Parse(expectedURL)
	if err != nil || u.User != nil || u.Fragment != "" || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("invalid expected office download URL")
	}
	if o.callbackBase != nil && (u.Scheme != o.callbackBase.Scheme || !strings.EqualFold(u.Host, o.callbackBase.Host) || !strings.HasPrefix(u.Path, strings.TrimRight(o.callbackBase.Path, "/")+"/")) {
		return errors.New("office download outside callback base")
	}
	if r.URL.EscapedPath() != u.EscapedPath() || r.URL.RawQuery != u.RawQuery {
		return errors.New("office download URL mismatch")
	}
	token, err := ooHeaderToken(r)
	if err != nil {
		return err
	}
	claims, err := ooVerify(token, o.outboxSecret)
	if err != nil {
		return err
	}
	payload, err := ooPayload(claims, "download", true)
	if err != nil {
		return err
	}
	if payload["url"] != expectedURL {
		return errors.New("office signed download URL mismatch")
	}
	return nil
}

var ooKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
var ooDigitsPattern = regexp.MustCompile(`^[0-9]{1,20}$`)

func ooValidKey(key string) bool { return ooKeyPattern.MatchString(key) && key != "." && key != ".." }

// validCachePath accepts the filesystem storage layout, including the assembly
// task's random numeric suffix. It must not accept a different key that merely
// begins with the requested one. Public proxy prefixes are removed by caller.
func validCachePath(path, key string) bool {
	lower := strings.ToLower(path)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
		return false
	}
	decoded, err := url.PathUnescape(path)
	if err != nil {
		return false
	}
	path = decoded
	if !ooValidKey(key) || strings.ContainsAny(path, "\\%\x00\r\n") || !strings.HasPrefix(path, "/cache/files/") {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(path, "/cache/files/"), "/")
	if len(parts) > 0 && parts[0] == "data" {
		parts = parts[1:]
	}
	if len(parts) < 2 {
		return false
	}
	folder := parts[0]
	if folder != key && !(strings.HasPrefix(folder, key+"_") && ooDigitsPattern.MatchString(strings.TrimPrefix(folder, key+"_"))) {
		return false
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return false
		}
	}
	return true
}

func (o *OnlyOffice) Command(ctx context.Context, key, command, userdata string) error {
	if !ooValidKey(key) {
		return errors.New("invalid office document key")
	}
	if command != "forcesave" && command != "info" && command != "drop" {
		return errors.New("office command denied")
	}
	payload := map[string]any{"c": command, "key": key, "operation": "command"}
	if userdata != "" {
		if len(userdata) > 1024 {
			return errors.New("office userdata too large")
		}
		payload["userdata"] = userdata
	}
	token, err := ooSign(payload, o.inboxSecret)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"token": token})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.origin.String()+"/command", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.client.Do(req)
	if err != nil {
		return errors.New("office command request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("office command HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(b) > 65536 {
		return errors.New("invalid office command response")
	}
	result, err := ooDecodeJSON(b)
	if err != nil {
		return errors.New("invalid office command response")
	}
	code, ok := result["error"].(float64)
	if !ok || code != float64(int64(code)) {
		return errors.New("office command response missing error code")
	}
	if code == 4 && command == "forcesave" {
		return ErrNoChanges
	}
	if code != 0 {
		return fmt.Errorf("office command error %d", int64(code))
	}
	return nil
}

func (o *OnlyOffice) FetchResult(ctx context.Context, rawURL, key string) (io.ReadCloser, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.User != nil || u.Fragment != "" || u.Opaque != "" || u.Scheme != o.origin.Scheme || !strings.EqualFold(u.Host, o.origin.Host) || !validCachePath(u.EscapedPath(), key) {
		return nil, errors.New("office result URL denied")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("invalid office result request")
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, errors.New("office result request failed")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("office result HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > o.maxFileBytes {
		resp.Body.Close()
		return nil, ErrResultTooLarge
	}
	if enc := resp.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		resp.Body.Close()
		return nil, errors.New("compressed office result denied")
	}
	return &ooLimitedBody{body: resp.Body, remaining: o.maxFileBytes}, nil
}

type ooLimitedBody struct {
	body      io.ReadCloser
	remaining int64
	failed    bool
}

func (b *ooLimitedBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.failed {
		return 0, ErrResultTooLarge
	}
	if b.remaining == 0 {
		var probe [1]byte
		n, err := b.body.Read(probe[:])
		if n > 0 {
			b.failed = true
			return 0, ErrResultTooLarge
		}
		return 0, err
	}
	if int64(len(p)) > b.remaining {
		p = p[:int(b.remaining)]
	}
	n, err := b.body.Read(p)
	b.remaining -= int64(n)
	return n, err
}
func (b *ooLimitedBody) Close() error { return b.body.Close() }

func (o *OnlyOffice) Healthy(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.origin.String()+"/healthcheck", nil)
	if err != nil {
		return false
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
	return err == nil && strings.TrimSpace(string(b)) == "true"
}
