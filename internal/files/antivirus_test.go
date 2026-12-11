package files

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/andrk774/cloudbox/internal/antivirus"
)

func TestUnavailableScannerLeavesNoUploadSpool(t *testing.T) {
	t.Setenv("MANGO_ANTIVIRUS_MODE", "required")
	t.Setenv("MANGO_ANTIVIRUS_ADDR", "127.0.0.1:1")
	s := Service{TmpDir: t.TempDir(), MaxUpload: 1024}
	_, err := s.spool(context.Background(), strings.NewReader("harmless"), "example.txt")
	if !errors.Is(err, antivirus.ErrUnavailable) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(s.TmpDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("quarantine leaked: %v %v", entries, err)
	}
}
