package docformat

import (
	"errors"
	"fmt"
	"strings"
)

// Captions are supplied in document order, never inferred from scientific data.
type ReportObjects struct {
	Tables          []string `json:"tables"`
	Figures         []string `json:"figures"`
	TableHeaderRows int      `json:"table_header_rows"`
	TableBreakRows  [][]int  `json:"table_break_rows,omitempty"`
	NumberFormulas  bool     `json:"number_formulas"`
}

// Each book is generated as its own DOCX. The author supplies offsets after
// final pagination; a package cannot infer page counts of other documents.
type ReportBook struct {
	Number       int      `json:"number"`
	Titles       []string `json:"titles"`
	FirstPage    int      `json:"first_page"`
	FirstSection int      `json:"first_section"`
	FirstTable   int      `json:"first_table"`
	FirstFigure  int      `json:"first_figure"`
	FirstFormula int      `json:"first_formula"`
}

func (r Report) validateAdvanced() error {
	if o := r.Objects; o != nil {
		if o.TableHeaderRows < 0 || o.TableHeaderRows > 10 {
			return errors.New("число строк заголовка таблицы: от 0 до 10")
		}
		if len(o.TableBreakRows) > 0 && len(o.TableBreakRows) != len(o.Tables) {
			return errors.New("для переносов укажите подписи и список строк для каждой таблицы")
		}
		for _, breaks := range o.TableBreakRows {
			previous := o.TableHeaderRows
			for _, after := range breaks {
				if after <= previous {
					return errors.New("строки переноса должны возрастать и находиться после заголовка таблицы")
				}
				previous = after
			}
		}
		for _, titles := range [][]string{o.Tables, o.Figures} {
			if len(titles) > 200 {
				return errors.New("не более 200 подписей каждого вида")
			}
			for _, title := range titles {
				if !validText(title, 1, 500) || strings.ContainsAny(title, "\r\n") {
					return errors.New("подпись: одна строка от 1 до 500 символов")
				}
			}
		}
	}
	if b := r.Book; b != nil {
		if len(b.Titles) < 2 || len(b.Titles) > 20 || b.Number < 1 || b.Number > len(b.Titles) {
			return errors.New("укажите от 2 до 20 названий книг и номер выбранной книги")
		}
		for _, title := range b.Titles {
			if !validText(title, 1, 300) || strings.ContainsAny(title, "\r\n") {
				return errors.New("название книги: одна строка до 300 символов")
			}
		}
		for _, n := range []int{b.FirstPage, b.FirstSection, b.FirstTable, b.FirstFigure, b.FirstFormula} {
			if n < 1 || n > 99999 {
				return errors.New("начальные номера книги: от 1 до 99999")
			}
		}
		if b.Number == 1 && (b.FirstPage != 1 || b.FirstSection != 1 || b.FirstTable != 1 || b.FirstFigure != 1 || b.FirstFormula != 1) {
			return errors.New("нумерация первой книги начинается с 1")
		}
	}
	return nil
}

const mathNS = "http://schemas.openxmlformats.org/officeDocument/2006/math"

func descendants(n *node, namespace, local string) []*node {
	var found []*node
	var visit func(*node)
	visit = func(x *node) {
		if x.name.Space == namespace && x.name.Local == local {
			found = append(found, x)
		}
		for _, c := range x.children {
			visit(c)
		}
	}
	visit(n)
	return found
}

func caption(text, align string, keep bool) string {
	p := reportP(text, align, false, false, false)
	p = strings.Replace(p, `w:line="360"`, `w:line="240"`, 1)
	if keep {
		p = strings.Replace(p, `<w:pPr>`, `<w:pPr><w:keepNext/>`, 1)
	}
	return strings.Replace(p, `<w:pPr>`, `<w:pPr><w:suppressAutoHyphens/>`, 1)
}

func formatReportObjects(data []byte, r Report, review *ReportReview) ([]byte, error) {
	o := r.Objects
	if o == nil {
		return data, nil
	}
	root, err := parse(data)
	if err != nil {
		return nil, err
	}
	body := child(root, "body")
	var tables, figures, formulas []*node
	for _, n := range body.children {
		if n.name.Space != ns {
			continue
		}
		if n.name.Local == "tbl" {
			tables = append(tables, n)
		}
		if n.name.Local != "p" {
			continue
		}
		count := len(descendants(n, ns, "drawing")) + len(descendants(n, ns, "pict"))
		if count > 0 && len(o.Figures) > 0 {
			if count != 1 || strings.TrimSpace(nodeText(data, n)) != "" {
				return nil, errors.New("для подписи разместите каждый рисунок в отдельном абзаце без текста")
			}
			figures = append(figures, n)
		}
		if o.NumberFormulas && len(descendants(n, mathNS, "oMath")) > 0 {
			if len(descendants(n, mathNS, "oMath")) != 1 || strings.TrimSpace(nodeText(data, n)) != "" || count > 0 {
				return nil, errors.New("для нумерации разместите каждую формулу отдельным абзацем без номера и обычного текста")
			}
			formulas = append(formulas, n)
		}
	}
	if len(o.Tables) > 0 && len(o.Tables) != len(tables) {
		return nil, fmt.Errorf("подписей таблиц %d, таблиц основной части %d", len(o.Tables), len(tables))
	}
	if len(o.Figures) > 0 && len(o.Figures) != len(figures) {
		return nil, fmt.Errorf("подписей рисунков %d, отдельных рисунков %d", len(o.Figures), len(figures))
	}
	// Never insert duplicate captions on top of an existing authored caption.
	if len(o.Tables)+len(o.Figures) > 0 {
		for _, n := range body.children {
			if n.name.Local == "p" {
				text := strings.TrimSpace(nodeText(data, n))
				if (len(o.Tables) > 0 && strings.HasPrefix(text, "Таблица ")) || (len(o.Figures) > 0 && strings.HasPrefix(text, "Рисунок ")) {
					return nil, errors.New("перенесите существующие подписи таблиц и рисунков из DOCX в поля формы; ссылки в тексте сохраните")
				}
			}
		}
	}
	firstTable, firstFigure, firstFormula := 1, 1, 1
	if r.Book != nil {
		firstTable, firstFigure, firstFormula = r.Book.FirstTable, r.Book.FirstFigure, r.Book.FirstFormula
	}
	var edits []edit
	for i, title := range o.Tables {
		n := tables[i]
		rows := []*node{}
		for _, c := range n.children {
			if c.name.Space == ns && c.name.Local == "tr" {
				rows = append(rows, c)
			}
		}
		if o.TableHeaderRows > len(rows) {
			return nil, errors.New("число строк заголовка больше числа строк таблицы")
		}
		edits = append(edits, edit{n.start, n.start, caption(fmt.Sprintf("Таблица %d — %s", firstTable+i, strings.TrimRight(title, ". ")), "left", true)})
		borders := `<w:tblBorders>`
		for _, edge := range []string{"top", "left", "bottom", "right"} {
			borders += fmt.Sprintf(`<w:%s w:val="single" w:sz="4" w:color="000000"/>`, edge)
		}
		borders += `</w:tblBorders>`
		edits = append(edits, properties(data, n, "tblPr", map[string]string{"tblBorders": borders}, strings.Fields("tblStyle tblpPr tblOverlap bidiVisual tblStyleRowBandSize tblStyleColBandSize tblW jc tblCellSpacing tblInd tblBorders shd tblLayout tblCellMar tblLook tblCaption tblDescription tblPrChange")))
		for j, row := range rows {
			header := ""
			if j < o.TableHeaderRows {
				header = prop("tblHeader", "")
			}
			edits = append(edits, properties(data, row, "trPr", map[string]string{"tblHeader": header}, strings.Fields("cnfStyle divId gridBefore gridAfter wBefore wAfter cantSplit trHeight tblHeader tblCellSpacing jc hidden ins del trPrChange")))
			for _, p := range descendants(row, ns, "p") {
				align := "left"
				if j < o.TableHeaderRows {
					align = "center"
				}
				edits = append(edits, properties(data, p, "pPr", map[string]string{"ind": prop("ind", `w:firstLine="0" w:left="0" w:right="0"`), "spacing": prop("spacing", `w:line="240" w:lineRule="auto" w:before="0" w:after="0"`), "jc": prop("jc", `w:val="`+align+`"`)}, pOrder))
			}
		}
	}
	for i, title := range o.Figures {
		n := figures[i]
		edits = append(edits, properties(data, n, "pPr", map[string]string{"ind": prop("ind", `w:firstLine="0"`), "jc": prop("jc", `w:val="center"`), "keepNext": prop("keepNext", "")}, pOrder), edit{n.end, n.end, caption(fmt.Sprintf("Рисунок %d — %s", firstFigure+i, strings.TrimRight(title, ". ")), "center", false)})
	}
	for i, n := range formulas {
		// Preserve the complete OMML expression, including fractions and symbols.
		m := descendants(n, mathNS, "oMath")[0]
		expression := string(data[m.start:m.end])
		// Copy namespace declarations from ancestors onto the expression, because
		// an oMathPara wrapper may own prefixes needed by its descendants.
		for a := m; a != nil; a = a.parent {
			for _, attr := range a.attrs {
				if attr.Name.Space == "xmlns" && attr.Name.Local != "w" {
					key := `xmlns:` + attr.Name.Local + `=`
					if !strings.Contains(expression[:strings.Index(expression, ">")], key) {
						expression = strings.Replace(expression, ">", ` `+key+`"`+escaped(attr.Value)+`">`, 1)
					}
				}
			}
		}
		p := `<w:p><w:pPr><w:tabs><w:tab w:val="center" w:pos="4677"/><w:tab w:val="right" w:pos="9355"/></w:tabs><w:spacing w:before="360" w:after="360"/><w:ind w:firstLine="0"/><w:jc w:val="left"/></w:pPr><w:r><w:tab/></w:r>` + expression + `<w:r><w:tab/></w:r>` + reportRun(fmt.Sprintf("(%d)", firstFormula+i)) + `</w:p>`
		// Bookmarks, revisions and tracked edits need explicit author review.
		for _, c := range n.children {
			if c.name.Space == ns && c.name.Local != "pPr" {
				return nil, errors.New("формула содержит закладки или дополнительные элементы: подготовьте отдельный абзац с формулой")
			}
		}
		edits = append(edits, edit{n.start, n.end, p})
	}
	if len(o.Tables) > 0 {
		review.Applied = append(review.Applied, "Подписи таблиц, внешние границы, повтор строк заголовка; объединённые ячейки сохранены")
	}
	if len(o.Figures) > 0 {
		review.Applied = append(review.Applied, "Нумерация и подписи отдельных рисунков под изображением")
	}
	if len(formulas) > 0 {
		review.Applied = append(review.Applied, "Нумерация отдельных формул OMML справа; исходные выражения сохранены")
	}
	review.Manual = append(review.Manual, "Проверьте ссылки на объекты, пояснения символов, переносы широких формул и таблиц. Указанные строки переноса не гарантируют, что каждая часть таблицы поместится на одну страницу")
	formatted, err := applyEdits(data, edits)
	if err != nil {
		return nil, err
	}
	return splitReportTables(formatted, o, firstTable, review)
}
