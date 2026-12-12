package docformat

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tableContinuationFixture(t *testing.T) []byte {
	t.Helper()
	parts := unzipReport(t, advancedReportFixture(t))
	doc := string(parts["word/document.xml"])
	// A namespace alias and both quoting styles exercise identity removal without
	// depending on a particular Word namespace prefix.
	doc = strings.Replace(doc, `<w:p><w:r><w:t>Общий заголовок`, `<w:p xmlns:alias="`+word2010NS+`" alias:paraId="1234ABCD" alias:textId='1234ABCE'><w:r><w:t>Общий заголовок`, 1)
	var rows strings.Builder
	for i := 4; i <= 7; i++ {
		fmt.Fprintf(&rows, `<w:tr><w:tc><w:p><w:r><w:t>Строка %d</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>Значение %d</w:t></w:r></w:p></w:tc></w:tr>`, i, i)
	}
	doc = strings.Replace(doc, `</w:tbl>`, rows.String()+`</w:tbl>`, 1)
	parts["word/document.xml"] = []byte(doc)
	return zipTableParts(t, parts)
}

func zipTableParts(t *testing.T, parts map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, data := range parts {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestReportTableContinuationsPreserveObjects(t *testing.T) {
	r := validReport()
	r.Book = &ReportBook{Number: 2, Titles: []string{"Методы", "Результаты"}, FirstPage: 50, FirstSection: 4, FirstTable: 9, FirstFigure: 8, FirstFormula: 7}
	r.Objects = &ReportObjects{Tables: []string{"Итоги испытаний"}, Figures: []string{"Схема измерения"}, TableHeaderRows: 1, TableBreakRows: [][]int{{3, 5}}, NumberFormulas: true}
	source := tableContinuationFixture(t)
	original := append([]byte(nil), source...)
	out, review, err := ApplyReport(source, r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(source, original) {
		t.Fatal("source changed")
	}
	before, after := unzipReport(t, source), unzipReport(t, out)
	if !bytes.Equal(before["word/media/diagram.png"], after["word/media/diagram.png"]) {
		t.Fatal("image changed")
	}
	doc := string(after["word/document.xml"])
	for text, count := range map[string]int{"Таблица 9 — Итоги испытаний": 1, "Продолжение таблицы 9": 2, "Общий заголовок": 3, `alias:paraId="1234ABCD"`: 1, `alias:textId='1234ABCE'`: 1, `<w:gridSpan w:val="2"/>`: 3, `<w:vMerge w:val="restart"/>`: 1, `<w:vMerge/>`: 1, "E=mc²": 1, "(7)": 1, `r:embed="advancedImage"`: 1} {
		if got := strings.Count(doc, text); got != count {
			t.Errorf("%q count %d, want %d", text, got, count)
		}
	}
	root, err := parse(after["word/document.xml"])
	if err != nil {
		t.Fatal(err)
	}
	var tables []*node
	for _, table := range descendants(root, ns, "tbl") {
		if strings.Contains(nodeText(after["word/document.xml"], table), "Общий заголовок") {
			tables = append(tables, table)
		}
	}
	if len(tables) != 3 {
		t.Fatalf("tables %d", len(tables))
	}
	for i, table := range tables {
		rows := descendants(table, ns, "tr")
		if len(rows) != 3 {
			t.Fatalf("part %d rows %d", i, len(rows))
		}
		if optionalTableChild(child(rows[0], "trPr"), "tblHeader") == nil {
			t.Fatal("header not repeated")
		}
		for _, row := range rows[1:] {
			if optionalTableChild(child(row, "trPr"), "tblHeader") != nil {
				t.Fatal("body row marked header")
			}
		}
		if child(table, "tblGrid") == nil {
			t.Fatal("grid lost")
		}
	}
	for _, p := range child(root, "body").children {
		if p.name.Local == "p" && strings.HasPrefix(nodeText(after["word/document.xml"], p), "Продолжение таблицы") {
			for _, name := range []string{"pageBreakBefore", "keepNext"} {
				if optionalTableChild(child(p, "pPr"), name) == nil {
					t.Errorf("continuation caption missing %s", name)
				}
			}
		}
	}
	for i := 4; i <= 7; i++ {
		if strings.Count(doc, fmt.Sprintf("Строка %d", i)) != 1 {
			t.Fatal("body row missing or repeated")
		}
	}
	if !strings.Contains(strings.Join(review.Applied, " "), "Переносы таблиц по указанным строкам: 2") {
		t.Fatal("missing applied result")
	}
	if dir := os.Getenv("CLOUDBOX_REPORT_FIXTURE_DIR"); dir != "" {
		for name, data := range map[string][]byte{"report-continuation-source.docx": source, "report-continuation.docx": out} {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestReportTableBreakValidation(t *testing.T) {
	cases := []struct {
		name    string
		breaks  [][]int
		headers int
		alter   func(string) string
	}{
		{"missing list", [][]int{{3}, {}}, 1, nil},
		{"zero", [][]int{{0}}, 1, nil},
		{"header only", [][]int{{1}}, 1, nil},
		{"duplicate", [][]int{{3, 3}}, 1, nil},
		{"reverse", [][]int{{5, 3}}, 1, nil},
		{"last row", [][]int{{7}}, 1, nil},
		{"beyond end", [][]int{{8}}, 1, nil},
		{"vertical merge", [][]int{{2}}, 1, nil},
		{"header body merge", [][]int{{3}}, 2, nil},
		{"header bookmark", [][]int{{3}}, 1, func(s string) string {
			return strings.Replace(s, "Общий заголовок</w:t></w:r>", `Общий заголовок</w:t></w:r><w:bookmarkStart w:id="12" w:name="heading"/><w:bookmarkEnd w:id="12"/>`, 1)
		}},
		{"header field", [][]int{{3}}, 1, func(s string) string {
			return strings.Replace(s, "Общий заголовок</w:t></w:r>", `Общий заголовок</w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r>`, 1)
		}},
		{"floating table", [][]int{{3}}, 1, func(s string) string {
			return strings.Replace(s, "<w:tblPr>", `<w:tblPr><w:tblpPr w:horzAnchor="page"/>`, 1)
		}},
		{"row wrapper", [][]int{{3}}, 1, func(s string) string { return strings.Replace(s, "<w:tblGrid>", `<w:sdt/><w:tblGrid>`, 1) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := validReport()
			r.Objects = &ReportObjects{Tables: []string{"Итоги"}, TableHeaderRows: tc.headers, TableBreakRows: tc.breaks}
			source := tableContinuationFixture(t)
			if tc.alter != nil {
				parts := unzipReport(t, source)
				parts["word/document.xml"] = []byte(tc.alter(string(parts["word/document.xml"])))
				source = zipTableParts(t, parts)
			}
			out, _, err := ApplyReport(source, r)
			if err == nil || out != nil {
				t.Fatal("invalid split created a document")
			}
		})
	}
	r := validReport()
	r.Objects = &ReportObjects{TableBreakRows: [][]int{{3}}}
	if _, _, err := ApplyReport(tableContinuationFixture(t), r); err == nil {
		t.Fatal("split without captions accepted")
	}
}

func TestReportTableBreaksOptionalAndNoHeader(t *testing.T) {
	source := tableContinuationFixture(t)
	r := validReport()
	r.Objects = &ReportObjects{Tables: []string{"Итоги"}, TableHeaderRows: 1}
	normal, _, err := ApplyReport(source, r)
	if err != nil {
		t.Fatal(err)
	}
	r.Objects.TableBreakRows = [][]int{{}}
	unchanged, _, err := ApplyReport(source, r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(unzipReport(t, normal)["word/document.xml"], unzipReport(t, unchanged)["word/document.xml"]) {
		t.Fatal("empty breaks changed document")
	}
	r.Objects.TableHeaderRows = 0
	r.Objects.TableBreakRows = [][]int{{3}}
	out, _, err := ApplyReport(source, r)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(unzipReport(t, out)["word/document.xml"])
	if strings.Count(doc, "Общий заголовок") != 1 || strings.Count(doc, "Продолжение таблицы 1") != 1 {
		t.Fatal("no-header split duplicated header or lost caption")
	}
}

func TestReportTableBreaksRespectTableOrder(t *testing.T) {
	parts := unzipReport(t, tableContinuationFixture(t))
	data := parts["word/document.xml"]
	root, err := parse(data)
	if err != nil {
		t.Fatal(err)
	}
	table := descendants(root, ns, "tbl")[0]
	// Reuse plain fixture content with optional paragraph IDs removed for the
	// second source table so the input itself has no duplicate paragraph IDs.
	second := strings.ReplaceAll(string(data[table.start:table.end]), ` alias:paraId="1234ABCD"`, "")
	second = strings.ReplaceAll(second, ` alias:textId='1234ABCE'`, "")
	parts["word/document.xml"] = append(append(append([]byte(nil), data[:table.end]...), []byte(second)...), data[table.end:]...)
	r := validReport()
	r.Objects = &ReportObjects{Tables: []string{"Первая", "Вторая"}, TableHeaderRows: 1, TableBreakRows: [][]int{{}, {3}}}
	out, _, err := ApplyReport(zipTableParts(t, parts), r)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(unzipReport(t, out)["word/document.xml"])
	if strings.Contains(doc, "Продолжение таблицы 1") || strings.Count(doc, "Продолжение таблицы 2") != 1 {
		t.Fatal("wrong table split")
	}
}

func TestReportTableRepeatedMergedHeader(t *testing.T) {
	r := validReport()
	r.Objects = &ReportObjects{Tables: []string{"Многострочный заголовок"}, TableHeaderRows: 3, TableBreakRows: [][]int{{5}}}
	out, _, err := ApplyReport(tableContinuationFixture(t), r)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(unzipReport(t, out)["word/document.xml"])
	for _, fragment := range []string{`<w:vMerge w:val="restart"/>`, `<w:vMerge/>`, `<w:gridSpan w:val="2"/>`, "Общий заголовок"} {
		if strings.Count(doc, fragment) != 2 {
			t.Errorf("merged header not repeated: %s", fragment)
		}
	}
	if !strings.Contains(doc, ", 1 табл.,") {
		t.Fatal("continuations counted as separate source tables")
	}
	if dir := os.Getenv("CLOUDBOX_REPORT_FIXTURE_DIR"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, "report-continuation-multi-header.docx"), out, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
