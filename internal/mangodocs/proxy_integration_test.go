package mangodocs

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// An adversarial client keeps its upgraded socket open and ignores UI closure.
// This tests the gateway lease against real ACL revocation, not the office UI.
func TestProxyClosesRevokedUpgradePostgres(t *testing.T) {
	f := newDocsSecurityFixture(t)
	n := f.create()
	f.grant(n.ID, f.editor, true)
	session := f.open(f.editor, n.ID)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, b, e := w.(http.Hijacker).Hijack()
		if e != nil {
			return
		}
		defer c.Close()
		fmt.Fprint(b, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		b.Flush()
		var one [1]byte
		c.Read(one[:])
	}))
	defer upstream.Close()
	f.svc.InternalURL = upstream.URL
	gateway := httptest.NewServer(f.mux)
	defer gateway.Close()
	f.svc.PublicURL = gateway.URL
	u, _ := url.Parse(gateway.URL)
	c, e := net.DialTimeout("tcp", u.Host, 3*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	fmt.Fprintf(c, "GET /docs/engine/%s/doc/%s/c/ HTTP/1.1\r\nHost: %s\r\nX-Test-User: %d\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n", session.Session, session.Config.Document.Key, u.Host, f.editor)
	reader := bufio.NewReader(c)
	resp, e := http.ReadResponse(reader, nil)
	if e != nil || resp.StatusCode != 101 {
		t.Fatalf("upgrade failed: %v %+v", e, resp)
	}
	started := time.Now()
	if _, e = f.db.Exec(`DELETE FROM user_shares WHERE node_id=$1 AND user_id=$2`, n.ID, f.editor); e != nil {
		t.Fatal(e)
	}
	c.SetReadDeadline(time.Now().Add(25 * time.Second))
	_, e = reader.ReadByte()
	if e == nil {
		t.Fatal("unexpected gateway data")
	}
	if timeout, ok := e.(net.Error); ok && timeout.Timeout() {
		t.Fatal("revoked upgraded connection remained alive")
	}
	elapsed := time.Since(started)
	if elapsed > 25*time.Second {
		t.Fatalf("revocation too slow: %s", elapsed)
	}
	t.Logf("gateway closed revoked upgraded stream after %s", elapsed.Round(time.Millisecond))
	if w := f.call(f.editor, "GET", "/docs/engine/"+session.Session+"/doc/"+session.Config.Document.Key+"/c/", nil); w.Code != 403 {
		t.Fatal("revoked user reconnected", w.Code)
	}
}
