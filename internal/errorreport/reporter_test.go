package errorreport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReporterMetadataAndNoRedirect(t *testing.T) {
	var redirectHits atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirectHits.Add(1) }))
	defer destination.Close()
	received := make(chan Envelope, 2)
	sender := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cloudbox."+strings.Repeat("a", 64) {
			t.Error("wrong producer header")
		}
		var e Envelope
		if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
			t.Error(err)
		}
		received <- e
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer sender.Close()
	keyfile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyfile, []byte(strings.Repeat("a", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MANGO_ENV", "TEST")
	t.Setenv("MANGO_ERROR_TRACKER_URL", sender.URL+"/api/v1/error-ingest")
	t.Setenv("MANGO_ERROR_TRACKER_KEY_FILE", keyfile)
	reporter := NewFromEnv("cloudbox")
	if reporter == nil {
		t.Fatal("reporter not configured")
	}
	defer reporter.Close()
	logger := slog.New(Handler{Next: slog.NewTextHandler(io.Discard, nil), Reporter: reporter}).With("user", "private@example.test").WithGroup("private-group")
	logger.ErrorContext(context.Background(), "private request body", "error", errors.New("private error message"), "token", "private-token")
	select {
	case e := <-received:
		raw, _ := json.Marshal(e)
		if strings.Contains(string(raw), "private") || strings.Contains(string(raw), "@example") {
			t.Fatal("private data in telemetry")
		}
		if e.Source != "worker" || e.Event.Type != "*errors.errorString" || len(e.Event.Frames) > 12 {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no metadata delivered")
	}
	reporter.Close()
	if redirectHits.Load() != 0 {
		t.Fatal("reporter followed redirect")
	}
}

func TestReporterRejectsUnconfiguredAndNonApprovedDestination(t *testing.T) {
	t.Setenv("MANGO_ENV", "PRODUCTION")
	for _, endpoint := range []string{"", "http://127.0.0.1/api/v1/error-ingest", "https://example.test/api/v1/error-ingest", "https://social.mangoecosystem.ru/api/v1/error-ingest?private=value"} {
		t.Setenv("MANGO_ERROR_TRACKER_URL", endpoint)
		if r := NewFromEnv("cloudbox"); r != nil {
			r.Close()
			t.Fatal("unexpected reporter")
		}
	}
	var nilReporter *Reporter
	nilReporter.Report("worker", Event{})
	nilReporter.Close()
}

func TestReporterQueueDoesNotBlock(t *testing.T) {
	r := &Reporter{queue: make(chan Envelope, 32)}
	done := make(chan struct{})
	go func() {
		for range 10000 {
			r.Report("worker", Event{Type: "Error"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("bounded queue blocked producer")
	}
	if len(r.queue) != 32 {
		t.Fatal("queue size", len(r.queue))
	}
}
