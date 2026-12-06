package oidc

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// ConfigurePrivateIssuer explicitly pins this provider's issuer host to RFC1918
// addresses. TLS hostname verification and redirect rejection remain enabled.
func (p *Provider) ConfigurePrivateIssuer(addresses, caFile string) error {
	if addresses == "" && caFile == "" {
		return nil
	}
	if err := publicEndpoint(p.cfg.Issuer); err != nil {
		return err
	}
	issuer, _ := url.Parse(p.cfg.Issuer)
	var pins []net.IP
	if addresses != "" {
		for _, raw := range strings.Split(addresses, ",") {
			ip := net.ParseIP(strings.TrimSpace(raw))
			if ip == nil || ip.To4() == nil || !ip.IsPrivate() {
				return fmt.Errorf("OIDC pins must be literal RFC1918 IPv4 addresses")
			}
			pins = append(pins, ip)
		}
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		return err
	}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return err
		}
		if !roots.AppendCertsFromPEM(pem) {
			return fmt.Errorf("OIDC CA file has no certificates")
		}
	}
	base := secureClient()
	transport := base.Transport.(safeTransport).inner
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	publicDial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if host != issuer.Hostname() || len(pins) == 0 {
			return publicDial(ctx, network, address)
		}
		var last error
		for _, ip := range pins {
			c, e := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if e == nil {
				return c, nil
			}
			last = e
		}
		return nil, last
	}
	// The custom trust root is restricted to this issuer host; other endpoints
	// retain the normal system trust and public-address guard.
	normal := secureClient()
	base.Transport = issuerTransport{issuer.Host, safeTransport{transport}, normal.Transport}
	p.http = base
	return nil
}

type issuerTransport struct {
	host          string
	issuer, other http.RoundTripper
}

func (t issuerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == t.host {
		return t.issuer.RoundTrip(r)
	}
	return t.other.RoundTrip(r)
}
