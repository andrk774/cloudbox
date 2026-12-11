package files

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestDownloadMetadataPinsRequestedVersion(t *testing.T) {
	s, owner, stranger := docsTestService(t)
	ctx := context.Background()
	first, err := s.Write(ctx, owner, nil, "integrity.txt", strings.NewReader("first"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Write(ctx, owner, nil, first.Name, strings.NewReader("a longer second version"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ version, text, expected string }{
		{"", "a longer second version", *second.VersionID},
		{*first.VersionID, "first", *first.VersionID},
	} {
		blob, node, err := s.Open(ctx, owner, first.ID, tc.version)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(blob)
		blob.Close()
		if err != nil || string(data) != tc.text {
			t.Fatalf("content: %q %v", data, err)
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(data))
		if node.Size != int64(len(data)) || node.SHA256 != digest || node.VersionID == nil || *node.VersionID != tc.expected {
			t.Fatalf("metadata does not describe the requested content: %#v", node)
		}
	}
	if blob, _, err := s.Open(ctx, stranger, first.ID, *first.VersionID); err == nil {
		blob.Close()
		t.Fatal("another account could read a private version")
	}
}
