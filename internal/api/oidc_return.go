package api

import (
	"net/url"
	"strings"

	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/secure"
)

// Login destinations are application routes, never arbitrary redirect URLs.
// Native callbacks and account linking retain their own destination.
func oidcReturnTarget(query url.Values, allow bool) (string, bool) {
	values, present := query["return_to"]
	if !present {
		return "/", true
	}
	if !allow || len(values) != 1 {
		return "", false
	}
	if values[0] == "/docs/" || values[0] == "/ecosystem/" || privateFileReturn(values[0]) {
		return values[0], true
	}
	return "", false
}

const privateFilePrefix = "/#/file-id/"

func privateFileReturn(raw string) bool {
	id, ok := strings.CutPrefix(raw, privateFilePrefix)
	return ok && files.ValidID(id)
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
		switch {
		case parts[3] == "docs" || parts[3] == "ecosystem":
			destination = "/" + parts[3] + "/"
		case strings.HasPrefix(parts[3], "file-") && files.ValidID(strings.TrimPrefix(parts[3], "file-")):
			destination = privateFilePrefix + strings.TrimPrefix(parts[3], "file-")
		default:
			return nil, "", false
		}
	}
	return parts[:3], destination, true
}
