package auth

import (
	"context"
	"testing"
)

func TestBasicCacheRejectsRenamedUsername(t *testing.T) {
	db := recoveryDB(t)
	s := &Service{DB: db}
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "rename_old", "long-test-password", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CheckBasic(ctx, "rename_old", "long-test-password"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE users SET username='rename_new' WHERE id=$1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CheckBasic(ctx, "rename_old", "long-test-password"); err == nil {
		t.Fatal("old username accepted from cache")
	}
	fresh, err := s.CheckBasic(ctx, "rename_new", "long-test-password")
	if err != nil || fresh.ID != u.ID {
		t.Fatal("stable account inaccessible", err)
	}
}
