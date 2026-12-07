package connections

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConnectionRedirectNeverReceivesCredential(t *testing.T) {
	called := false
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer dst.Close()
	src := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dst.URL, 302) }))
	defer src.Close()
	c := Client{Provider: Provider{ID: "socialnet", BaseURL: src.URL}, HTTP: src.Client(), Token: "secret"}
	if _, _, err := c.Me(context.Background()); err == nil || called {
		t.Fatal("redirect forwarded")
	}
}
func TestConnectionSocialPaginationAndEncryptedContent(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer delegated" {
			t.Error("missing server credential")
		}
		switch r.URL.Path {
		case "/api/v1/users/9007199254740993/friends":
			if r.URL.Query().Get("after") != "41" {
				t.Error("cursor lost")
			}
			w.Write([]byte(`{"items":[{"id":9007199254740995,"first_name":"Test","last_name":"Friend","username":"friend"}],"next_cursor":9007199254740995}`))
		case "/api/v1/conversations/2/messages":
			w.Write([]byte(`{"items":[{"id":3,"sender_id":9007199254740993,"body":"must not show","encrypted":true,"ciphertext":"not public","created_at":"2026-01-01T00:00:00Z"}],"next_cursor":3}`))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	c := Client{Provider: Provider{ID: "socialnet", BaseURL: srv.URL}, HTTP: srv.Client(), Token: "delegated", UserID: "9007199254740993"}
	p, e := c.Contacts(context.Background(), "41")
	if e != nil || len(p.Items) != 1 || p.Items[0].ID != "9007199254740995" || p.Next != "9007199254740995" {
		t.Fatalf("pagination precision: %+v %v", p, e)
	}
	m, e := c.Messages(context.Background(), "2", "")
	b, _ := json.Marshal(m)
	if e != nil || !m.Items[0].Mine || strings.Contains(string(b), "must not show") || strings.Contains(string(b), "not public") {
		t.Fatal("encrypted content exposed")
	}
	if _, e = c.Messages(context.Background(), "../admin", ""); e == nil {
		t.Fatal("path injection accepted")
	}
}
func TestConnectionSendUsesIdempotencyAndNoArbitraryAPI(t *testing.T) {
	for _, provider := range []string{"socialnet", "messenger"} {
		t.Run(provider, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in map[string]string
				json.NewDecoder(r.Body).Decode(&in)
				field := "client_id"
				if provider == "messenger" {
					field = "clientMsgId"
				}
				if in[field] != "stable-id" || in["body"] != "text" {
					t.Error("request ID lost")
				}
				w.Write([]byte(`{}`))
			}))
			defer srv.Close()
			c := Client{Provider: Provider{ID: provider, BaseURL: srv.URL}, HTTP: srv.Client()}
			if e := c.Send(context.Background(), "2", "text", "stable-id"); e != nil {
				t.Fatal(e)
			}
		})
	}
	for _, u := range []string{"http://example.com", "https://user:pass@example.com", "https://example.com/api", "https://example.com/?x=1"} {
		if ValidBase(u) {
			t.Fatal("unsafe origin", u)
		}
	}
}
