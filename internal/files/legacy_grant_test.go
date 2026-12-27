package files

import (
	"database/sql"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	cbdb "github.com/andrk774/cloudbox/internal/db"
)

// Use a local disposable database owned by cloudbox_migrator. Pre-create
// non-superuser cloudbox_runtime with DML privileges and no BYPASSRLS.
func TestLegacyGrantRenewal(t *testing.T) {
	u, err := url.Parse(os.Getenv("CB_LEGACY_TEST_DATABASE_URL"))
	if err != nil || u.Hostname() != "127.0.0.1" || u.Path != "/cloudbox_rls_test" || u.RawQuery != "sslmode=disable" {
		t.Skip("requires a disposable local role fixture")
	}
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	u.RawQuery += "&options=" + url.QueryEscape("-c role=cloudbox_migrator")
	d, err := cbdb.Open(ctx, u.String())
	check(err)
	defer d.Close()
	d.SetMaxOpenConns(1)
	script, err := os.ReadFile("../../deploy/sharing-runtime.sql")
	check(err)
	exec := func(q string, args ...any) { t.Helper(); _, e := d.ExecContext(ctx, q, args...); check(e) }
	exec(string(script))
	exec(string(script))
	exec(`GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA public TO cloudbox_runtime;
 CREATE TABLE IF NOT EXISTS public.document_reviews (share_id uuid PRIMARY KEY REFERENCES user_shares(id) ON DELETE CASCADE);
 INSERT INTO users(id,username,password_hash) VALUES(1,'owner','disabled'),(2,'recipient','disabled'),(3,'reader','disabled') ON CONFLICT DO NOTHING;
 INSERT INTO groups(id,name) VALUES(1,'team') ON CONFLICT DO NOTHING;`)
	node := NewID()
	exec(`INSERT INTO nodes(id,owner_id,name,is_dir) VALUES($1,1,$2,false)`, node, "file-"+node)
	defer exec("DELETE FROM nodes WHERE id=$1", node)
	exec("SET ROLE cloudbox_runtime")
	check(cbdb.CheckSharingRuntime(ctx, d))
	svc := &Service{DB: d, PreserveGrantID: true}
	user, reader, group := int64(2), int64(3), int64(1)
	expiry := time.Now().Add(time.Hour)
	permanent, err := svc.ShareWith(ctx, 1, node, &reader, nil, false)
	check(err)
	selected := func(id string) bool {
		var present bool
		check(d.QueryRow(`SELECT EXISTS(SELECT 1 FROM user_shares WHERE id=$1)`, id).Scan(&present))
		return present
	}
	for _, target := range []struct{ person, team *int64 }{{&user, nil}, {nil, &group}} {
		grant, err := svc.ShareUntil(ctx, 1, node, target.person, target.team, false, &expiry)
		check(err)
		if !selected(grant.ID) {
			t.Fatal("active missing")
		}
		_, err = svc.ShareUntil(ctx, 1, node, target.person, target.team, true, &expiry)
		if !errors.Is(err, ErrShared) {
			t.Fatalf("cannot change active grant: %v", err)
		}
		exec("SET ROLE cloudbox_migrator")
		exec("INSERT INTO public.document_reviews(share_id) VALUES($1)", grant.ID)
		exec("UPDATE user_shares SET expires_at=now()-interval '1 minute' WHERE id=$1", grant.ID)
		exec("SET ROLE cloudbox_runtime")
		if selected(grant.ID) || !selected(permanent.ID) {
			t.Fatal("legacy SELECT policy")
		}
		var hidden sql.NullString
		check(d.QueryRow("SELECT public.cb_renew_expired_grant($1,3,$2,$3,true,NULL)", node, target.person, target.team).Scan(&hidden))
		if hidden.Valid {
			t.Fatal("wrong owner")
		}
		renewed, err := svc.ShareUntil(ctx, 1, node, target.person, target.team, true, &expiry)
		check(err)
		if renewed.ID != grant.ID || !selected(grant.ID) || !renewed.CanWrite {
			t.Fatal("must preserve identity on renewal")
		}
		exec("SET ROLE cloudbox_migrator")
		var id string
		check(d.QueryRow("SELECT share_id FROM public.document_reviews WHERE share_id=$1", grant.ID).Scan(&id))
		exec("SET ROLE cloudbox_runtime")
		check(svc.UpdateUserShare(ctx, grant.ID, false))
		check(svc.DeleteUserShare(ctx, grant.ID))
		if selected(grant.ID) {
			t.Fatal("explicit revoke")
		}
	}
}
