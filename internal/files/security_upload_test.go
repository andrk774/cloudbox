package files

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/andrk774/cloudbox/internal/antivirus"
	"github.com/andrk774/cloudbox/internal/storage"
)

func TestUploadBoundToCheckedBytes(t *testing.T) {
	t.Setenv("MANGO_ENV", "TEST")
	t.Setenv("MANGO_ANTIVIRUS_MODE", "disabled")
	st, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{St: st, TmpDir: t.TempDir(), MaxUpload: 4}
	ctx := t.Context()
	sp, err := s.spool(ctx, strings.NewReader("safe"), "memo.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer sp.close()
	if err := s.putChecked(ctx, newBlobKey(), sp); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.f.WriteAt([]byte("edit"), 0); err != nil {
		t.Fatal(err)
	}
	if err := s.putChecked(ctx, newBlobKey(), sp); !errors.Is(err, antivirus.ErrUnavailable) {
		t.Fatalf("same-size replacement inherited verdict: %v", err)
	}
	if _, err := s.spool(ctx, strings.NewReader("longer"), "memo.txt"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("missing length accepted: %v", err)
	}
	for _, name := range []string{"../memo.txt", "abc\u202egpj.exe", "abc\u2066.txt"} {
		if !errors.Is(ValidateName(name), ErrInvalidName) {
			t.Errorf("accepted %q", name)
		}
	}
	if err := ValidateName("ملف.txt"); err != nil {
		t.Error(err)
	}
}

func TestGuestAndResumableSafetyPostgres(t *testing.T) {
	t.Setenv("MANGO_ENV", "TEST")
	t.Setenv("MANGO_ANTIVIRUS_MODE", "disabled")
	s, owner, other := docsTestService(t)
	ctx := t.Context()
	parent, err := s.Mkdir(ctx, owner, nil, "shared")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := s.Mkdir(ctx, owner, &parent.ID, "nested")
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().UTC()
	share := func() *Share {
		sh, err := s.CreateShare(ctx, owner, dir.ID, "", nil, true)
		if err != nil {
			t.Fatal(err)
		}
		if sh.ExpiresAt == nil || sh.ExpiresAt.Before(before.Add(7*24*time.Hour-time.Second)) || sh.ExpiresAt.After(time.Now().Add(7*24*time.Hour+time.Second)) {
			t.Fatalf("unexpected default expiry %v", sh.ExpiresAt)
		}
		return sh
	}
	guest := share()
	opts := WriteOpts{PublicShare: guest, CreateOnly: true}
	if _, err := s.WriteOpt(ctx, owner, &dir.ID, "memo.txt", strings.NewReader("safe"), opts); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteOpt(ctx, owner, &dir.ID, "memo.txt", strings.NewReader("edit"), opts); !errors.Is(err, ErrExists) {
		t.Fatalf("unexpected collision result %v", err)
	}
	if _, err := s.WriteOpt(ctx, owner, &parent.ID, "outside.txt", strings.NewReader("safe"), opts); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected guest confinement, got %v", err)
	}
	r := &hookedReader{Reader: strings.NewReader("safe"), hook: func() {
		if err := s.DeleteShare(ctx, owner, guest.ID); err != nil {
			t.Fatal(err)
		}
	}}
	if _, err := s.WriteOpt(ctx, owner, &dir.ID, "revoked.txt", r, opts); !errors.Is(err, ErrForbidden) {
		t.Fatalf("upload must recheck link before commit: %v", err)
	}
	previous := share()
	if err := s.Trash(ctx, owner, parent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(ctx, owner, parent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ShareByToken(ctx, previous.Token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("link reactivated by restoring ancestor: %v", err)
	}
	u, err := s.CreateUpload(ctx, owner, owner, &dir.ID, "part.txt", "", "rename", 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendUpload(ctx, other, u.ID, 0, strings.NewReader("safe")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("different account appended: %v", err)
	}
	if _, err := s.AppendUpload(ctx, owner, u.ID, 0, strings.NewReader("safe")); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(s.uploadPath(u.ID), 3); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CompleteUpload(ctx, owner, u.ID); !errors.Is(err, ErrOffset) {
		t.Fatalf("truncated chunk accepted: %v", err)
	}
	for _, name := range []string{"revoked.txt", "part.txt"} {
		if _, err := s.Lookup(ctx, owner, &dir.ID, name); !errors.Is(err, ErrNotFound) {
			t.Errorf("rejected upload visible %q", name)
		}
	}
}
