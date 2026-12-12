package docformat

import (
	"archive/zip"
	"bytes"
	"github.com/andrk774/cloudbox/internal/mangodocs"
	"io"
	"strings"
	"testing"
)

func sample(t *testing.T) []byte {
	t.Helper()
	base, e := mangodocs.Template("docx")
	if e != nil {
		t.Fatal(e)
	}
	z, _ := zip.NewReader(bytes.NewReader(base), int64(len(base)))
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, f := range z.File {
		if f.Name != "word/document.xml" {
			if e = w.Copy(f); e != nil {
				t.Fatal(e)
			}
			continue
		}
		part, e := w.Create(f.Name)
		if e != nil {
			t.Fatal(e)
		}
		_, _ = io.WriteString(part, `<w:document xmlns:w="`+ns+`"><w:body><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Заголовок</w:t></w:r></w:p><w:p><w:pPr><w:spacing w:line="240"/><w:ind w:hanging="10"/></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="18"/></w:rPr><w:t xml:space="preserve">Текст &amp; пробел </w:t></w:r></w:p><w:p/><w:tbl><w:tr><w:tc><w:p><w:r><w:t>Ячейка</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:p><w:pPr><w:sectPr><w:pgSz w:w="1"/><w:cols w:num="2"/></w:sectPr></w:pPr></w:p><w:sectPr><w:pgSz w:w="1"/><w:pgMar w:left="1"/></w:sectPr></w:body></w:document>`)
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	return out.Bytes()
}
func profile() Profile {
	return Profile{Font: "Times New Roman", Size: 14, Line: 1.5, Left: 30, Right: 15, Top: 20, Bottom: 20, Indent: 12.5, Align: "both"}
}
func parts(t *testing.T, data []byte) map[string]string {
	t.Helper()
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		t.Fatal(e)
	}
	m := map[string]string{}
	for _, f := range z.File {
		r, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(r)
		r.Close()
		if e != nil {
			t.Fatal(e)
		}
		m[f.Name] = string(b)
	}
	return m
}
func TestFormatPreservesContentAndPackage(t *testing.T) {
	data := sample(t)
	got, e := Apply(data, profile())
	if e != nil {
		t.Fatal(e)
	}
	before, after := parts(t, data), parts(t, got)
	for name, b := range before {
		if name != "word/document.xml" && after[name] != b {
			t.Fatal("changed part", name)
		}
	}
	body := after["word/document.xml"]
	for _, fragment := range []string{`<w:t>Заголовок</w:t>`, `<w:t xml:space="preserve">Текст &amp; пробел </w:t>`, `<w:t>Ячейка</w:t>`, `<w:b/>`, `<w:cols w:num="2"/>`, `w:line="360"`, `w:val="28"`, `w:left="1701"`} {
		if !strings.Contains(body, fragment) {
			t.Fatal("lost or missing", fragment)
		}
	}
	if strings.Contains(body, `w:hanging=`) {
		t.Fatal("old conflicting indentation remains")
	}
	again, e := Apply(got, profile())
	if e != nil {
		t.Fatal(e)
	}
	if parts(t, again)["word/document.xml"] != body {
		t.Fatal("formatting is not idempotent")
	}
}
func TestFormatRejectsUnsupportedParameters(t *testing.T) {
	p := profile()
	p.Size = -14
	if _, e := Apply(sample(t), p); e == nil {
		t.Fatal("negative size accepted")
	}
	p = profile()
	p.Font = "arbitrary"
	if p.Validate() == nil {
		t.Fatal("unknown font accepted")
	}
}
