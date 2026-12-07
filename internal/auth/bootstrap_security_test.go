package auth

import (
	"context"
	"testing"
)

func TestAdministratorRequiresExplicitGrant(t *testing.T) {
	s := &Service{DB: recoveryDB(t)}
	for _, tc := range []struct {
		name  string
		admin bool
	}{
		{"firstvisitor", false}, {"operator", true}, {"nextvisitor", false},
	} {
		u, err := s.CreateUser(context.Background(), tc.name, "test-password-long-2026", tc.admin, 0)
		if err != nil {
			t.Fatal(err)
		}
		if u.IsAdmin != tc.admin {
			t.Fatalf("%s: admin=%v, expected %v", tc.name, u.IsAdmin, tc.admin)
		}
	}
}
