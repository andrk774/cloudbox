package ai

import (
	"context"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestGatewaySecureTransport(t *testing.T) {
	t.Setenv("CB_AI_GATEWAY_SOCKET", "")
	t.Setenv("CB_AI_GATEWAY_KEY_FILE", "")
	cfg := Settings{Mode: "gateway"}
	for _, tc := range []struct {
		endpoint string
		valid    bool
	}{
		{"http://example.test/v1", false},
		{"http://127.0.0.1.example.test/v1", false},
		{"http://[::]/v1", false},
		{"http://[::1]/v1", true},
		{"http://127.0.0.1:8099/v1", true},
		{"http://localhost:8099/v1", true},
		{"https://example.test/v1", true},
		{"https://user@example.test/v1", false},
	} {
		t.Setenv("CB_AI_GATEWAY_URL", tc.endpoint)
		if _, err := Endpoint(cfg); (err == nil) != tc.valid {
			t.Errorf("wrong gateway policy for %s", tc.endpoint)
		}
	}
	t.Setenv("CB_AI_GATEWAY_URL", "http://gateway.test/v1")
	t.Setenv("CB_AI_GATEWAY_SOCKET", "/run/test.sock")
	if _, err := Endpoint(cfg); err == nil {
		t.Error("socket must require managed credentials")
	}
	t.Setenv("CB_AI_GATEWAY_KEY_FILE", "managed")
	t.Setenv("CB_AI_GATEWAY_SOCKET", "relative.sock")
	if _, err := Endpoint(cfg); err == nil {
		t.Error("relative socket accepted")
	}
}

func TestGatewayUnixTransport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/status" {
			t.Error("unexpected path")
		}
		io.WriteString(w, "local")
	})}
	go server.Serve(ln)
	defer server.Close()
	t.Setenv("CB_AI_GATEWAY_SOCKET", path)
	t.Setenv("CB_AI_GATEWAY_KEY_FILE", "managed")
	t.Setenv("CB_AI_GATEWAY_URL", "http://gateway.invalid/v1")
	cfg := Settings{Mode: "gateway"}
	base, err := Endpoint(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := cfg.httpClient(time.Second).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(resp.Body)
	if err != nil || string(content) != "local" {
		t.Fatal("did not use the local gateway")
	}
}
