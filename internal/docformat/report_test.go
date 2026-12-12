package docformat

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrk774/cloudbox/internal/mangodocs"
)

func reportFixture(t *testing.T, body string) []byte {
	t.Helper()
	base, err := mangodocs.Template("docx")
	if err != nil {
		t.Fatal(err)
	}
	z, _ := zip.NewReader(bytes.NewReader(base), int64(len(base)))
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, f := range z.File {
		if f.Name != "word/document.xml" {
			if err = w.Copy(f); err != nil {
				t.Fatal(err)
			}
			continue
		}
		p, _ := w.Create(f.Name)
		_, _ = io.WriteString(p, `<w:document xmlns:w="`+ns+`"><w:body>`+body+`<w:sectPr/></w:body></w:document>`)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func validReport() Report {
	return Report{Organization: "Исследовательский центр «Манго»", Abbreviation: "ИЦМ", UDC: "004", Approver: "Директор И. И. Иванов", Supervisor: "Руководитель НИР П. П. Петров", Topic: "Исследование систем хранения", Title: "Результаты испытаний", Kind: "final", City: "Екатеринбург", Year: 2026, Authors: []Author{{Role: "Руководитель НИР", Name: "П. П. Петров", Sections: "введение и заключение"}, {Role: "Исполнитель", Name: "А. А. Сидоров", Sections: "раздел 1"}}, Keywords: []string{"данные", "хранение", "проверка", "копирование", "восстановление"}, Abstract: "Исследованы способы восстановления. Получены результаты испытаний.", Introduction: "Предпосылки исследования описаны в источнике [1].", Conclusion: "Полученные результаты подтверждают выбранный подход.", Sources: []Source{{Kind: "book", Authors: "Иванов, И. И.", Title: "Исследование данных", City: "Москва", Publisher: "Пример", Year: 2025, Pages: "120"}}, Appendices: []Appendix{{Title: "Условия испытаний", Text: "Температура 20 °C."}}}
}
func TestReportStructureAndPreservation(t *testing.T) {
	src := reportFixture(t, `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:bookmarkStart w:id="7" w:name="source-anchor"/><w:r><w:t>Методы.</w:t></w:r><w:bookmarkEnd w:id="7"/></w:p><w:p><w:r><w:t>Неизменяемый текст &amp; данные [1].</w:t></w:r></w:p><w:tbl><w:tr><w:tc><w:p><w:r><w:t>Значение 42</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`)
	before := append([]byte(nil), src...)
	out, review, err := ApplyReport(src, validReport())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(src, before) {
		t.Fatal("source mutated")
	}
	if dir := os.Getenv("CLOUDBOX_REPORT_FIXTURE_DIR"); dir != "" {
		if e := os.MkdirAll(dir, 0700); e != nil {
			t.Fatal(e)
		}
		payload, _ := json.MarshalIndent(validReport(), "", "  ")
		for name, data := range map[string][]byte{"report-source.docx": src, "report-output.docx": out, "report-options.json": payload} {
			if e := os.WriteFile(filepath.Join(dir, name), data, 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	if len(review.Manual) == 0 {
		t.Fatal("missing author review")
	}
	m := parts(t, out)
	doc := m["word/document.xml"]
	for _, want := range []string{"ОТЧЁТ", "СПИСОК ИСПОЛНИТЕЛЕЙ", "РЕФЕРАТ", "СОДЕРЖАНИЕ", "ВВЕДЕНИЕ", "ЗАКЛЮЧЕНИЕ", "СПИСОК ИСПОЛЬЗОВАННЫХ ИСТОЧНИКОВ", "ПРИЛОЖЕНИЕ А", "Неизменяемый текст &amp; данные [1].", "Значение 42", "source-anchor", `w:bookmarkEnd w:id="7"`, `w:titlePg`, `w:left="1701"`, `w:right="850"`, `w:top="1134"`, `w:pgNumType w:start="1"`, "NUMPAGES", "PAGEREF ", "ДАННЫЕ, ХРАНЕНИЕ"} {
		if !strings.Contains(doc, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(doc, "Методы.") {
		t.Fatal("heading trailing period")
	}
	if !strings.Contains(m["word/mango-gost-footer.xml"], "PAGE") {
		t.Fatal("missing page field")
	}
	first := m["word/first-mango-gost-footer.xml"]
	if !strings.Contains(first, "Екатеринбург 2026") || strings.Contains(first, "PAGE") {
		t.Fatal("title footer must have city/year without page number")
	}
	if !strings.Contains(m["word/settings.xml"], `updateFields`) {
		t.Fatal("missing field refresh")
	}
	for name, content := range parts(t, src) {
		if name == "word/document.xml" || name == "word/_rels/document.xml.rels" || name == "word/settings.xml" || name == "[Content_Types].xml" {
			continue
		}
		if m[name] != content {
			t.Errorf("part changed: %s", name)
		}
	}
}
func TestReportRejectsMissingFactsAndAmbiguousInput(t *testing.T) {
	data := reportFixture(t, `<w:p><w:r><w:t>Основной текст [1]</w:t></w:r></w:p>`)
	cases := []struct {
		name   string
		change func(*Report)
	}{
		{"organization", func(r *Report) { r.Organization = "" }},
		{"keywords", func(r *Report) { r.Keywords = []string{"одно"} }},
		{"year", func(r *Report) { r.Year = -1 }},
		{"source", func(r *Report) { r.Sources[0].Title = "" }},
		{"source-address", func(r *Report) {
			r.Sources[0].Kind = "web"
			r.Sources[0].URL = "file:///invalid"
			r.Sources[0].Accessed = "2026-12-12"
		}},
		{"missing-reference", func(r *Report) {
			r.Introduction = "Без ссылки"
			r.Sources = append(r.Sources, Source{Kind: "book", Title: "Другая книга", City: "Москва", Publisher: "Пример", Year: 2026})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := validReport()
			c.change(&r)
			if _, _, e := ApplyReport(data, r); e == nil {
				t.Fatal("accepted invalid report")
			}
		})
	}
	for _, body := range []string{`<w:p><w:r><w:t>ВВЕДЕНИЕ</w:t></w:r></w:p>`, `<w:p><w:pPr><w:sectPr/></w:pPr><w:r><w:t>Текст</w:t></w:r></w:p>`, `<w:p><w:pPr><w:pStyle w:val="Heading2"/></w:pPr><w:r><w:t>Неполная структура</w:t></w:r></w:p>`} {
		if _, _, e := ApplyReport(reportFixture(t, body), validReport()); e == nil {
			t.Fatal("ambiguous source accepted")
		}
	}
}
func TestCitationOrder(t *testing.T) {
	for _, s := range []string{"[1] [2] [1] [3]", "[1–3]", "[1]—[3]", "[1]-[3]", "[1, 2; 3]"} {
		if e := citationOrder(s, 3); e != nil {
			t.Fatal(s, e)
		}
	}
	for _, s := range []string{"[2] [1] [3]", "[0]", "[1-999999999]", "[1] [9]", "[1]"} {
		if e := citationOrder(s, 3); e == nil {
			t.Fatal("invalid citations accepted", s)
		}
	}
}
func TestReportEscapesFactsAndKeepsExplicitSourceDates(t *testing.T) {
	r := validReport()
	r.Organization = "Организация <А> & Б"
	r.Sources = []Source{{Kind: "web", Title: "Результаты <2026>", Year: 2026, URL: "https://example.org/report?a=1&b=2", Accessed: "2026-12-12"}}
	out, _, e := ApplyReport(reportFixture(t, `<w:p><w:r><w:t>Результат [1]</w:t></w:r></w:p>`), r)
	if e != nil {
		t.Fatal(e)
	}
	doc := parts(t, out)["word/document.xml"]
	for _, want := range []string{"ОРГАНИЗАЦИЯ &lt;А&gt; &amp; Б", "12.12.2026", "https://example.org/report?a=1&amp;b=2"} {
		if !strings.Contains(doc, want) {
			t.Error(want)
		}
	}
}
