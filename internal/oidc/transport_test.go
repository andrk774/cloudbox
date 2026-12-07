package oidc

import (
	"net"
	"testing"
)

func TestPublicDestinations(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "::1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "192.168.1.1", "::ffff:127.0.0.1", "2001:db8::1"} {
		if publicIP(net.ParseIP(s)) {
			t.Errorf("accepted %s", s)
		}
	}
	if !publicIP(net.ParseIP("8.8.8.8")) {
		t.Fatal("rejected public IP")
	}
	for _, s := range []string{"http://example.org", "https://user:password@example.org", "https://example.org:8443", "file:///etc/passwd", "https://example.org/#fragment"} {
		if publicEndpoint(s) == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
