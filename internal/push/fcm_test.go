package push

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFCMOpaquePayload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Fatal("json")
		}
		message := body["message"].(map[string]any)
		if message["notification"] != nil {
			t.Fatal("private notification payload")
		}
		data := message["data"].(map[string]any)
		if data["binding"] != "binding" || data["notification_id"] != "17" || len(data) != 3 {
			t.Fatal(data)
		}
		w.Write([]byte(`{"name":"accepted"}`))
	}))
	defer server.Close()
	s := Sender{Client: server.Client(), Endpoint: server.URL}
	if err := s.Send(context.Background(), "token", "binding", 17, false); err != nil {
		t.Fatal(err)
	}
}
func TestFCMExpiredTokenAndRedactedError(t *testing.T) {
	body := `{"error":{"details":[{"errorCode":"UNREGISTERED"}]}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404); w.Write([]byte(body)) }))
	defer server.Close()
	s := Sender{Client: server.Client(), Endpoint: server.URL}
	if !errors.Is(s.Send(context.Background(), "private-token", "binding", 0, true), ErrUnregistered) {
		t.Fatal("expired token retained")
	}
	body = "secret-google-error-body"
	err := s.Send(context.Background(), "private-token", "binding", 0, true)
	if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "private-token") {
		t.Fatal("error leaked response")
	}
}
