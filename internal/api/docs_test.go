package api

import (
	"github.com/andrk774/cloudbox/internal/mangodocs"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestDocsDirectoryServesOwnIndex(t *testing.T) {
	s := &Server{Web: fstest.MapFS{"index.html": {Data: []byte("CloudBox root")}, "docs/index.html": {Data: []byte("Mango Docs shell")}}}
	w := httptest.NewRecorder()
	s.static().ServeHTTP(w, httptest.NewRequest("GET", "/docs/", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Mango Docs shell") {
		t.Fatalf("wrong shell: %d %s", w.Code, w.Body.String())
	}
}
func TestDocsRoutesDoNotConflictWithRoot(t *testing.T) {
	s := &Server{Docs: &mangodocs.Service{}, Web: fstest.MapFS{}}
	// Regression: methodless engine wildcard conflicted with GET / during real startup.
	s.Handler()
}
