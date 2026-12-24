package api

import (
	"net/url"
	"strings"

	"github.com/andrk774/cloudbox/internal/secure"
)

// Login destinations are application routes, never arbitrary redirect URLs.
// Native callbacks and account linking retain their own destination.
func oidcReturnTarget(query url.Values, allow bool) (string, bool) {
	values, present := query["return_to"]
	if !present {
		return "/", true
	}
	if !allow || len(values) != 1 || (values[0] != "/docs/" && values[0] != "/ecosystem/") {
		return "", false
	}
	return values[0], true
}

// The optional destination is covered by the same signature as the PKCE flow.
// Four-part cookies issued before this change remain valid during rollout.
func parseOIDCFlowCookie(value, secret string) ([]string, string, bool) {
	parts := strings.Split(value, ".")
	if len(parts) != 4 && len(parts) != 5 {
		return nil, "", false
	}
	last := len(parts) - 1
	if !secure.Equal(parts[last], secure.HMAC(secret, "oidc|"+strings.Join(parts[:last], "."))) {
		return nil, "", false
	}
	destination := "/"
	if len(parts) == 5 {
		if parts[3] != "docs" && parts[3] != "ecosystem" {
			return nil, "", false
		}
		destination = "/" + parts[3] + "/"
	}
	return parts[:3], destination, true
}
