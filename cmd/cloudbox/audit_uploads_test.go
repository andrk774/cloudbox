package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"testing"

	"github.com/andrk774/cloudbox/internal/antivirus"
	"github.com/andrk774/cloudbox/internal/storage"
)

type auditFixtureScanner struct {
	read string
	err  error
}

func (s *auditFixtureScanner) Scan(_ context.Context, r io.Reader, _ int64) error {
	b, err := io.ReadAll(r)
	s.read = string(b)
	if err != nil {
		return err
	}
	return s.err
}
func TestAuditScansPlaintextAndSkipsE2E(t *testing.T) {
	local, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := storage.NewEncrypted(local, strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	const content = "Synthetic document for an audit"
	const key = "0123456789abcdef"
	if err = encrypted.Put(t.Context(), key, strings.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(content))
	version := auditVersion{ID: "version", Key: key, Digest: hex.EncodeToString(hash[:]), Size: int64(len(content))}
	scanner := &auditFixtureScanner{}
	result := auditVersionContent(t.Context(), encrypted, scanner, version)
	if result.Status != "clean" || scanner.read != content {
		t.Fatalf("expected plaintext scan: %s", result.Status)
	}
	version.E2E = true
	result = auditVersionContent(t.Context(), nil, nil, version)
	if result.Status != "skipped_e2e" {
		t.Fatal("client ciphertext was treated as clean")
	}
	version.E2E = false
	version.Digest = strings.Repeat("0", 64)
	if result = auditVersionContent(t.Context(), encrypted, scanner, version); result.Status != "integrity_error" {
		t.Fatal("changed bytes accepted")
	}
	scanner.err = antivirus.ErrUnavailable
	if result = auditVersionContent(t.Context(), encrypted, scanner, version); result.Status != "scan_error" {
		t.Fatal("unavailable scanner accepted")
	}
	scanner.err = antivirus.ErrRejected
	if result = auditVersionContent(t.Context(), encrypted, scanner, version); result.Status != "rejected" {
		t.Fatal("scanner alert accepted")
	}
	version.Size = antivirus.MaxBytes + 1
	if result = auditVersionContent(t.Context(), nil, nil, version); result.Status != "skipped_limit" {
		t.Fatal("oversized file accepted")
	}
	// The operator audit never deletes or quarantines an existing version.
	blob, err := encrypted.Get(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer blob.Close()
	body, _ := io.ReadAll(blob)
	if string(body) != content {
		t.Fatal("audit altered stored bytes")
	}
}
