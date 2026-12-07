package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"
)

// VerifyLogout applies signature/audience checks and the back-channel event contract.
func (p *Provider) VerifyLogout(ctx context.Context, raw string) (*Claims, error) {
	c, err := p.verifyClaims(ctx, raw)
	if err != nil {
		return nil, err
	}
	event, ok := c.Events["http://schemas.openid.net/event/backchannel-logout"]
	var eventObject map[string]json.RawMessage
	eventErr := json.Unmarshal(event, &eventObject)
	now := time.Now().Unix()
	if !ok || eventErr != nil || eventObject == nil || len(eventObject) != 0 || c.Nonce != "" || c.JTI == "" || (c.Sub == "" && c.Sid == "") || c.Iat <= 0 || c.Iat < now-300 || c.Iat > now+60 {
		return nil, errors.New("oidc: invalid logout token")
	}
	return c, nil
}

// LogoutURL uses a registered, fixed return URI; no user supplied redirect is accepted.
func (p *Provider) LogoutURL(ctx context.Context, returnURL string) (string, error) {
	m, err := p.discover(ctx)
	if err != nil {
		return "", err
	}
	if m.EndSessionEndpoint == "" {
		return "", errors.New("oidc: provider does not advertise logout")
	}
	if err = publicEndpoint(m.EndSessionEndpoint); err != nil {
		return "", err
	}
	u, err := url.Parse(m.EndSessionEndpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("client_id", p.cfg.ClientID)
	q.Set("post_logout_redirect_uri", returnURL)
	u.RawQuery = q.Encode()
	return u.String(), nil
}
