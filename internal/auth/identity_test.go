package auth

import (
	"context"
	"sync"
	"testing"
)

func TestIdentityIssuerIsolationAndConcurrentProvisioning(t *testing.T) {
	d := recoveryDB(t)
	s := &Service{DB: d}
	ctx := context.Background()
	first, err := s.OIDCUser(ctx, "https://one.example", "subject", "alice", "alice@example.org", true)
	if err != nil {
		t.Fatal(err)
	}
	if first.IsAdmin || !first.OIDC {
		t.Fatal("OIDC provisioning must not bootstrap an administrator")
	}
	other, err := s.OIDCUser(ctx, "https://two.example", "subject", "alice", "alice@example.org", true)
	if err != nil {
		t.Fatal(err)
	}
	if other.ID == first.ID {
		t.Fatal("cross issuer identity takeover")
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u, e := s.OIDCUser(ctx, "https://one.example", "racing", "bob", "", true)
			if e != nil {
				t.Error(e)
				return
			}
			if u.IsAdmin {
				t.Error("provisioned admin")
			}
		}()
	}
	wg.Wait()
	var count int
	if err = d.QueryRow(`SELECT count(*) FROM users`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("concurrent provisioning left orphan users: %d", count)
	}
	// An unprovisioned identity cannot adopt a matching local username.
	local, err := s.CreateUser(ctx, "localalice", "long-password", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := s.OIDCUser(ctx, "https://one.example", "new", "localalice", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if remote.ID == local.ID {
		t.Fatal("linked by username")
	}
}

func TestEcosystemBasicDisabledBeforeDatabase(t *testing.T) {
	s := &Service{DisableBasic: true}
	if _, err := s.CheckBasic(context.Background(), "admin", "password"); err != ErrBadCredentials {
		t.Fatal("Basic auth bypass")
	}
}

func TestIdentityLinkOwnershipAndLastMethod(t *testing.T) {
	d := recoveryDB(t)
	s := &Service{DB: d}
	ctx := context.Background()
	u, e := s.OIDCUser(ctx, "https://one.example", "one", "a", "", true)
	if e != nil {
		t.Fatal(e)
	}
	other, e := s.OIDCUser(ctx, "https://one.example", "other", "b", "", true)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.LinkIdentity(ctx, other.ID, "https://one.example", "one"); e == nil {
		t.Fatal("identity reassigned")
	}
	var id int64
	d.QueryRow(`SELECT id FROM identity_links WHERE user_id=$1`, u.ID).Scan(&id)
	if e = s.UnlinkIdentity(ctx, u.ID, id, false); e == nil {
		t.Fatal("last identity removed")
	}
	if e = s.LinkIdentity(ctx, u.ID, "https://two.example", "two"); e != nil {
		t.Fatal(e)
	}
	if e = s.UnlinkIdentity(ctx, u.ID, id, false, "https://one.example"); e == nil {
		t.Fatal("disabled provider counted as remaining login method")
	}
	if e = s.UnlinkIdentity(ctx, u.ID, id, false, "https://one.example", "https://two.example"); e != nil {
		t.Fatal(e)
	}
	d.QueryRow(`SELECT id FROM identity_links WHERE user_id=$1`, u.ID).Scan(&id)
	if e = s.UnlinkIdentity(ctx, u.ID, id, false); e == nil {
		t.Fatal("last identity removed after unlink")
	}
}
