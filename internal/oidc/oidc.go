// Package oidc — вход через OpenID Connect (Authentik, Keycloak, Authelia, Zitadel, Яндекс ID с OIDC и т.п.).
// Authorization Code + PKCE, проверка подписи ID-токена по JWKS (RS256/RS384/RS512, ES256/ES384).
package oidc

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	coreoidc "github.com/coreos/go-oidc/v3/oidc"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       []string
}

type Provider struct {
	cfg  Config
	http *http.Client

	mu       sync.Mutex
	meta     *metadata
	verifier *coreoidc.IDTokenVerifier
}

type metadata struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

func New(cfg Config) *Provider {
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{"openid", "profile", "email"}
	}

	return &Provider{cfg: cfg, http: secureClient()}
}

func (p *Provider) discover(ctx context.Context) (*metadata, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.meta != nil {
		return p.meta, nil
	}
	var m metadata
	if err := p.getJSON(ctx, p.cfg.Issuer+"/.well-known/openid-configuration", &m); err != nil {
		return nil, fmt.Errorf("oidc discovery: %w", err)
	}
	if m.Issuer != p.cfg.Issuer {
		return nil, fmt.Errorf("oidc: issuer в метаданных %q не совпадает с CB_OIDC_ISSUER", m.Issuer)
	}
	for _, endpoint := range []string{m.AuthorizationEndpoint, m.TokenEndpoint, m.JWKSURI} {
		if p.http.Transport != nil {
			if err := publicEndpoint(endpoint); err != nil {
				return nil, err
			}
		}
	}
	p.meta = &m
	return p.meta, nil
}

func (p *Provider) getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// AuthURL — адрес, куда отправить пользователя. state, nonce и verifier клиент хранит в cookie.
func (p *Provider) AuthURL(ctx context.Context, state, nonce, verifier string) (string, error) {
	m, err := p.discover(ctx)
	if err != nil {
		return "", err
	}
	ch := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {p.cfg.ClientID},
		"redirect_uri":          {p.cfg.RedirectURL},
		"scope":                 {strings.Join(p.cfg.Scopes, " ")},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(ch[:])},
		"code_challenge_method": {"S256"},
	}
	sep := "?"
	if strings.Contains(m.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return m.AuthorizationEndpoint + sep + q.Encode(), nil
}

// Claims — нужные поля ID-токена.
type Claims struct {
	AuthTime          int64                      `json:"auth_time"`
	Sid               string                     `json:"sid"`
	JTI               string                     `json:"jti"`
	Events            map[string]json.RawMessage `json:"events"`
	Sub               string                     `json:"sub"`
	Email             string                     `json:"email"`
	PreferredUsername string                     `json:"preferred_username"`
	Name              string                     `json:"name"`
	Nonce             string                     `json:"nonce"`
	Iss               string                     `json:"iss"`
	Aud               any                        `json:"aud"`
	Exp               int64                      `json:"exp"`
	Iat               int64                      `json:"iat"`
	Nbf               int64                      `json:"nbf"`
	Azp               string                     `json:"azp"`
}

// Exchange меняет code на токены и возвращает проверенные claims ID-токена.
func (p *Provider) Exchange(ctx context.Context, code, verifier, nonce string) (*Claims, error) {
	m, err := p.discover(ctx)
	if err != nil {
		return nil, err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {p.cfg.RedirectURL},
		"client_id":     {p.cfg.ClientID},
		"code_verifier": {verifier},
	}
	if p.cfg.ClientSecret != "" {
		form.Set("client_secret", p.cfg.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var tok struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
		Desc    string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok); err != nil {
		return nil, fmt.Errorf("oidc token: %w", err)
	}
	if resp.StatusCode != 200 || tok.IDToken == "" {
		return nil, fmt.Errorf("oidc token: HTTP %d %s %s", resp.StatusCode, tok.Error, tok.Desc)
	}
	c, err := p.Verify(ctx, tok.IDToken)
	if err != nil {
		return nil, err
	}
	if c.Nonce != nonce {
		return nil, errors.New("oidc: nonce не совпадает")
	}
	return c, nil
}

// Verify delegates signature, issuer, audience, expiry and JWKS rotation to go-oidc.
func (p *Provider) Verify(ctx context.Context, raw string) (*Claims, error) {
	c, err := p.verifyClaims(ctx, raw)
	if err == nil && c.Sub == "" {
		return nil, errors.New("oidc: missing subject")
	}
	return c, err
}
func (p *Provider) verifyClaims(ctx context.Context, raw string) (*Claims, error) {
	m, err := p.discover(ctx)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	if p.verifier == nil {
		keyCtx := coreoidc.ClientContext(context.Background(), p.http)
		keys := coreoidc.NewRemoteKeySet(keyCtx, m.JWKSURI)
		p.verifier = coreoidc.NewVerifier(p.cfg.Issuer, keys, &coreoidc.Config{
			ClientID: p.cfg.ClientID, SupportedSigningAlgs: []string{"RS256", "RS384", "RS512", "ES256", "ES384"},
		})
	}
	v := p.verifier
	p.mu.Unlock()
	token, err := v.Verify(coreoidc.ClientContext(ctx, p.http), raw)
	if err != nil {
		return nil, err
	}
	var c Claims
	if err = token.Claims(&c); err != nil {
		return nil, err
	}
	if c.Iss != p.cfg.Issuer {
		return nil, errors.New("oidc: invalid issuer or subject")
	}
	now := time.Now().Unix()
	if c.Nbf > now || c.Iat > now+60 {
		return nil, errors.New("oidc: token is not yet valid")
	}
	if c.Azp != "" && c.Azp != p.cfg.ClientID {
		return nil, errors.New("oidc: invalid authorized party")
	}
	if len(token.Audience) > 1 && c.Azp != p.cfg.ClientID {
		return nil, errors.New("oidc: multiple audiences require authorized party")
	}
	return &c, nil
}
