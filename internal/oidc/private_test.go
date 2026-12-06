package oidc

import "testing"

func TestPrivateIssuerPins(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "169.254.169.254", "8.8.8.8", "::1", "host.invalid", "10.0.0.0/8"} {
		p := New(Config{Issuer: "https://id.example.test/realms/test"})
		if p.ConfigurePrivateIssuer(ip, "") == nil {
			t.Fatalf("accepted forbidden pin %s", ip)
		}
	}
	p := New(Config{Issuer: "https://id.example.test/realms/test"})
	if err := p.ConfigurePrivateIssuer("172.29.231.2", ""); err != nil {
		t.Fatal(err)
	}
	tr := p.http.Transport.(issuerTransport)
	if tr.host != "id.example.test" {
		t.Fatal("issuer host scope missing")
	}
	if tr.issuer.(safeTransport).inner.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("TLS verification disabled")
	}
	if p.ConfigurePrivateIssuer("172.29.231.2", "missing-ca.pem") == nil {
		t.Fatal("missing CA accepted")
	}
}
