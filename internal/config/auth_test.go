package config

import "testing"

func TestAuthModeValidation(t *testing.T) {
	for _, mode := range []string{"standalone", "hybrid", "ecosystem"} {
		c := Config{AuthMode: mode, PasswordLogin: true, OIDCIssuer: "https://id.example.org/realm", OIDCClientID: "cloudbox", OIDCClientSecret: "secret"}
		if err := c.ValidateAuth(); err != nil {
			t.Fatal(err)
		}
		if c.LocalAuthEnabled() != (mode != "ecosystem") {
			t.Fatal("local auth policy", mode)
		}
	}
	for _, c := range []Config{{AuthMode: "unknown"}, {AuthMode: "ecosystem"}, {OIDCLinkByName: true}, {OIDCIssuer: "http://localhost"}, {OIDCClientID: "partial"}, {OIDCIssuer: "https://id.example.org"}} {
		if c.ValidateAuth() == nil {
			t.Fatalf("accepted invalid config: %+v", c)
		}
	}
}
