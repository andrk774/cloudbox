package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiagnosticContract(t *testing.T) {
	valid := `{"source":"web","event":{"type":"TypeError","component":"web","frames":["/web/app.js:1:2"]}}`
	if _, err := decodeDiagnostic(strings.NewReader(valid)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		valid + ` {}`,
		`{"source":"web","event":{"type":"TypeError","component":"web","frames":[],"message":"private text"}}`,
		`{"source":"worker","event":{"type":"Error","component":"web","frames":[]}}`,
		`{"source":"web","event":{"type":"Error","component":"web","frames":["/private/file.txt"]}}`,
	} {
		if _, err := decodeDiagnostic(strings.NewReader(raw)); err == nil {
			t.Fatal("invalid diagnostic payload accepted")
		}
	}
	recorder := httptest.NewRecorder()
	reader := http.MaxBytesReader(recorder, io.NopCloser(strings.NewReader(strings.Repeat(" ", 8193)+valid)), 8192)
	if _, err := decodeDiagnostic(reader); err == nil {
		t.Fatal("unbounded diagnostic payload")
	}
}
