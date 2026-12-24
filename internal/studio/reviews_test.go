package studio

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewSnapshots(t *testing.T) {
	home := t.TempDir()
	active := t.TempDir()
	s := Studio{home: home, active: func() string { return active }}
	req := func(scope string) *strings.Reader { return strings.NewReader(scope) }
	call := func(op, scope, name string) (any, error) {
		return s.reviews("review-"+op, httptest.NewRequest("POST", "/?scope="+scope+"&name="+name, req("mango")))
	}
	v, e := call("save", "direct", "")
	if e != nil {
		t.Fatal(e)
	}
	name := v.(reply)["name"].(string)
	if _, e = call("save", "direct", ""); e != nil {
		t.Fatal(e)
	}
	if v, e = call("list", "direct", ""); e != nil || len(v.([]reply)) != 1 {
		t.Fatal(v, e)
	}
	if v, e = call("read", "direct", name); e != nil || string(v.([]byte)) != "mango" {
		t.Fatal(e)
	}
	if _, e = call("read", "direct", "../x"); e == nil {
		t.Fatal("path")
	}
	if _, e = call("save", "wrong", ""); e == nil {
		t.Fatal("scope")
	}
	if v, e = call("list", key(active), ""); e != nil || len(v.([]reply)) != 0 {
		t.Fatal("scope isolation", e)
	}
	old := key(active)
	if _, e = call("save", old, ""); e != nil {
		t.Fatal(e)
	}
	active = ""
	if _, e = call("read", old, name); e == nil {
		t.Fatal("stale profile")
	}
	if e = os.WriteFile(filepath.Join(s.direct(), "Artex", "Reviews", name), []byte("other"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = call("read", "direct", name); e == nil {
		t.Fatal("hash")
	}
	if _, e = call("save", "direct", ""); e == nil {
		t.Fatal("conflict")
	}
}
