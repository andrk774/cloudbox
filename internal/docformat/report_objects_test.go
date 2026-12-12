package docformat

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func unzipReport(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string][]byte{}
	for _, f := range z.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		parts[f.Name], err = io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	return parts
}

const advancedBody = `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Испытания</w:t></w:r></w:p>
<w:p><w:r><w:t>Результаты приведены в таблице 1 и на рисунке 1. Расчёт по формуле (1).</w:t></w:r></w:p>
<w:tbl><w:tblPr><w:tblW w:type="dxa" w:w="9000"/></w:tblPr><w:tblGrid><w:gridCol w:w="4500"/><w:gridCol w:w="4500"/></w:tblGrid>
<w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>Общий заголовок</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:tcPr><w:vMerge w:val="restart"/></w:tcPr><w:p><w:r><w:t>Показатель</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>42</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:tcPr><w:vMerge/></w:tcPr><w:p/></w:tc><w:tc><w:p><w:r><w:t>84</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
<w:p><w:r><w:drawing/></w:r></w:p>
<w:p><m:oMathPara xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><m:oMath><m:r><m:t>E=mc²</m:t></m:r></m:oMath></m:oMathPara></w:p>`

func TestAdvancedReportObjects(t *testing.T) {
	r := validReport()
	r.Objects = &ReportObjects{Tables: []string{"Итоги испытаний"}, Figures: []string{"Схема измерения"}, TableHeaderRows: 1, NumberFormulas: true}
	source := advancedReportFixture(t)
	original := append([]byte(nil), source...)
	out, review, err := ApplyReport(source, r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(source, original) {
		t.Fatal("source changed")
	}
	parts := unzipReport(t, out)
	doc := string(parts["word/document.xml"])
	for _, text := range []string{"Таблица 1 — Итоги испытаний", "Рисунок 1 — Схема измерения", "E=mc²", "(1)", `<w:gridSpan w:val="2"/>`, `<w:vMerge w:val="restart"/>`, `<w:vMerge/>`, `tblHeader`, `w:pos="9355"`} {
		if !strings.Contains(doc, text) {
			t.Errorf("lost %s", text)
		}
	}
	if strings.Index(doc, "Таблица 1 — Итоги") > strings.Index(doc, "Общий заголовок") {
		t.Fatal("table caption below table")
	}
	if len(review.Applied) < 7 {
		t.Fatal("missing review results")
	}
	if dir := os.Getenv("CLOUDBOX_REPORT_FIXTURE_DIR"); dir != "" {
		if err = os.WriteFile(filepath.Join(dir, "report-advanced-source.docx"), source, 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "report-advanced.docx"), out, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func advancedReportFixture(t *testing.T) []byte {
	t.Helper()
	picture := `<w:drawing><wp:inline xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><wp:extent cx="1905000" cy="1143000"/><wp:docPr id="1" name="Synthetic diagram"/><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:pic><pic:nvPicPr><pic:cNvPr id="1" name="diagram.png"/><pic:cNvPicPr/></pic:nvPicPr><pic:blipFill><a:blip r:embed="advancedImage"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill><pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1905000" cy="1143000"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing>`
	parts := unzipReport(t, reportFixture(t, strings.Replace(advancedBody, `<w:drawing/>`, picture, 1)))
	img := image.NewRGBA(image.Rect(0, 0, 200, 120))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{255, 189, 60, 255}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(40, 30, 160, 90), image.NewUniform(color.RGBA{30, 90, 70, 255}), image.Point{}, draw.Src)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	parts["word/media/diagram.png"] = encoded.Bytes()
	rels := parts["word/_rels/document.xml.rels"]
	if len(rels) == 0 {
		rels = []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"/>`)
	}
	var err error
	parts["word/_rels/document.xml.rels"], err = appendXML(rels, `<Relationship xmlns="http://schemas.openxmlformats.org/package/2006/relationships" Id="advancedImage" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/diagram.png"/>`)
	if err != nil {
		t.Fatal(err)
	}
	parts["[Content_Types].xml"], err = appendXML(parts["[Content_Types].xml"], `<Default xmlns="http://schemas.openxmlformats.org/package/2006/content-types" Extension="png" ContentType="image/png"/>`)
	if err != nil {
		t.Fatal(err)
	}
	var result bytes.Buffer
	w := zip.NewWriter(&result)
	for name, b := range parts {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return result.Bytes()
}

func TestBookNumberingAndValidation(t *testing.T) {
	r := validReport()
	r.Book = &ReportBook{Number: 2, Titles: []string{"Методы", "Результаты"}, FirstPage: 50, FirstSection: 4, FirstTable: 9, FirstFigure: 8, FirstFormula: 7}
	r.Objects = &ReportObjects{Tables: []string{"Результаты"}, Figures: []string{"Общий вид"}, NumberFormulas: true}
	out, _, err := ApplyReport(reportFixture(t, advancedBody), r)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(unzipReport(t, out)["word/document.xml"])
	for _, text := range []string{"Книга 2", "4 Испытания", "Таблица 9", "Рисунок 8", "(7)", `w:start="50"`} {
		if !strings.Contains(doc, text) {
			t.Errorf("missing %s", text)
		}
	}
	r.Book.Number = 1
	if _, _, err = ApplyReport(reportFixture(t, advancedBody), r); err == nil {
		t.Fatal("first book allowed noninitial offsets")
	}
	r.Book.FirstPage = 1
	r.Book.FirstSection = 1
	r.Book.FirstTable = 1
	r.Book.FirstFigure = 1
	r.Book.FirstFormula = 1
	out, _, err = ApplyReport(reportFixture(t, advancedBody), r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unzipReport(t, out)["word/document.xml"]), "Книга 2. Результаты") {
		t.Fatal("first book contents missing other books")
	}
}

func TestReportObjectMismatchDoesNotCreateDocument(t *testing.T) {
	for _, change := range []func(*Report){
		func(r *Report) { r.Objects.Tables = append(r.Objects.Tables, "Лишняя") },
		func(r *Report) { r.Objects.TableHeaderRows = 10 },
		func(r *Report) { r.Objects.Figures = []string{"Схема\nвторая строка"} },
	} {
		r := validReport()
		r.Objects = &ReportObjects{Tables: []string{"Итоги"}, Figures: []string{"Схема"}, NumberFormulas: true}
		change(&r)
		out, _, err := ApplyReport(reportFixture(t, advancedBody), r)
		if err == nil || out != nil {
			t.Fatal("invalid options created output")
		}
	}
}
