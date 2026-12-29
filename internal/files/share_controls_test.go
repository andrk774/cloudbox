package files

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestShareControlsPostgres(t *testing.T) {
	t.Setenv("MANGO_ENV", "TEST")
	t.Setenv("MANGO_ANTIVIRUS_MODE", "disabled")
	s, owner, other := docsTestService(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := s.Mkdir(ctx, owner, nil, "project")
	must(err)
	nested, err := s.Mkdir(ctx, owner, &root.ID, "nested")
	must(err)
	file, err := s.Write(ctx, owner, &nested.ID, "data.txt", strings.NewReader("demo"))
	must(err)
	external, err := s.Mkdir(ctx, owner, nil, "elsewhere")
	must(err)
	link := func(node *Node, password string) *Share {
		t.Helper()
		sh, err := s.CreateShare(ctx, owner, node.ID, password, nil, true)
		must(err)
		return sh
	}
	sh := link(nested, "keep-password")
	outside := link(external, "")
	fileShare := link(file, "")
	_, err = s.ShareWith(ctx, owner, root.ID, &other, nil, true)
	must(err)
	if _, err := s.ReviewLinks(ctx, other, root.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("editor reviewed owner links: %v", err)
	}
	if err := s.RotateShare(ctx, other, sh.ID, sh.Token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("editor rotated link: %v", err)
	}
	if err := s.ShortenShare(ctx, other, sh.ID, sh.Token, time.Now().Add(time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("editor altered expiration: %v", err)
	}
	review, err := s.ReviewLinks(ctx, owner, root.ID)
	must(err)
	if review.Count != 2 || len(review.Version) != 64 {
		t.Fatalf("invalid preview: %+v", review)
	}
	if _, err = s.RevokeLinks(ctx, other, root.ID, review.Version); !errors.Is(err, ErrNotFound) {
		t.Fatalf("editor revoked links: %v", err)
	}

	// Rotating while a guest is uploading must invalidate the pending write too.
	r := &hookedReader{Reader: strings.NewReader("safe"), hook: func() { must(s.RotateShare(ctx, owner, sh.ID, sh.Token)) }}
	if _, err = s.WriteOpt(ctx, owner, &nested.ID, "pending.txt", r, WriteOpts{PublicShare: sh, CreateOnly: true}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("stale guest write: %v", err)
	}
	if _, err = s.ShareByToken(ctx, sh.Token); !errors.Is(err, ErrNotFound) {
		t.Fatal("old token still active")
	}
	if err = s.RotateShare(ctx, owner, sh.ID, sh.Token); !errors.Is(err, ErrNotFound) {
		t.Fatal("stale tab rotated replacement")
	}
	list, err := s.ListShares(ctx, owner, nested.ID)
	must(err)
	if len(list) != 1 {
		t.Fatal("rotation changed link count")
	}
	rotated, err := s.ShareByToken(ctx, list[0].Token)
	must(err)
	if rotated.PasswordHash != sh.PasswordHash || !rotated.AllowUpload || !rotated.ExpiresAt.Equal(*sh.ExpiresAt) {
		t.Fatal("rotation changed restrictions")
	}
	if _, err = s.RevokeLinks(ctx, owner, root.ID, review.Version); !errors.Is(err, ErrConflict) {
		t.Fatal("stale review accepted after rotation")
	}
	if _, err = s.ShareByToken(ctx, fileShare.Token); err != nil {
		t.Fatal("stale revocation had side effects")
	}

	_, err = s.DB.ExecContext(ctx, "UPDATE shares SET expires_at=NULL WHERE id=$1", fileShare.ID)
	must(err)
	until := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	must(s.ShortenShare(ctx, owner, fileShare.ID, fileShare.Token, until))
	if err = s.ShortenShare(ctx, owner, fileShare.ID, fileShare.Token, until.Add(time.Hour)); err == nil {
		t.Fatal("deadline extended")
	}
	updated, err := s.ShareByToken(ctx, fileShare.Token)
	must(err)
	if updated.ExpiresAt == nil || !updated.ExpiresAt.Equal(until) {
		t.Fatal("deadline not applied")
	}
	rootShare := link(root, "")
	preview, err := s.ReviewLinks(ctx, owner, root.ID)
	must(err)
	if preview.Count != 3 {
		t.Fatal("root missing from preview")
	}
	if _, err = s.RevokeLinks(ctx, owner, root.ID, ""); !errors.Is(err, ErrConflict) {
		t.Fatal("missing review accepted")
	}
	result, err := s.RevokeLinks(ctx, owner, root.ID, preview.Version)
	must(err)
	if result.Count != 3 || result.Version != "" {
		t.Fatal("invalid revocation result")
	}
	for _, item := range []*Share{rootShare, fileShare, rotated} {
		if _, err = s.ShareByToken(ctx, item.Token); !errors.Is(err, ErrNotFound) {
			t.Fatal("guest link survived")
		}
		if err = s.RotateShare(ctx, owner, item.ID, item.Token); !errors.Is(err, ErrNotFound) {
			t.Fatal("rotation reactivated link")
		}
	}
	if _, err = s.ShareByToken(ctx, outside.Token); err != nil {
		t.Fatal("outside link affected")
	}
	if _, _, err = s.Access(ctx, other, file.ID); err != nil {
		t.Fatal("personal invitation affected")
	}
	review, err = s.ReviewLinks(ctx, owner, root.ID)
	must(err)
	if review.Count != 0 {
		t.Fatal("expired links included")
	}
}

func TestShareControlsUploadOnlyMetadata(t *testing.T) {
	s, owner, _ := docsTestService(t)
	ctx := t.Context()
	n, err := s.Mkdir(ctx, owner, nil, "incoming")
	if err != nil {
		t.Fatal(err)
	}
	request := "request_" + strings.Repeat("a", 32)
	id := NewID()
	_, err = s.DB.ExecContext(ctx, "INSERT INTO shares(id,owner_id,node_id,token,allow_upload) VALUES ($1,$2,$3,$4,true)", id, owner, n.ID, uploadOnlyMarker+request)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := s.ListShares(ctx, owner, n.ID)
	if err != nil || len(entries) != 1 || !entries[0].UploadOnly || entries[0].Token != request {
		t.Fatal("invalid owner metadata for upload-only links")
	}
	if err = s.RotateShare(ctx, owner, id, request); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err = s.DB.QueryRowContext(ctx, "SELECT token FROM shares WHERE id=$1", id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, uploadOnlyMarker+"request_") || len(stored) != len(uploadOnlyMarker)+40 || stored == uploadOnlyMarker+request {
		t.Fatal("link lost its upload-only restriction")
	}
}

func TestShareControlsMoveAudience(t *testing.T) {
	s, owner, other := docsTestService(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	source, err := s.Mkdir(ctx, owner, nil, "confidential")
	must(err)
	target, err := s.Mkdir(ctx, owner, nil, "team")
	must(err)
	child, err := s.Mkdir(ctx, owner, &target.ID, "inherited")
	must(err)
	group, err := s.CreateGroup(ctx, "group")
	must(err)
	must(s.SetGroupMembers(ctx, group.ID, []int64{other}))
	_, err = s.ShareWith(ctx, owner, target.ID, nil, &group.ID, true)
	must(err)
	_, err = s.ShareWith(ctx, owner, child.ID, &other, nil, false)
	must(err)
	_, err = s.CreateShare(ctx, owner, target.ID, "", nil, false)
	must(err)
	check := func(recipients, links int) {
		t.Helper()
		v, err := s.ReviewMove(ctx, owner, source.ID, child.ID)
		must(err)
		if v.NewRecipients != recipients || v.NewLinks != links {
			t.Fatalf("incorrect audience: %+v", v)
		}
	}
	check(1, 1)
	if _, err = s.ReviewMove(ctx, other, source.ID, child.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("third-party audience disclosed")
	}
	_, err = s.ShareWith(ctx, owner, source.ID, &other, nil, false)
	must(err)
	check(0, 1)
	n, err := s.Get(ctx, owner, source.ID)
	must(err)
	if n.ParentID != nil {
		t.Fatal("preview moved the source")
	}
}
