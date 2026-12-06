package auth

import (
	"context"
	"database/sql"
	"testing"

	"github.com/lib/pq"
)

func TestOwnerRolesRemainBoundToMigrationSchema(t *testing.T) {
	first, second := recoveryDB(t), recoveryDB(t)
	ctx := context.Background()
	user, err := (&Service{DB: first}).OIDCUser(ctx, "https://id.example", "subject", "alice", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = first.Exec(`INSERT INTO mango_role_managed(user_id,issuer,subject) VALUES($1,$2,$3)`, user.ID, "https://id.example", "subject"); err != nil {
		t.Fatal(err)
	}
	var schema string
	if err = first.QueryRow(`SELECT current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	check := func(d *sql.DB, function, want string) {
		t.Helper()
		var got string
		if err := d.QueryRow(`SELECT `+function+`($1,'admin','owner','user')`, user.ID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("role = %q, want %q", got, want)
		}
	}
	// The same ID in another schema must not inherit the managed role.
	check(first, "mango_effective_role", "user")
	check(second, "mango_effective_role", "admin")
	qualified := pq.QuoteIdentifier(schema) + ".mango_effective_role"
	check(second, qualified, "user")
	if _, err = first.Exec(`INSERT INTO mango_owner_grants(issuer,subject,valid_until) VALUES($1,$2,now()+interval '1 hour')`, "https://id.example", "subject"); err != nil {
		t.Fatal(err)
	}
	check(first, "mango_effective_role", "owner")
	check(second, qualified, "owner")
	check(second, "mango_effective_role", "admin")
	if _, err = first.Exec(`UPDATE mango_owner_grants SET valid_until=now()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	check(second, qualified, "user")
}
