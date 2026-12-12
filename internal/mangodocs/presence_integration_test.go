package mangodocs

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPresenceCallbackDuringDocumentLock(t *testing.T) {
	f := newDocsSecurityFixture(t)
	n := f.create()
	session := f.open(f.owner, n.ID)
	key := session.Config.Document.Key
	operation := f.save(f.owner, session)
	engine := ooTestEngine(t, "http://engine", 0)
	f.svc.Engine = engine
	callback := func(pathKey, payloadKey string, status int, op string, validSignature bool) *httptest.ResponseRecorder {
		payload := map[string]any{"key": payloadKey, "status": status, "userdata": op, "url": "http://engine/cache/files/data/" + payloadKey + "_42/output.docx/output.docx"}
		signed, body := ooTestCallback(t, engine, payload, "header")
		r := httptest.NewRequest(http.MethodPost, "/docs/callback/"+pathKey, bytes.NewReader(body))
		r.Header = signed.Header.Clone()
		if !validSignature {
			r.Header.Set("Authorization", "Bearer "+ooTestToken(t, map[string]any{"operation": "callback", "payload": payload}, []byte("different-test-secret")))
		}
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r)
		return w
	}
	before, err := f.svc.gen(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := f.svc.serialize(context.Background(), n.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	// Presence notifications can overlap an editor opening or a durable save.
	// They must not tell the real engine that saving the document has failed.
	results := make(chan *httptest.ResponseRecorder, 5)
	for i := 0; i < 5; i++ {
		go func() { results <- callback(key, key, 1, "", true) }()
	}
	for i := 0; i < 5; i++ {
		docsAssertCallback(t, <-results, 0)
	}

	// The fast path does not permit content or lifecycle changes without a lock.
	docsAssertCallback(t, callback(key, key, 6, operation, true), 1)
	docsAssertCallback(t, callback(key, key, 2, "", true), 1)
	docsAssertCallback(t, callback("unknown-generation", "unknown-generation", 1, "", true), 1)
	docsAssertCallback(t, callback(key, "other-generation", 1, "", true), 1)
	if w := callback(key, key, 1, "", false); w.Code != http.StatusForbidden {
		t.Fatalf("invalid signature accepted: %d", w.Code)
	}
	after, err := f.svc.gen(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("presence callbacks changed generation state")
	}
	if version, count := f.current(n.ID); version != *n.VersionID || count != 1 || f.receiptCount(key) != 0 {
		t.Fatal("presence or blocked save mutated content/receipts")
	}
}
