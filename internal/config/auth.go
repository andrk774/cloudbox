package config

import (
	"fmt"
	"net/url"
)

// LocalAuthEnabled also applies to administrators: emergency access is not a
// hidden exception in the public password endpoint.
func (c Config) LocalAuthEnabled() bool {
	return c.AuthMode != "ecosystem" && c.PasswordLogin
}

func (c Config) ValidateAuth() error {
	if c.MangoIssuer != "" || c.MangoClientID != "" || c.MangoClientSecret != "" {
		m := Config{AuthMode: "hybrid", OIDCIssuer: c.MangoIssuer, OIDCClientID: c.MangoClientID, OIDCClientSecret: c.MangoClientSecret}
		if err := m.ValidateAuth(); err != nil {
			return fmt.Errorf("Mango ID: %w", err)
		}
		if c.AuthMode == "standalone" {
			return fmt.Errorf("Mango ID requires hybrid or ecosystem mode")
		}
	}
	switch c.AuthMode {
	case "", "standalone", "hybrid", "ecosystem":
	default:
		return fmt.Errorf("invalid CB_AUTH_MODE")
	}
	if c.OIDCLinkByName {
		return fmt.Errorf("CB_OIDC_LINK_BY_USERNAME is unsafe and unsupported; link identities only after ownership verification")
	}
	if c.AuthMode == "ecosystem" && c.OIDCIssuer == "" && c.MangoIssuer == "" {
		return fmt.Errorf("ecosystem requires an OIDC provider")
	}
	if c.OIDCIssuer == "" {
		if c.OIDCClientID != "" || c.OIDCClientSecret != "" {
			return fmt.Errorf("incomplete OIDC configuration")
		}
		return nil
	}
	u, err := url.Parse(c.OIDCIssuer)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("OIDC issuer must be an HTTPS URL without credentials, query or fragment")
	}
	if c.OIDCClientID == "" || c.OIDCClientSecret == "" {
		return fmt.Errorf("OIDC confidential client requires ID and secret")
	}
	return nil
}
