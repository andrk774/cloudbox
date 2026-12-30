package api

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"image/png"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/media"
	"github.com/andrk774/cloudbox/internal/storage"
)

func sampleDocument() []byte {
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 2 /Kids [3 0 R 4 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 180] /Resources << >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 180 300] /Resources << >> >>",
	}
	var offsets []int
	for i, obj := range objects {
		offsets = append(offsets, pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	start := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, pos := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", pos)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, start)
	return pdf.Bytes()
}

func TestFileTools(t *testing.T) {
	db := isolatedAPIDatabase(t)
	ctx := t.Context()
	query := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	query("INSERT INTO users(id,username,password_hash) VALUES(1,'owner','disabled'),(2,'other','disabled')")
	st, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := Server{DB: db, Files: &files.Service{DB: db, St: st, TmpDir: t.TempDir(), MaxVersions: 3}}
	write := func(uid int64, name string, data []byte) *files.Node {
		t.Helper()
		n, err := s.Files.Write(ctx, uid, nil, name, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	pngData := scanFixture(t)
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		t.Fatal(err)
	}
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, img, nil); err != nil {
		t.Fatal(err)
	}
	orig := write(1, "O'Neil_100%.png", pngData)
	shrunk := write(1, "compressed.jpg", jpegData.Bytes())
	foreign := write(2, "hidden-foreign.jpg", jpegData.Bytes())
	secret := write(1, "hidden-secret.png", pngData)
	trashed := write(1, "hidden-trash.png", pngData)
	query("UPDATE nodes SET e2e=true WHERE id=$1", secret.ID)
	query("UPDATE nodes SET deleted_at=now() WHERE id=$1", trashed.ID)
	request := func(uid int64, ids string, code int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/similar-photos", strings.NewReader(ids))
		w := httptest.NewRecorder()
		s.similarPhotos(w, r.WithContext(context.WithValue(ctx, ctxKey{}, &auth.User{ID: uid})))
		if w.Code != code || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	for _, q := range []string{"{}", fmt.Sprintf(`{"ids":["%s","%s"]}`, orig.ID, shrunk.ID)} {
		data := request(1, q, 200)
		if !strings.Contains(data, `"checked":2`) || !strings.Contains(data, "O'Neil_100%.png") || !strings.Contains(data, "compressed.jpg") || strings.Contains(data, "hidden") || strings.Contains(data, *orig.VersionID) {
			t.Fatal(data)
		}
	}
	mixed := request(1, fmt.Sprintf(`{"ids":["%s","%s"]}`, orig.ID, foreign.ID), 200)
	if !strings.Contains(mixed, `"checked":1`) || !strings.Contains(mixed, `"skipped":1`) || strings.Contains(mixed, "hidden") {
		t.Fatal("owner scope not enforced for selected files", mixed)
	}
	request(1, `{"ids":["x"]}`, 400)
	query(`UPDATE ai_settings SET config='{"disable_duplicates":true}' WHERE id=1`)
	request(1, "{}", 403)
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Skip("requires poppler")
	}
	document := sampleDocument()
	thumbnail, err := media.Thumbnail(ctx, bytes.NewReader(document), int64(len(document)), "application/pdf", 128, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(thumbnail)); err != nil || cfg.Width != 128 || cfg.Width <= cfg.Height {
		t.Fatal("expected a scaled preview of the first PDF page", cfg, err)
	}
	pdf := write(1, "scan.pdf", document)
	getPage := func(uid int64, v, page string, code int) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/files/"+pdf.ID+"/scan-page?version="+v+"&page="+page, nil)
		r.SetPathValue("id", pdf.ID)
		w := httptest.NewRecorder()
		s.scanPage(w, r.WithContext(context.WithValue(ctx, ctxKey{}, &auth.User{ID: uid})))
		if w.Code != code || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal(w.Code, w.Body.String())
		}
		if code == 200 {
			cfg, err := png.DecodeConfig(w.Body)
			if err != nil || (cfg.Width > cfg.Height) != (page == "1") || cfg.Width > 1401 || cfg.Height > 1401 {
				t.Fatal(cfg, err)
			}
		}
	}
	v := *pdf.VersionID
	getPage(1, v, "1", 200)
	getPage(1, v, "2", 200)
	getPage(1, v, "3", 422)
	getPage(1, v, "0", 400)
	getPage(1, *orig.VersionID, "1", 404)
	getPage(2, v, "1", 404)
	query(`UPDATE ai_settings SET config='{"disable_comparison":true}' WHERE id=1`)
	getPage(1, v, "1", 403)
	query("UPDATE nodes SET e2e=true WHERE id=$1", pdf.ID)
	getPage(1, v, "1", 422)
}
