package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDocumentAIDisabledWithoutCompleteConfiguration(t *testing.T) {
	t.Setenv("CB_AI_ENABLED", "true")
	t.Setenv("CB_AI_API_KEY", "")
	t.Setenv("CB_AI_MODEL", "test-model")
	if loadDocumentAI().Enabled {
		t.Fatal("enabled without key")
	}
	t.Setenv("CB_AI_API_KEY", "test-secret")
	for _, url := range []string{"http://example.test/v1", "https://user:secret@example.test/v1", "https://example.test/v1?secret=x"} {
		t.Setenv("CB_AI_BASE_URL", url)
		if loadDocumentAI().Enabled {
			t.Fatal("unsafe origin accepted")
		}
	}
	t.Setenv("CB_AI_BASE_URL", "https://example.test/v1")
	if !loadDocumentAI().Enabled {
		t.Fatal("valid configuration rejected")
	}
	rr := httptest.NewRecorder()
	(&Server{}).documentAIStatus(rr, httptest.NewRequest("GET", "/api/ai/status", nil))
	if strings.Contains(rr.Body.String(), "test-secret") {
		t.Fatal("key exposed")
	}
}

func TestDocumentAIRequestAndProviderErrors(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Error("request contract")
		}
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		if json.Unmarshal(body, &payload) != nil {
			t.Fatal("invalid request")
		}
		if payload["max_tokens"] != float64(1200) || payload["stream"] != false || strings.Contains(string(body), "test-secret") {
			t.Error("request leaked key or missed bounds")
		}
		if !strings.Contains(string(body), "test document") {
			t.Error("missing document")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"Document answer"}}]}`)
	}))
	defer server.Close()
	answer, err := askDocument(context.Background(), server.Client(), documentAI{URL: server.URL, Key: "test-secret", Model: "test"}, "file.txt", "test document", "summarize")
	if err != nil || answer != "Document answer" {
		t.Fatalf("request failed: %v", err)
	}
	bad := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		io.WriteString(w, "secret-from-provider")
	}))
	defer bad.Close()
	_, err = askDocument(context.Background(), bad.Client(), documentAI{URL: bad.URL}, "file.txt", "text", "question")
	if err == nil || strings.Contains(err.Error(), "secret-from-provider") {
		t.Fatal("provider error leaked")
	}
}
