package docformat

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/andrk774/cloudbox/internal/mangodocs"
)

// Breaks are author-selected, one-based source row numbers including headers.
// This is not a pagination engine. Each continuation starts on a new page.
func splitReportTables(data []byte, o *ReportObjects, first int, review *ReportReview) ([]byte, error) {
	if len(o.TableBreakRows) == 0 {
		return data, nil
	}
	root, err := parse(data)
	if err != nil {
		return nil, err
	}
	var tables []*node
	for _, n := range child(root, "body").children {
		if n.name.Space == ns && n.name.Local == "tbl" {
			tables = append(tables, n)
		}
	}
	if len(o.TableBreakRows) != len(tables) {
		return nil, errors.New("список переносов должен соответствовать таблицам основной части")
	}
	var edits []edit
	totalSize := int64(len(data))
	count := 0
	for i, breaks := range o.TableBreakRows {
		if len(breaks) == 0 {
			continue
		}
		table := tables[i]
		if optionalTableChild(child(table, "tblPr"), "tblpPr") != nil {
			return nil, errors.New("для переноса преобразуйте плавающую таблицу в обычную")
		}
		var rows []*node
		for _, n := range table.children {
			if n.name.Space != ns {
				return nil, errors.New("таблица содержит неподдерживаемую разметку между строками")
			}
			switch n.name.Local {
			case "tr":
				rows = append(rows, n)
			case "tblPr", "tblGrid":
				if err = repeatableTableNode(n); err != nil {
					return nil, err
				}
			default:
				return nil, errors.New("таблица содержит закладки или обёртки строк: подготовьте обычные строки перед переносом")
			}
		}
		if len(rows) == 0 || o.TableHeaderRows >= len(rows) {
			return nil, errors.New("перенос требует строки данных после заголовка")
		}
		previous := o.TableHeaderRows
		for _, after := range breaks {
			if after <= previous || after >= len(rows) {
				return nil, fmt.Errorf("таблица %d: перенос должен идти после строки данных и до последней строки", i+1)
			}
			if continuedVerticalMerge(rows[after]) {
				return nil, fmt.Errorf("таблица %d: перенос после строки %d пересекает объединённую ячейку", i+1, after)
			}
			previous = after
		}
		if o.TableHeaderRows > 0 && continuedVerticalMerge(rows[o.TableHeaderRows]) {
			return nil, errors.New("объединённая ячейка пересекает границу повторяемого заголовка")
		}
		header, err := repeatTableHeader(data, rows[:o.TableHeaderRows])
		if err != nil {
			return nil, err
		}
		prefix := string(data[table.start:rows[0].start])
		suffix := string(data[rows[len(rows)-1].end:table.end])
		var parts strings.Builder
		baseSize := totalSize - int64(table.end-table.start)
		appendPart := func(part string) error {
			if baseSize+int64(parts.Len())+int64(len(part)) > mangodocs.MaxDocumentBytes {
				return errors.New("документ с повторёнными заголовками превышает допустимый размер")
			}
			parts.WriteString(part)
			return nil
		}
		ends := append(append([]int(nil), breaks...), len(rows))
		start := 0
		for segment, end := range ends {
			if segment > 0 {
				label := caption(fmt.Sprintf("Продолжение таблицы %d", first+i), "left", true)
				label = strings.Replace(label, "<w:pPr>", "<w:pPr><w:pageBreakBefore/>", 1)
				if err = appendPart(label); err != nil {
					return nil, err
				}
			}
			if err = appendPart(prefix); err != nil {
				return nil, err
			}
			if segment > 0 {
				if err = appendPart(header); err != nil {
					return nil, err
				}
			}
			if err = appendPart(string(data[rows[start].start:rows[end-1].end])); err != nil {
				return nil, err
			}
			if err = appendPart(suffix); err != nil {
				return nil, err
			}
			start = end
		}
		totalSize = baseSize + int64(parts.Len())
		edits = append(edits, edit{table.start, table.end, parts.String()})
		count += len(breaks)
	}
	if count > 0 {
		review.Applied = append(review.Applied, fmt.Sprintf("Переносы таблиц по указанным строкам: %d. Подписи продолжения, новые страницы и повтор заголовков", count))
	}
	return applyEdits(data, edits)
}

func continuedVerticalMerge(row *node) bool {
	for _, cell := range row.children {
		if cell.name.Space != ns || cell.name.Local != "tc" {
			continue
		}
		merge := optionalTableChild(child(cell, "tcPr"), "vMerge")
		if merge == nil {
			continue
		}
		restart := false
		for _, a := range merge.attrs {
			if a.Name.Space == ns && a.Name.Local == "val" && a.Value == "restart" {
				restart = true
			}
		}
		if !restart {
			return true
		}
	}
	return false
}

// Repeating fields, references or objects can duplicate document identities or
// cut a range spanning the header and body. Require author preparation instead.
func repeatableTableNode(n *node) error {
	if n.name.Space == ns {
		switch n.name.Local {
		case "drawing", "pict", "object", "sdt", "fldChar", "fldSimple", "instrText", "customXml", "ins", "del", "moveFrom", "moveTo", "id":
			return errors.New("повторяемая часть таблицы содержит поля, объекты или исправления: подготовьте текстовый заголовок")
		}
	}
	for _, a := range n.attrs {
		if a.Name.Local == "id" && a.Name.Space != "http://schemas.openxmlformats.org/officeDocument/2006/relationships" {
			return errors.New("повторяемая часть таблицы содержит закладки, примечания или идентификаторы объектов")
		}
	}
	for _, c := range n.children {
		if err := repeatableTableNode(c); err != nil {
			return err
		}
	}
	return nil
}

const word2010NS = "http://schemas.microsoft.com/office/word/2010/wordml"

// Optional paragraph identity hints must not be duplicated. Remove them only
// from copied headers, preserving the original header and all content XML.
func repeatTableHeader(data []byte, rows []*node) (string, error) {
	if len(rows) == 0 {
		return "", nil
	}
	start, end := rows[0].start, rows[len(rows)-1].end
	var edits []edit
	var visit func(*node) error
	visit = func(n *node) error {
		opening := string(data[n.start:n.openEnd])
		var raw xml.StartElement
		for i, a := range n.attrs {
			if a.Name.Space != word2010NS || (a.Name.Local != "paraId" && a.Name.Local != "textId") {
				continue
			}
			if raw.Name.Local == "" {
				token, err := xml.NewDecoder(strings.NewReader(opening)).RawToken()
				if err != nil {
					return err
				}
				var ok bool
				raw, ok = token.(xml.StartElement)
				if !ok || len(raw.Attr) != len(n.attrs) {
					return errors.New("не удалось прочитать атрибуты заголовка")
				}
			}
			name := raw.Attr[i].Name.Local
			if raw.Attr[i].Name.Space != "" {
				name = raw.Attr[i].Name.Space + ":" + name
			}
			pattern := regexp.MustCompile(`\s+` + regexp.QuoteMeta(name) + `\s*=\s*(?:"[^"]*"|'[^']*')`)
			opening = pattern.ReplaceAllString(opening, "")
		}
		if !bytes.Equal([]byte(opening), data[n.start:n.openEnd]) {
			edits = append(edits, edit{n.start - start, n.openEnd - start, opening})
		}
		for _, c := range n.children {
			if err := visit(c); err != nil {
				return err
			}
		}
		return nil
	}
	for _, row := range rows {
		if err := repeatableTableNode(row); err != nil {
			return "", err
		}
		if err := visit(row); err != nil {
			return "", err
		}
	}
	result, err := applyEdits(data[start:end], edits)
	return string(result), err
}

func optionalTableChild(n *node, name string) *node {
	if n == nil {
		return nil
	}
	return child(n, name)
}
