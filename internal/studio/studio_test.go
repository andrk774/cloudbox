package studio

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKopia(t *testing.T) {
	if os.Getenv("MANGO_TEST_ENGINES") != "1" {
		t.Skip("requires verified portable binaries next to test executable")
	}
	d := t.TempDir()
	s := &Studio{home: d, config: d}
	dir := s.direct()
	ensure(dir)
	f := filepath.Join(dir, "Модель.md")
	os.WriteFile(f, []byte("first"), 0600)
	req := request{Password: "test-synthetic-33", Action: "save"}
	if _, e := s.backup(t.Context(), dir, req); e != nil {
		t.Fatal(e)
	}
	os.WriteFile(f, []byte("second"), 0600)
	req.Action = "list"
	v, e := s.backup(t.Context(), dir, req)
	if e != nil {
		t.Fatal(e)
	}
	items := v.(reply)["items"].([]snapshot)
	if len(items) != 1 {
		t.Fatal("snapshot count", len(items))
	}
	req.ID = items[0].ID
	req.Action = "restore"
	v, e = s.backup(t.Context(), dir, req)
	if e != nil {
		t.Fatal(e)
	}
	prev, e := os.ReadFile(filepath.Join(v.(reply)["path"].(string), "Модель.md"))
	now, _ := os.ReadFile(f)
	if e != nil || string(prev) != "first" || string(now) != "second" {
		t.Fatal(e, string(prev), string(now))
	}
	req.Password = "wrong-password-33"
	if _, e = s.backup(t.Context(), dir, req); e == nil {
		t.Fatal("wrong password accepted")
	}
}
func TestPair(t *testing.T) {
	if os.Getenv("MANGO_TEST_ENGINES") != "1" {
		t.Skip("requires verified portable binaries next to test executable")
	}
	bin, e := engine("syncthing")
	if e != nil {
		t.Fatal(e)
	}
	a, b := t.TempDir(), t.TempDir()
	left, right := t.TempDir(), t.TempDir()
	id1, e := identity(bin, a)
	if e != nil {
		t.Fatal(e)
	}
	id2, e := identity(bin, b)
	if e != nil {
		t.Fatal(e)
	}
	p, e := startPeer(bin, a, left, id1, id2, "127.0.0.1", "127.0.0.1", 32431, 32432)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { p.cancel(); <-p.done }()
	q, e := startPeer(bin, b, right, id2, id1, "127.0.0.1", "127.0.0.1", 32432, 32431)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { q.cancel(); <-q.done }()
	transfer := func(from, to, name string) {
		if e := os.WriteFile(filepath.Join(from, name), []byte(name), 0600); e != nil {
			t.Fatal(e)
		}
		for i := 0; i < 160; i++ {
			data, _ := os.ReadFile(filepath.Join(to, name))
			if string(data) == name {
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
		for _, path := range []string{a, b} {
			log, _ := os.ReadFile(filepath.Join(path, "last-run.log"))
			t.Log(string(log))
		}
		t.Fatal("missing file", name)
	}
	transfer(left, right, "one.txt")
	transfer(right, left, "two.txt")
	for _, d := range []string{a, b} {
		config, _ := os.ReadFile(filepath.Join(d, "config.xml"))
		for _, field := range []string{"globalAnnounceEnabled", "localAnnounceEnabled", "relaysEnabled", "natEnabled", "crashReportingEnabled"} {
			if !strings.Contains(string(config), "<"+field+">false") {
				t.Fatal(field)
			}
		}
	}
}
func TestReceive(t *testing.T) {
	d := t.TempDir()
	f := metadata{Name: "Файл.md", Size: 2}
	if e := receive(context.Background(), d, f, strings.NewReader("ok")); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{"Файл.md", "../example", "AUX", "file:two", ".secret", "a/b", "a\\b", "name."} {
		f.Name = bad
		if e := receive(t.Context(), d, f, strings.NewReader("no")); e == nil {
			t.Error(bad)
		}
	}
	f.Name = "test"
	f.Hash = "bad"
	if e := receive(t.Context(), d, f, strings.NewReader("no")); e == nil {
		t.Error("checksum")
	}
}
func TestExchange(t *testing.T) {
	for _, down := range []bool{false, true} {
		d := t.TempDir()
		h := &exchange{inbox: d}
		if down {
			h.path = filepath.Join(d, "offer")
			os.WriteFile(h.path, []byte("ok"), 0600)
			h.file = metadata{ID: "one", Name: "file.md", Size: 2}
		}
		if e := h.listen("127.0.0.1", 0); e != nil {
			t.Fatal(e)
		}
		s := &Studio{hand: h}
		defer s.close()
		pool := x509.NewCertPool()
		pool.AddCert(h.cert)
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
		defer tr.CloseIdleConnections()
		client := http.Client{Transport: tr, Timeout: 6 * time.Second}
		call := func(method, path, body string) *httptest.ResponseRecorder {
			r, e := http.NewRequest(method, "https://"+h.addr+proto+path, strings.NewReader(body))
			w := httptest.NewRecorder()
			if e != nil {
				t.Error(e)
				w.WriteHeader(500)
				return w
			}
			res, e := client.Do(r)
			if e != nil {
				t.Error(e)
				w.WriteHeader(500)
				return w
			}
			defer res.Body.Close()
			w.WriteHeader(res.StatusCode)
			if _, e = io.Copy(w, res.Body); e != nil {
				t.Error(e)
			}
			return w
		}
		path := "prepare-upload"
		if down {
			path = "prepare-download"
		}
		data := "{\"files\":{\"one\":{\"id\":\"one\",\"fileName\":\"file.md\",\"size\":2}}}"
		if call("POST", path+"?pin=bad", data).Code != 401 {
			t.Fatal("invalid PIN")
		}
		ch := make(chan *httptest.ResponseRecorder, 1)
		go func() { ch <- call("POST", path+"?pin="+h.invite, data) }()
		for i := 0; i < 200 && h.info()["state"] != "pending"; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		id := h.info()["request"].(string)
		if _, e := s.transfer("approve", request{ID: id, Accept: true}, nil); e != nil {
			t.Fatal(e)
		}
		w := <-ch
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		var res struct {
			SessionID string
			Files     map[string]any
		}
		if e := json.Unmarshal(w.Body.Bytes(), &res); e != nil {
			t.Fatal(e)
		}
		q := "?sessionId=" + res.SessionID + "&fileId=one"
		if down {
			w = call("GET", "download"+q, "")
			if w.Code != 200 || w.Body.String() != "ok" {
				t.Fatal("download")
			}
		} else {
			if call("POST", "upload"+q+"&token=bad", "ok").Code != 403 {
				t.Fatal("token accepted")
			}
			q += "&token=" + res.Files["one"].(string)
			if call("POST", "upload"+q, "ok").Code != 200 {
				t.Fatal("upload")
			}
			if call("POST", "upload"+q, "ok").Code != 403 {
				t.Fatal("repeat upload")
			}
		}
	}
}
func TestChange(t *testing.T) {
	s := &Studio{}
	d := t.TempDir()
	in := request{Name: "note"}
	v, e := s.change(d, "write", in, strings.NewReader("hello"))
	if e != nil {
		t.Fatal(e)
	}
	in.Name = v.(reply)["name"].(string)
	if body, e := s.change(d, "read", in, nil); e != nil || !bytes.Equal(body.([]byte), []byte("hello")) {
		t.Fatal("read")
	}
	in.Name = "../../demo"
	if _, e = s.change(d, "read", in, io.NopCloser(strings.NewReader(""))); e == nil {
		t.Fatal("invalid path")
	}
}

func TestStopAndRoots(t *testing.T) {
	home := t.TempDir()
	for _, p := range []string{home, filepath.Join(home, "Mango Direct"), filepath.Join(home, "Mango Backups", "old")} {
		if !Reserved(home, p) {
			t.Fatal(p)
		}
	}
	if Reserved(home, filepath.Join(home, "Mango Direct local")) {
		t.Fatal("sibling")
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { <-ctx.Done(); close(done) }()
	h := &exchange{inbox: home}
	if err := h.listen("127.0.0.1", 0); err != nil {
		t.Fatal(err)
	}
	s := &Studio{hand: h, peer: &process{cancel: cancel, done: done}}
	s.close()
	if h.info()["state"] != "closed" || s.peer.running() {
		t.Fatal("still running")
	}
	if _, err := s.link("start", request{}); err == nil {
		t.Fatal("post-close link")
	}
	if _, err := s.transfer("receive", request{}, nil); err == nil {
		t.Fatal("post-close transfer")
	}
}

func TestAddressList(t *testing.T) {
	inputs := []string{"::1", "127.0.0.1", "0.0.0.0", "172.32.1.2", "192.168.1.2", "172.16.4.1", "192.168.1.2", "10.1.1.3", "192.168.999.1"}
	if strings.Join(privateList(inputs), ",") != "192.168.1.2,172.16.4.1,10.1.1.3" {
		t.Fatal("private addresses")
	}
	for _, bad := range inputs[:4] {
		if local(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}
