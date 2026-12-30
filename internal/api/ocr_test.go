package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/draw"
	"image/png"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
	"github.com/andrk774/cloudbox/internal/textext"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// A generated bilingual image with no text layer or external files.
func scanFixture(t *testing.T) []byte {
	t.Helper()
	f, err := opentype.Parse(goregular.TTF)
	if err != nil {
		t.Fatal(err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 44, DPI: 96})
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	img := image.NewGray(image.Rect(0, 0, 860, 230))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	d := font.Drawer{Dst: img, Src: image.Black, Face: face, Dot: fixed.P(50, 90)}
	d.DrawString("Оплата договора 4832")
	d.Dot = fixed.P(50, 170)
	d.DrawString("Payment invoice 4832")
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestPrivateScan(t *testing.T) {
	if !textext.OCRAvailable() {
		if os.Getenv("CB_REQUIRE_OCR") == "1" {
			t.Fatal("missing tesseract rus+eng or pdftoppm")
		}
		t.Skip("requires tesseract rus+eng and pdftoppm")
	}
	ctx := t.Context()
	db := isolatedAPIDatabase(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO users(id,username,password_hash) VALUES(1,'owner','disabled'),(2,'other','disabled')")
	st, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := Server{DB: db, Files: &files.Service{DB: db, St: st, TmpDir: t.TempDir(), MaxVersions: 3}}
	img := scanFixture(t)
	n, err := s.Files.Write(ctx, 1, nil, "sample.png", bytes.NewReader(img))
	if err != nil {
		t.Fatal(err)
	}
	vid := *n.VersionID
	request := func(method string, uid int64, version string, index bool, want int) string {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"index": index, "version_id": version})
		r := httptest.NewRequest(method, "/api/files/"+n.ID+"/ocr", bytes.NewReader(data))
		r.SetPathValue("id", n.ID)
		if uid != 0 {
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, &auth.User{ID: uid}))
		}
		w := httptest.NewRecorder()
		s.need(s.fileOCR)(w, r)
		if w.Code != want {
			t.Fatalf("%s expected %d got %d %s", method, want, w.Code, w.Body.String())
		}
		if uid != 0 && !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("cacheable response")
		}
		return w.Body.String()
	}
	search := func(want int) {
		t.Helper()
		results, err := s.Files.Search(ctx, 1, "4832")
		if err != nil || len(results) != want {
			t.Fatalf("owner search want %d, got %d: %v", want, len(results), err)
		}
		shared, err := s.Files.SearchShared(ctx, 2, "4832")
		if err != nil || len(shared) != 0 {
			t.Fatal("private text exposed", err)
		}
		var count int
		if err = db.QueryRow("SELECT count(*) FROM private_ocr").Scan(&count); err != nil || count != want {
			t.Fatal("index count", count, err)
		}
	}
	request("POST", 0, vid, true, 401)
	request("POST", 2, vid, true, 404)
	exec("INSERT INTO user_shares(id,node_id,owner_id,user_id,can_write) VALUES($1,$2,1,2,true)", files.NewID(), n.ID)
	request("POST", 2, vid, true, 403)
	request("POST", 1, files.NewID(), true, 409)
	exec("UPDATE nodes SET e2e=true WHERE id=$1", n.ID)
	request("POST", 1, vid, true, 422)
	exec("UPDATE nodes SET e2e=false WHERE id=$1", n.ID)
	raw := strings.ToLower(request("POST", 1, vid, false, 200))
	if !strings.Contains(raw, "оплата") || !strings.Contains(raw, "invoice") {
		t.Fatalf("bilingual recognition: %s", raw)
	}
	search(0)
	request("POST", 1, vid, true, 200)
	search(1)
	if !strings.Contains(request("GET", 1, vid, false, 200), `"indexed":true`) {
		t.Fatal("no search status")
	}
	request("DELETE", 2, vid, false, 403)
	request("DELETE", 1, vid, false, 200)
	search(0)
	request("POST", 1, vid, true, 200)
	exec("UPDATE nodes SET deleted_at=now() WHERE id=$1", n.ID)
	search(0)
	exec("UPDATE nodes SET deleted_at=NULL WHERE id=$1", n.ID)
	search(0)
	request("POST", 1, vid, true, 200)
	exec("DELETE FROM user_shares WHERE node_id=$1", n.ID)
	request("GET", 2, vid, false, 404)
	search(1)
	if _, err = s.Files.Write(ctx, 1, nil, "sample.png", bytes.NewReader(append(img, 0))); err != nil {
		t.Fatal(err)
	}
	request("POST", 1, vid, true, 409)
	search(0)
}
