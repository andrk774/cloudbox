package storage

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func s3Fixture(t *testing.T, get http.HandlerFunc) *S3 {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
			t.Error("missing signature")
		}
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", "10")
			return
		}
		get(w, r)
	}))
	t.Cleanup(server.Close)
	s, err := NewS3(server.URL, "test", "bucket", "key", "secret", true)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestS3SeekReadsCorrectBytes(t *testing.T) {
	const data = "0123456789"
	s := s3Fixture(t, func(w http.ResponseWriter, r *http.Request) {
		var start int
		fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &start)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-9/10", start))
		w.Header().Set("Content-Length", fmt.Sprint(10-start))
		w.WriteHeader(206)
		io.WriteString(w, data[start:])
	})
	b, err := s.Get(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err = b.Seek(4, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(b)
	if err != nil || string(got) != "456789" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err = b.Seek(0, 99); err == nil {
		t.Fatal("invalid whence accepted")
	}
	if _, err = b.Seek(-2, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	got, err = io.ReadAll(b)
	if err != nil || string(got) != "89" {
		t.Fatalf("got %q, %v", got, err)
	}
	b.Close()
	if _, err = b.Read(make([]byte, 1)); err == nil {
		t.Fatal("read after close accepted")
	}
}

func TestS3RejectsIgnoredOrWrongRange(t *testing.T) {
	for _, status := range []int{200, 206} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			s := s3Fixture(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Range", "bytes 0-9/10")
				w.WriteHeader(status)
				io.WriteString(w, "0123456789")
			})
			b, err := s.Get(context.Background(), "x")
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			b.Seek(5, io.SeekStart)
			if _, err = io.ReadAll(b); err == nil {
				t.Fatal("wrong range accepted")
			}
		})
	}
}

func TestS3TruncatedResponseFailsWithoutRetryLoop(t *testing.T) {
	calls := 0
	s := s3Fixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Range", "bytes 0-9/10")
		w.WriteHeader(206)
		w.(http.Flusher).Flush()
		io.WriteString(w, "123")
	})
	b, err := s.Get(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err = io.ReadAll(b); err != io.ErrUnexpectedEOF {
		t.Fatalf("expected unexpected EOF, got %v", err)
	}
	if _, err = b.Read(make([]byte, 1)); err != io.ErrUnexpectedEOF {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("retried %d times", calls)
	}
}

func TestS3RequiresObjectLength(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer server.Close()
	s, _ := NewS3(server.URL, "test", "bucket", "key", "secret", true)
	if _, err := s.Get(context.Background(), "x"); err == nil {
		t.Fatal("missing Content-Length accepted")
	}
}
