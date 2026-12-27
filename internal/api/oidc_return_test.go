package api

import (
	"net/url"
	"strings"
	"testing"

	"github.com/andrk774/cloudbox/internal/secure"
)

func TestOIDCReturnDestinationValidation(t *testing.T) {
	for _, input := range []struct {
		query string
		allow bool
		want  string
		valid bool
	}{
		{"", true, "/", true},
		{"", false, "/", true},
		{"return_to=%2Fecosystem%2F", true, "/ecosystem/", true},
		{"return_to=%2Fecosystem%2F", false, "", false},
		{"return_to=%2Fdocs%2F", true, "/docs/", true},
		{"return_to=%2Fdocs%2F", false, "", false},
		{"return_to=%2Fdocs%2F&return_to=https%3A%2F%2Fevil.example", true, "", false},
		{"return_to=", true, "", false},
		{"return_to=https%3A%2F%2Fevil.example", true, "", false},
		{"return_to=%2F%2Fevil.example", true, "", false},
		{"return_to=%2Fdocs%2F..%2Fapi%2F", true, "", false},
		{"return_to=%2Fdocs%2F%3Fnext%3Dhttps%3A%2F%2Fevil.example", true, "", false},
	} {
		q, err := url.ParseQuery(input.query)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := oidcReturnTarget(q, input.allow)
		if got != input.want || ok != input.valid {
			t.Errorf("query %q allow=%v: destination=%q valid=%v", input.query, input.allow, got, ok)
		}
	}
}

func TestOIDCFlowCookieBindsDestinationAndSupportsExistingLogins(t *testing.T) {
	const secret = "test-only-flow-secret"
	sign := func(payload string) string { return payload + "." + secure.HMAC(secret, "oidc|"+payload) }
	legacy := sign("state.nonce.verifier")
	docs := sign("state.nonce.verifier.docs")
	for cookie, want := range map[string]string{legacy: "/", docs: "/docs/", sign("state.nonce.verifier.ecosystem"): "/ecosystem/"} {
		parts, target, valid := parseOIDCFlowCookie(cookie, secret)
		if !valid || target != want || strings.Join(parts, ".") != "state.nonce.verifier" {
			t.Fatal("valid flow or rollout compatibility broken")
		}
	}
	for _, cookie := range []string{
		strings.Replace(docs, "state", "different-state", 1),
		strings.Replace(docs, ".docs", "", 1),
		strings.Replace(legacy, ".verifier.", ".verifier.docs.", 1),
		sign("state.nonce.verifier.other"),
		sign("state.nonce.verifier.docs.extra"),
		"", ".", "state.nonce.verifier.docs.bad-signature",
	} {
		if _, _, valid := parseOIDCFlowCookie(cookie, secret); valid {
			t.Fatal("tampered flow accepted")
		}
	}
	if _, _, valid := parseOIDCFlowCookie(docs, "wrong-secret"); valid {
		t.Fatal("wrong signing key accepted")
	}
}

func TestOIDCReturnToPrivateFile(t *testing.T) {
	const id = "ca561f82-53a9-4c17-88aa-09b5d4c1b7d7"
	const raw = privateFilePrefix + id
	for _, v := range []string{raw, raw + "/..", raw + "?a=1", raw + "#x", "//evil.test" + raw, privateFilePrefix + "no-id"} {
		values := url.Values{"return_to": {v}}
		target, ok := oidcReturnTarget(values, true)
		if (v == raw) != ok || (ok && target != raw) {
			t.Errorf("bad return selection for %q", v)
		}
		if _, ok = oidcReturnTarget(values, false); ok {
			t.Error("native redirect allowed")
		}
	}
	payload := "st.nonce.verifier.file-" + id
	cookie := payload + "." + secure.HMAC("secret", "oidc|"+payload)
	if _, target, ok := parseOIDCFlowCookie(cookie, "secret"); !ok || target != raw {
		t.Error("file target did not round trip")
	}
	if _, _, ok := parseOIDCFlowCookie(strings.Replace(cookie, id, "ffffffff-ffff-ffff-ffff-ffffffffffff", 1), "secret"); ok {
		t.Error("tampered target accepted")
	}
}
