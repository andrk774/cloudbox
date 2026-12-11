package files

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSharedWriteRejectsOwnerRootBeforeReading(t *testing.T) {
	s := &Service{}
	_, err := s.WriteOpt(context.Background(), 1, nil, "blocked.txt", panicReader{}, WriteOpts{ActorID: 2, CreateOnly: true})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("shared actor writing owner root: %v", err)
	}
}

func TestSharedWriteActorPostgres(t *testing.T) {
	s, owner, editor := docsTestService(t)
	ctx := context.Background()
	newFolder := func(t *testing.T) *Node {
		t.Helper()
		n, err := s.Mkdir(ctx, owner, nil, NewID())
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	assertAbsent := func(t *testing.T, parent *string, name string) {
		t.Helper()
		if _, err := s.Lookup(ctx, owner, parent, name); !errors.Is(err, ErrNotFound) {
			t.Fatalf("rejected shared write created a node: %v", err)
		}
	}

	t.Run("create in writable shared parent belongs to original owner", func(t *testing.T) {
		parent := newFolder(t)
		if _, err := s.ShareWith(ctx, owner, parent.ID, &editor, nil, true); err != nil {
			t.Fatal(err)
		}
		created, err := s.WriteOpt(ctx, owner, &parent.ID, "shared.txt", strings.NewReader("shared document"), WriteOpts{ActorID: editor, CreateOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		if created.OwnerID != owner || created.ParentID == nil || *created.ParentID != parent.ID {
			t.Fatal("shared creation changed ownership or parent")
		}
		perm, _, err := s.Access(ctx, editor, created.ID)
		if err != nil || !perm.Write || perm.Owner != owner {
			t.Fatalf("new file lost inherited access: %v", err)
		}
		_, err = s.WriteOpt(ctx, owner, &parent.ID, "shared.txt", strings.NewReader("overwrite"), WriteOpts{ActorID: editor, CreateOnly: true})
		if !errors.Is(err, ErrExists) {
			t.Fatalf("create-only shared collision: %v", err)
		}
		current, err := s.Get(ctx, owner, created.ID)
		if err != nil || *current.VersionID != *created.VersionID {
			t.Fatal("shared create collision replaced existing content")
		}
	})

	t.Run("read-only shared parent rejected before upload", func(t *testing.T) {
		parent := newFolder(t)
		if _, err := s.ShareWith(ctx, owner, parent.ID, &editor, nil, false); err != nil {
			t.Fatal(err)
		}
		_, err := s.WriteOpt(ctx, owner, &parent.ID, "blocked.txt", panicReader{}, WriteOpts{ActorID: editor, CreateOnly: true})
		if !errors.Is(err, ErrForbidden) {
			t.Fatalf("read-only creation: %v", err)
		}
		assertAbsent(t, &parent.ID, "blocked.txt")
	})

	for _, revoke := range []string{"delete-share", "downgrade-share", "group-membership"} {
		t.Run("revocation during body upload/"+revoke, func(t *testing.T) {
			parent := newFolder(t)
			var share *UserShare
			var group *Group
			var err error
			if revoke == "group-membership" {
				group, err = s.CreateGroup(ctx, NewID())
				if err != nil {
					t.Fatal(err)
				}
				if err = s.SetGroupMembers(ctx, group.ID, []int64{editor}); err != nil {
					t.Fatal(err)
				}
				share, err = s.ShareWith(ctx, owner, parent.ID, nil, &group.ID, true)
			} else {
				share, err = s.ShareWith(ctx, owner, parent.ID, &editor, nil, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			r := &hookedReader{Reader: strings.NewReader("must not commit"), hook: func() {
				switch revoke {
				case "delete-share":
					err = s.DeleteUserShare(ctx, share.ID)
				case "downgrade-share":
					err = s.UpdateUserShare(ctx, share.ID, false)
				case "group-membership":
					err = s.SetGroupMembers(ctx, group.ID, nil)
				}
				if err != nil {
					t.Fatal(err)
				}
			}}
			_, err = s.WriteOpt(ctx, owner, &parent.ID, "revoked.txt", r, WriteOpts{ActorID: editor, CreateOnly: true})
			if !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrNotFound) {
				t.Fatalf("revoked shared creation: %v", err)
			}
			assertAbsent(t, &parent.ID, "revoked.txt")
		})
	}

	t.Run("moving nested parent outside grant during upload rejects commit", func(t *testing.T) {
		sharedRoot := newFolder(t)
		parent, err := s.Mkdir(ctx, owner, &sharedRoot.ID, "nested")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.ShareWith(ctx, owner, sharedRoot.ID, &editor, nil, true); err != nil {
			t.Fatal(err)
		}
		r := &hookedReader{Reader: strings.NewReader("moved"), hook: func() {
			if _, err := s.Move(ctx, owner, parent.ID, nil, NewID()); err != nil {
				t.Fatal(err)
			}
		}}
		_, err = s.WriteOpt(ctx, owner, &parent.ID, "moved.txt", r, WriteOpts{ActorID: editor, CreateOnly: true})
		if !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrForbidden) {
			t.Fatalf("moved parent creation: %v", err)
		}
		assertAbsent(t, &parent.ID, "moved.txt")
	})

	t.Run("encryption change during upload fails closed", func(t *testing.T) {
		parent := newFolder(t)
		if _, err := s.ShareWith(ctx, owner, parent.ID, &editor, nil, true); err != nil {
			t.Fatal(err)
		}
		r := &hookedReader{Reader: strings.NewReader("plaintext"), hook: func() {
			if _, err := s.DB.ExecContext(ctx, `UPDATE nodes SET e2e=true WHERE id=$1`, parent.ID); err != nil {
				t.Fatal(err)
			}
		}}
		_, err := s.WriteOpt(ctx, owner, &parent.ID, "plain.txt", r, WriteOpts{ActorID: editor, CreateOnly: true})
		if !errors.Is(err, ErrE2E) && !errors.Is(err, ErrE2EPlain) {
			t.Fatalf("E2EE parent accepted plaintext: %v", err)
		}
		assertAbsent(t, &parent.ID, "plain.txt")
	})
}
