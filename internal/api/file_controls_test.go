package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// Exercise the actual router and middleware in memory, without a listener,
// production secrets, or any dependency on a login provider.
func TestFileToolRequestGuards(t *testing.T) {
	s := &Server{Web: fstest.MapFS{}}
	s.Cfg.PublicURL = "https://cloud.example"
	handler := s.Handler()
	for _, tc := range []struct {
		method, path, origin string
		status               int
	}{
		{"POST", "/api/similar-photos", "https://unrelated.example", 403},
		{"POST", "/api/files/upload", "https://unrelated.example", 403},
		{"POST", "/api/similar-photos", s.Cfg.PublicURL, 401},
		{"POST", "/api/files/upload", s.Cfg.PublicURL, 401},
		{"GET", "/api/files/11111111-1111-4111-8111-111111111111/scan-page", "", 401},
	} {
		r := httptest.NewRequest(tc.method, s.Cfg.PublicURL+tc.path, strings.NewReader("{}"))
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status || w.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("%s %s: got status %d and headers %v", tc.method, tc.path, w.Code, w.Header())
		}
	}
}

func TestPhotoSelectionContract(t *testing.T) {
	const first = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	idList := func(count int) string {
		ids := make([]string, count)
		for i := range ids {
			ids[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
		}
		data, err := json.Marshal(map[string]any{"ids": ids})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for _, tc := range []struct {
		body string
		want int
	}{
		{"{}", 0}, {`{"ids":[]}`, 0}, {idList(2), 2}, {idList(60), 60},
		{"null", -1}, {`{"ids":null}`, -1}, {`{"selection":[]}`, -1},
		{`{"ids":[],"ids":[]}`, -1}, {"{} {}", -1}, {idList(1), -1}, {idList(61), -1},
		{fmt.Sprintf(`{"ids":["%s","%s"]}`, first, strings.ToUpper(first)), -1},
		{fmt.Sprintf(`{"ids":["%s","other"]}`, first), -1},
		{"{}" + strings.Repeat(" ", 8190), 0}, {"{}" + strings.Repeat(" ", 8191), -1},
	} {
		r := httptest.NewRequest("POST", "/api/similar-photos", strings.NewReader(tc.body))
		ids, ok := photoSelection(http.MaxBytesReader(httptest.NewRecorder(), r.Body, 8192))
		if ok != (tc.want >= 0) || (ok && len(ids) != tc.want) {
			t.Fatalf("input %.48q: ok=%v count=%d want=%d", tc.body, ok, len(ids), tc.want)
		}
	}
}
