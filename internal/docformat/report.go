package docformat

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/andrk774/cloudbox/internal/mangodocs"
)

// Report contains author-supplied facts. The formatter never invents results,
// signatories, registration numbers or bibliographic records.
type Report struct {
	Ministry       string         `json:"ministry"`
	Organization   string         `json:"organization"`
	Abbreviation   string         `json:"abbreviation"`
	UDC            string         `json:"udc"`
	ResearchNumber string         `json:"research_number"`
	ReportNumber   string         `json:"report_number"`
	Approver       string         `json:"approver"`
	Supervisor     string         `json:"supervisor"`
	Topic          string         `json:"topic"`
	Title          string         `json:"title"`
	Kind           string         `json:"kind"`
	Stage          int            `json:"stage,omitempty"`
	Code           string         `json:"code"`
	City           string         `json:"city"`
	Year           int            `json:"year"`
	Authors        []Author       `json:"authors"`
	Keywords       []string       `json:"keywords"`
	Abstract       string         `json:"abstract"`
	Introduction   string         `json:"introduction"`
	Conclusion     string         `json:"conclusion"`
	Terms          []Definition   `json:"terms"`
	Abbreviations  []Definition   `json:"abbreviations"`
	Sources        []Source       `json:"sources"`
	Appendices     []Appendix     `json:"appendices"`
	Objects        *ReportObjects `json:"objects,omitempty"`
	Book           *ReportBook    `json:"book,omitempty"`
}

type Author struct {
	Role     string `json:"role"`
	Name     string `json:"name"`
	Sections string `json:"sections"`
}

type Definition struct {
	Name    string `json:"name"`
	Meaning string `json:"meaning"`
}
type Appendix struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}
type Source struct {
	Kind      string `json:"kind"`
	Authors   string `json:"authors"`
	Title     string `json:"title"`
	City      string `json:"city"`
	Publisher string `json:"publisher"`
	Year      int    `json:"year"`
	Journal   string `json:"journal"`
	Issue     string `json:"issue"`
	Pages     string `json:"pages"`
	URL       string `json:"url"`
	Accessed  string `json:"accessed"`
}

type ReportReview struct {
	Standard string   `json:"standard"`
	Applied  []string `json:"applied"`
	Manual   []string `json:"manual_review"`
}

func validText(s string, min, max int) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(s))
	if n < min || n > max || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 32 && r != '\n' && r != '\t' && r != '\r' {
			return false
		}
	}
	return true
}
func (r Report) Validate() error {
	if err := r.validateAdvanced(); err != nil {
		return err
	}
	for _, f := range []struct {
		name, value string
		min, max    int
	}{
		{"Организация", r.Organization, 1, 500}, {"Сокращённое название", r.Abbreviation, 1, 150},
		{"Министерство", r.Ministry, 0, 500}, {"УДК", r.UDC, 1, 80},
		{"Номер НИР", r.ResearchNumber, 0, 150}, {"Номер отчёта", r.ReportNumber, 0, 150},
		{"Утверждающий", r.Approver, 1, 300}, {"Руководитель НИР", r.Supervisor, 1, 300},
		{"Тема НИР", r.Topic, 1, 500}, {"Название отчёта", r.Title, 1, 500}, {"Шифр темы", r.Code, 0, 150},
		{"Город", r.City, 1, 100}, {"Реферат", r.Abstract, 1, 3000},
		{"Введение", r.Introduction, 1, 20000}, {"Заключение", r.Conclusion, 1, 20000},
	} {
		if !validText(f.value, f.min, f.max) {
			return fmt.Errorf("%s: от %d до %d символов", f.name, f.min, f.max)
		}
	}
	if r.Kind != "final" && r.Kind != "interim" {
		return errors.New("выберите заключительный или промежуточный отчёт")
	}
	if r.Kind == "interim" && (r.Stage < 1 || r.Stage > 999) {
		return errors.New("для промежуточного отчёта укажите номер этапа от 1 до 999")
	}
	if r.Year < 1900 || r.Year > 2200 {
		return errors.New("проверьте год отчёта")
	}
	if len(r.Authors) < 1 || len(r.Authors) > 50 {
		return errors.New("укажите от 1 до 50 исполнителей")
	}
	for _, a := range r.Authors {
		if !validText(a.Role, 1, 200) || !validText(a.Name, 1, 200) || !validText(a.Sections, 1, 300) {
			return errors.New("исполнитель: укажите должность, инициалы и фамилию, выполненные разделы")
		}
	}
	if len(r.Keywords) < 5 || len(r.Keywords) > 15 {
		return errors.New("укажите от 5 до 15 ключевых слов или словосочетаний")
	}
	for _, s := range r.Keywords {
		if !validText(s, 1, 100) {
			return errors.New("ключевое слово: до 100 символов")
		}
	}
	for _, list := range [][]Definition{r.Terms, r.Abbreviations} {
		if len(list) > 100 {
			return errors.New("не более 100 терминов или сокращений")
		}
		seen := map[string]bool{}
		for _, d := range list {
			key := strings.ToLower(strings.TrimSpace(d.Name))
			if !validText(d.Name, 1, 150) || !validText(d.Meaning, 1, 1000) || seen[key] {
				return errors.New("термины и сокращения должны иметь уникальное название и расшифровку")
			}
			seen[key] = true
		}
	}
	if len(r.Sources) < 1 || len(r.Sources) > 100 {
		return errors.New("укажите от 1 до 100 использованных источников")
	}
	for i, s := range r.Sources {
		if e := s.Validate(); e != nil {
			return fmt.Errorf("источник %d: %w", i+1, e)
		}
	}
	if len(r.Appendices) > 20 {
		return errors.New("не более 20 текстовых приложений")
	}
	for _, a := range r.Appendices {
		if !validText(a.Title, 1, 500) || !validText(a.Text, 1, 20000) {
			return errors.New("приложение: укажите название и текст до 20000 символов")
		}
	}
	return nil
}
func (s Source) Validate() error {
	if !validText(s.Title, 1, 1000) || !validText(s.Authors, 0, 1000) || s.Year < 1500 || s.Year > 2200 {
		return errors.New("укажите название, авторов (при наличии) и год")
	}
	for _, v := range []string{s.City, s.Publisher, s.Journal, s.Issue, s.Pages} {
		if !validText(v, 0, 500) {
			return errors.New("слишком длинные или недопустимые реквизиты")
		}
	}
	switch s.Kind {
	case "book":
		if strings.TrimSpace(s.City) == "" || strings.TrimSpace(s.Publisher) == "" {
			return errors.New("для книги нужны город и издатель")
		}
	case "article":
		if strings.TrimSpace(s.Journal) == "" || strings.TrimSpace(s.Pages) == "" {
			return errors.New("для статьи нужны журнал и страницы")
		}
	case "web":
		u, e := url.Parse(s.URL)
		if e != nil || len(s.URL) > 2048 || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return errors.New("проверьте адрес источника")
		}
		if _, e = time.Parse("2006-01-02", s.Accessed); e != nil {
			return errors.New("дата обращения: ГГГГ-ММ-ДД")
		}
	default:
		return errors.New("тип источника: book, article или web")
	}
	return nil
}
func (s Source) description() string {
	a := strings.TrimSpace(s.Authors)
	title := strings.TrimSpace(s.Title)
	if a != "" {
		title = strings.TrimRight(a, ". ") + ". " + title + " / " + strings.TrimRight(a, ". ")
	}
	switch s.Kind {
	case "book":
		title += fmt.Sprintf(". — %s : %s, %d", s.City, s.Publisher, s.Year)
		if s.Pages != "" {
			title += ". — " + s.Pages + " с."
		}
	case "article":
		title += fmt.Sprintf(" // %s. — %d", s.Journal, s.Year)
		if s.Issue != "" {
			title += ". — № " + s.Issue
		}
		title += ". — С. " + s.Pages
	case "web":
		d, _ := time.Parse("2006-01-02", s.Accessed)
		title += fmt.Sprintf(" [Электронный ресурс]. — %d. — URL: %s (дата обращения: %s)", s.Year, s.URL, d.Format("02.01.2006"))
	}
	return strings.TrimRight(title, ". ") + "."
}

func escaped(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
func reportRun(s string) string {
	return `<w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:cs="Times New Roman"/><w:color w:val="000000"/><w:sz w:val="28"/><w:szCs w:val="28"/></w:rPr><w:t xml:space="preserve">` + escaped(s) + `</w:t></w:r>`
}
func reportP(s, align string, bold, page, outline bool) string {
	props := `<w:spacing w:line="360" w:lineRule="auto" w:before="0" w:after="0"/><w:ind w:firstLine="0"/><w:jc w:val="` + align + `"/>`
	if page {
		props = `<w:pageBreakBefore/>` + props
	}
	if outline {
		props += `<w:outlineLvl w:val="0"/>`
	}
	rpr := `<w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:cs="Times New Roman"/><w:color w:val="000000"/><w:sz w:val="28"/><w:szCs w:val="28"/>`
	if bold {
		rpr = `<w:b/>` + rpr
	}
	return `<w:p><w:pPr>` + props + `</w:pPr><w:r><w:rPr>` + rpr + `</w:rPr><w:t xml:space="preserve">` + escaped(s) + `</w:t></w:r></w:p>`
}
func reportText(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		p := reportP(line, "both", false, false, false)
		b.WriteString(strings.Replace(p, `w:firstLine="0"`, `w:firstLine="709"`, 1))
	}
	return b.String()
}
func reportField(instruction string) string {
	return `<w:r><w:fldChar w:fldCharType="begin" w:dirty="true"/></w:r><w:r><w:instrText xml:space="preserve"> ` + escaped(instruction) + ` </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>` + reportRun(" ") + `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
}
func nodeText(data []byte, n *node) string {
	var b strings.Builder
	var visit func(*node)
	visit = func(v *node) {
		if v.name.Space == ns && v.name.Local == "t" {
			var s string
			_ = xml.Unmarshal(data[v.start:v.end], &s)
			b.WriteString(s)
		}
		for _, c := range v.children {
			visit(c)
		}
	}
	visit(n)
	return b.String()
}
func attribute(n *node, key string) string {
	if n == nil {
		return ""
	}
	for _, a := range n.attrs {
		if a.Name.Local == key {
			return a.Value
		}
	}
	return ""
}
func applyEdits(data []byte, edits []edit) ([]byte, error) {
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	var b bytes.Buffer
	pos := 0
	for _, e := range edits {
		if e.start < pos {
			return nil, errors.New("перекрытие изменений DOCX")
		}
		b.Write(data[pos:e.start])
		b.WriteString(e.text)
		pos = e.end
	}
	b.Write(data[pos:])
	return b.Bytes(), nil
}
func appendXML(data []byte, fragment string) ([]byte, error) {
	n, e := parse(data)
	if e != nil {
		return nil, e
	}
	if n.openEnd == n.end {
		opening := string(data[n.start:n.end])
		tag := strings.TrimSuffix(strings.TrimSuffix(strings.Fields(strings.TrimPrefix(opening, "<"))[0], ">"), "/")
		return []byte(string(data[:n.start]) + strings.TrimSuffix(opening, "/>") + ">" + fragment + "</" + tag + ">"), nil
	}
	return applyEdits(data, []edit{{n.closeStart, n.closeStart, fragment}})
}

var headingNumber = regexp.MustCompile(`^\d+(?:\.\d+)*\.?\s+`)
var citations = regexp.MustCompile(`\[([0-9]+(?:\s*[,;–-]\s*[0-9]+)*)\]`)
var citationRange = regexp.MustCompile(`\[([0-9]+)\]\s*[—–-]\s*\[([0-9]+)\]`)

func citationOrder(text string, n int) error {
	text = citationRange.ReplaceAllString(text, "[$1-$2]")
	seen := map[int]bool{}
	next := 1
	for _, m := range citations.FindAllStringSubmatch(text, -1) {
		for _, part := range strings.FieldsFunc(m[1], func(r rune) bool { return r == ',' || r == ';' }) {
			bounds := strings.FieldsFunc(part, func(r rune) bool { return r == '-' || r == '–' })
			a, _ := strconv.Atoi(strings.TrimSpace(bounds[0]))
			z := a
			if len(bounds) == 2 {
				z, _ = strconv.Atoi(strings.TrimSpace(bounds[1]))
			}
			if a < 1 || z < a || z > n {
				return fmt.Errorf("ссылка [%s] не соответствует списку источников", m[1])
			}
			for k := a; k <= z; k++ {
				if !seen[k] {
					if k != next {
						return errors.New("источники должны быть перечислены в порядке первого упоминания: [1], [2] и далее")
					}
					seen[k] = true
					next++
				}
			}
		}
	}
	if len(seen) != n {
		return errors.New("на каждый источник нужна ссылка [номер] в тексте отчёта")
	}
	return nil
}

// ApplyReport assembles one report book from a main-body DOCX. Existing
// pictures, tables, relationships and text stay in the package. Multi-section
// documents and already assembled reports are rejected rather than silently lost.
func ApplyReport(data []byte, r Report) ([]byte, ReportReview, error) {
	review := ReportReview{Standard: "ГОСТ 7.32-2017", Applied: []string{"A4, поля 30/15/20/20 мм, Times New Roman 14, интервал 1,5", "Титульный лист, исполнители, реферат, содержание, введение и заключение", "Заголовки разделов, список источников, текстовые приложения", "Сквозная нумерация; титульный лист без номера"}, Manual: []string{"Обновите поля содержания и число страниц в редакторе перед печатью", "Проверьте достоверность реквизитов, подпишите титульный лист и список исполнителей", "Проверьте библиографические сведения по оригиналам источников", "Проведите нормоконтроль содержания, формул, таблиц и иллюстраций"}}
	fail := func(e error) ([]byte, ReportReview, error) { return nil, review, e }
	if e := r.Validate(); e != nil {
		return fail(e)
	}
	p := Profile{Font: "Times New Roman", Size: 14, Line: 1.5, Left: 30, Right: 15, Top: 20, Bottom: 20, Indent: 12.5, Align: "both"}
	formatted, e := Apply(data, p)
	if e != nil {
		return fail(e)
	}
	z, _ := zip.NewReader(bytes.NewReader(formatted), int64(len(formatted)))
	parts := map[string][]byte{}
	for _, f := range z.File {
		rc, e := f.Open()
		if e != nil {
			return fail(e)
		}
		b, e := io.ReadAll(io.LimitReader(rc, mangodocs.MaxDocumentBytes+1))
		rc.Close()
		if e != nil {
			return fail(e)
		}
		parts[f.Name] = b
	}
	doc := parts["word/document.xml"]
	root, e := parse(doc)
	if e != nil {
		return fail(e)
	}
	wordPrefix := false
	for _, a := range root.attrs {
		if a.Name.Space == "xmlns" && a.Name.Local == "w" {
			if a.Value != ns {
				return fail(errors.New("неподдерживаемое пространство имён w"))
			}
			wordPrefix = true
		}
	}
	if !wordPrefix {
		doc, e = applyEdits(doc, []edit{{root.openEnd - 1, root.openEnd - 1, ` xmlns:w="` + ns + `"`}})
		if e != nil {
			return fail(e)
		}
		root, e = parse(doc)
		if e != nil {
			return fail(e)
		}
	}
	body := child(root, "body")
	if body == nil {
		return fail(errors.New("DOCX не содержит основной текст"))
	}
	sections := 0
	tables := 0
	pictures := 0
	var scan func(*node)
	scan = func(n *node) {
		if n.name.Space == ns {
			switch n.name.Local {
			case "sectPr":
				sections++
			case "tbl":
				tables++
			case "drawing", "pict":
				pictures++
			}
		}
		for _, c := range n.children {
			scan(c)
		}
	}
	scan(body)
	if sections > 1 {
		return fail(errors.New("для сборки отчёта нужен DOCX основной части без дополнительных разрывов разделов"))
	}
	doc, e = formatReportObjects(doc, r, &review)
	if e != nil {
		return fail(e)
	}
	root, e = parse(doc)
	if e != nil {
		return fail(e)
	}
	body = child(root, "body")
	var edits []edit
	index := reportIndex{prefix: "MangoGost_", next: 100000}
	for strings.Contains(string(doc), index.prefix) {
		index.prefix += "x"
	}
	var usedBookmark func(*node)
	usedBookmark = func(n *node) {
		if n.name.Space == ns && n.name.Local == "bookmarkStart" {
			id, _ := strconv.Atoi(attribute(n, "id"))
			if id >= index.next {
				index.next = id + 1
			}
		}
		for _, c := range n.children {
			usedBookmark(c)
		}
	}
	usedBookmark(root)
	var mainEntries []reportIndexEntry
	nums := [3]int{}
	if r.Book != nil {
		nums[0] = r.Book.FirstSection - 1
	}
	headingCount := 0
	var contentText strings.Builder
	for _, n := range body.children {
		if n.name.Local == "sectPr" && n.name.Space == ns {
			continue
		}
		text := nodeText(doc, n)
		contentText.WriteString(text + "\n")
		upper := strings.ToUpper(strings.TrimSpace(text))
		for _, reserved := range []string{"ВВЕДЕНИЕ", "ЗАКЛЮЧЕНИЕ", "РЕФЕРАТ", "СОДЕРЖАНИЕ", "СПИСОК ИСПОЛНИТЕЛЕЙ", "СПИСОК ИСПОЛЬЗОВАННЫХ ИСТОЧНИКОВ"} {
			if upper == reserved {
				return fail(errors.New("загрузите только основную часть: раздел «" + reserved + "» задаётся в форме отчёта"))
			}
		}
		if n.name.Space != ns || n.name.Local != "p" {
			continue
		}
		style := attribute(child(childSafe(n, "pPr"), "pStyle"), "val")
		level := 0
		for i := 1; i <= 3; i++ {
			if strings.EqualFold(style, fmt.Sprint("Heading", i)) {
				level = i
			}
		}
		if level == 0 {
			continue
		}
		if strings.TrimSpace(text) == "" {
			return fail(errors.New("заголовок раздела не может быть пустым"))
		}
		if level > 1 && nums[level-2] == 0 {
			return fail(errors.New("начните с заголовка уровня 1; уровни нельзя пропускать"))
		}
		nums[level-1]++
		for k := level; k < 3; k++ {
			nums[k] = 0
		}
		labels := []string{}
		for k := 0; k < level; k++ {
			labels = append(labels, strconv.Itoa(nums[k]))
		}
		changes, err := headingEdits(doc, n, strings.Join(labels, "."), level)
		if err != nil {
			return fail(err)
		}
		edits = append(edits, changes...)
		entry, start, finish := index.anchor(strings.Join(labels, ".")+" "+strings.TrimRight(headingNumber.ReplaceAllString(strings.TrimSpace(text), ""), "."), level)
		at := n.openEnd
		if pp := child(n, "pPr"); pp != nil {
			at = pp.end
		}
		edits = append(edits, edit{at, at, start}, edit{n.closeStart, n.closeStart, finish})
		mainEntries = append(mainEntries, entry)
		headingCount++
	}
	if strings.TrimSpace(contentText.String()) == "" {
		return fail(errors.New("основная часть документа пуста"))
	}
	if e = citationOrder(r.Introduction+"\n"+contentText.String()+"\n"+r.Conclusion+"\n"+appendixText(r.Appendices), len(r.Sources)); e != nil {
		return fail(e)
	}
	doc, e = applyEdits(doc, edits)
	if e != nil {
		return fail(e)
	}
	root, e = parse(doc)
	if e != nil {
		return fail(e)
	}
	body = child(root, "body")
	section := child(body, "sectPr")
	end := body.closeStart
	if section != nil {
		end = section.start
	}
	main := string(doc[body.openEnd:end])
	front := r.front(tables, pictures, &index)
	if headingCount == 0 {
		main = index.heading(fmt.Sprint(nums[0]+1)+" Основная часть", "left", true) + main
	} else {
		index.entries = append(index.entries, mainEntries...)
	}
	tail := index.heading("ЗАКЛЮЧЕНИЕ", "center", true) + reportText(r.Conclusion) + index.heading("СПИСОК ИСПОЛЬЗОВАННЫХ ИСТОЧНИКОВ", "center", true)
	for i, s := range r.Sources {
		tail += reportText(fmt.Sprintf("%d. %s", i+1, s.description()))
	}
	letters := []rune("АБВГДЕЖИКЛМНПРСТУФХЦШЩЭЮЯ")
	for i, a := range r.Appendices {
		label := "ПРИЛОЖЕНИЕ " + string(letters[i])
		tail += index.heading(label, "center", true) + reportP("(справочное)", "center", false, false, false) + reportP(a.Title, "center", true, false, false) + reportText(a.Text)
		index.entries[len(index.entries)-1].title = label + ". " + a.Title
	}
	contents := index.contents()
	if r.Book != nil && r.Book.Number == 1 {
		for i, title := range r.Book.Titles {
			if i > 0 {
				contents += reportP(fmt.Sprintf("Книга %d. %s", i+1, title), "left", false, false, false)
			}
		}
	}
	front = strings.Replace(front, "<!--MANGO_GOST_CONTENTS-->", contents, 1)
	const relNS = "http://schemas.openxmlformats.org/package/2006/relationships"
	rels := parts["word/_rels/document.xml.rels"]
	if len(rels) == 0 {
		rels = []byte(`<Relationships xmlns="` + relNS + `"/>`)
	}
	rroot, e := parse(rels)
	if e != nil {
		return fail(e)
	}
	ids := map[string]bool{}
	hasSettings := false
	for _, n := range rroot.children {
		ids[attribute(n, "Id")] = true
		if strings.HasSuffix(attribute(n, "Type"), "/settings") {
			hasSettings = true
		}
	}
	id := "mangoGostFooter"
	for ids[id] {
		id += "x"
	}
	footer := "mango-gost-footer.xml"
	for parts["word/"+footer] != nil {
		footer = "x" + footer
	}
	const officeNS = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	rels, e = appendXML(rels, `<Relationship xmlns="`+relNS+`" Id="`+id+`" Type="`+officeNS+`/footer" Target="`+footer+`"/>`)
	if e != nil {
		return fail(e)
	}
	parts["word/"+footer] = []byte(`<w:ftr xmlns:w="` + ns + `"><w:p><w:pPr><w:jc w:val="center"/></w:pPr>` + reportField("PAGE") + `</w:p></w:ftr>`)
	firstID, firstFooter := id+"First", "first-"+footer
	for ids[firstID] {
		firstID += "x"
	}
	for parts["word/"+firstFooter] != nil {
		firstFooter = "x" + firstFooter
	}
	rels, e = appendXML(rels, `<Relationship xmlns="`+relNS+`" Id="`+firstID+`" Type="`+officeNS+`/footer" Target="`+firstFooter+`"/>`)
	if e != nil {
		return fail(e)
	}
	parts["word/"+firstFooter] = []byte(`<w:ftr xmlns:w="` + ns + `">` + reportP(r.City+" "+strconv.Itoa(r.Year), "center", false, false, false) + `</w:ftr>`)
	sec := `<w:sectPr><w:footerReference xmlns:r="` + officeNS + `" w:type="default" r:id="` + id + `"/><w:footerReference xmlns:r="` + officeNS + `" w:type="first" r:id="` + firstID + `"/><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1134" w:right="850" w:bottom="1134" w:left="1701" w:header="720" w:footer="720" w:gutter="0"/><w:pgNumType w:start="1"/><w:titlePg/></w:sectPr>`
	if r.Book != nil {
		sec = strings.Replace(sec, `w:start="1"`, fmt.Sprintf(`w:start="%d"`, r.Book.FirstPage), 1)
		review.Applied = append(review.Applied, "Титульный лист и содержание выбранной книги; начальные номера из формы")
		review.Manual = append(review.Manual, "Сверьте общие реквизиты всех книг и сквозные номера после окончательной пагинации")
	}
	doc, e = applyEdits(doc, []edit{{body.openEnd, body.closeStart, front + main + tail + sec}})
	if e != nil {
		return fail(e)
	}
	parts["word/document.xml"] = doc
	settings := parts["word/settings.xml"]
	if len(settings) == 0 {
		settings = []byte(`<w:settings xmlns:w="` + ns + `"/>`)
	}
	sroot, e := parse(settings)
	if e != nil {
		return fail(e)
	}
	if existing := child(sroot, "updateFields"); existing != nil {
		settings, e = applyEdits(settings, []edit{{existing.start, existing.end, prop("updateFields", `w:val="true"`)}})
	} else {
		settings, e = appendXML(settings, prop("updateFields", `w:val="true"`))
	}
	if e != nil {
		return fail(e)
	}
	parts["word/settings.xml"] = settings
	if !hasSettings {
		sid := "mangoGostSettings"
		for ids[sid] {
			sid += "x"
		}
		rels, e = appendXML(rels, `<Relationship xmlns="`+relNS+`" Id="`+sid+`" Type="`+officeNS+`/settings" Target="settings.xml"/>`)
		if e != nil {
			return fail(e)
		}
	}
	parts["word/_rels/document.xml.rels"] = rels
	types := parts["[Content_Types].xml"]
	troot, e := parse(types)
	if e != nil {
		return fail(e)
	}
	haveSettings := false
	for _, n := range troot.children {
		if attribute(n, "PartName") == "/word/settings.xml" {
			haveSettings = true
		}
	}
	const typesNS = "http://schemas.openxmlformats.org/package/2006/content-types"
	add := `<Override xmlns="` + typesNS + `" PartName="/word/` + footer + `" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/>`
	add += `<Override xmlns="` + typesNS + `" PartName="/word/` + firstFooter + `" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/>`
	if !haveSettings {
		add += `<Override xmlns="` + typesNS + `" PartName="/word/settings.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.settings+xml"/>`
	}
	types, e = appendXML(types, add)
	if e != nil {
		return fail(e)
	}
	parts["[Content_Types].xml"] = types
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	names := make([]string, 0, len(parts))
	for name := range parts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if strings.HasSuffix(name, ".xml") || strings.HasSuffix(name, ".rels") {
			if _, e = parse(parts[name]); e != nil {
				return fail(fmt.Errorf("некорректный XML %s: %w", name, e))
			}
		}
		part, e := w.Create(name)
		if e != nil {
			return fail(e)
		}
		if _, e = part.Write(parts[name]); e != nil {
			return fail(e)
		}
	}
	if e = w.Close(); e != nil {
		return fail(e)
	}
	if e = mangodocs.Validate(out.Bytes(), "docx"); e != nil {
		return fail(e)
	}
	if r.ResearchNumber == "" || r.ReportNumber == "" {
		review.Manual = append(review.Manual, "Регистрационные номера не заполнены: внесите их после присвоения")
	}
	return out.Bytes(), review, nil
}
func childSafe(n *node, name string) *node {
	if c := child(n, name); c != nil {
		return c
	}
	return &node{}
}

// Change paragraph/run properties without dropping bookmarks, hyperlinks or
// reference anchors in a heading. Numeric prefixes split across runs are rejected.
func headingEdits(data []byte, n *node, number string, level int) ([]edit, error) {
	values := map[string]string{
		"pStyle": "", "numPr": "", "keepNext": prop("keepNext", ""),
		"spacing": prop("spacing", `w:line="360" w:lineRule="auto" w:before="0" w:after="0"`),
		"ind":     prop("ind", `w:firstLine="709"`), "jc": prop("jc", `w:val="left"`),
		"outlineLvl":          prop("outlineLvl", fmt.Sprintf(`w:val="%d"`, level-1)),
		"suppressAutoHyphens": prop("suppressAutoHyphens", `w:val="true"`),
	}
	if level == 1 {
		values["pageBreakBefore"] = prop("pageBreakBefore", "")
	}
	edits := []edit{properties(data, n, "pPr", values, pOrder)}
	var texts []*node
	var walk func(*node)
	walk = func(v *node) {
		if v.name.Space == ns && v.name.Local == "r" {
			edits = append(edits, properties(data, v, "rPr", map[string]string{
				"rFonts": prop("rFonts", `w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:cs="Times New Roman"`),
				"b":      prop("b", ""), "bCs": prop("bCs", ""), "sz": prop("sz", `w:val="28"`), "szCs": prop("szCs", `w:val="28"`), "color": prop("color", `w:val="000000"`),
			}, rOrder))
		}
		if v.name.Space == ns && v.name.Local == "t" {
			texts = append(texts, v)
		}
		for _, c := range v.children {
			if c.name.Space == ns && (c.name.Local == "rPr" || c.name.Local == "pPr") {
				continue
			}
			walk(c)
		}
	}
	walk(n)
	if len(texts) == 0 {
		return nil, errors.New("заголовок должен содержать текст")
	}
	full := nodeText(data, n)
	prefix := headingNumber.FindString(full)
	if prefix != "" {
		var first string
		_ = xml.Unmarshal(data[texts[0].start:texts[0].end], &first)
		if !strings.HasPrefix(first, prefix) {
			return nil, errors.New("номер заголовка разделён на фрагменты; объедините номер в одну строку текста")
		}
		first = number + " " + strings.TrimPrefix(first, prefix)
		if len(texts) == 1 {
			first = strings.TrimRight(first, ". ")
		}
		edits = append(edits, edit{texts[0].openEnd, texts[0].closeStart, escaped(first)})
	} else {
		at := n.openEnd
		if pp := child(n, "pPr"); pp != nil {
			at = pp.end
		}
		edits = append(edits, edit{at, at, `<w:r><w:rPr><w:b/><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman"/><w:sz w:val="28"/></w:rPr><w:t xml:space="preserve">` + number + ` </w:t></w:r>`})
	}
	if len(texts) > 1 || prefix == "" {
		last := texts[len(texts)-1]
		var s string
		_ = xml.Unmarshal(data[last.start:last.end], &s)
		trimmed := strings.TrimRight(s, ". ")
		if trimmed != s {
			edits = append(edits, edit{last.openEnd, last.closeStart, escaped(trimmed)})
		}
	}
	return edits, nil
}
func appendixText(items []Appendix) string {
	var b strings.Builder
	for _, a := range items {
		b.WriteString(a.Text + "\n")
	}
	return b.String()
}
func (r Report) front(tables, pictures int, index *reportIndex) string {
	var b strings.Builder
	onTitle := true
	add := func(s, align string, bold bool) {
		if s != "" {
			p := reportP(s, align, bold, false, false)
			if onTitle {
				p = strings.Replace(p, `w:line="360"`, `w:line="240"`, 1)
			}
			b.WriteString(p)
		}
	}
	add(r.Ministry, "center", false)
	add(strings.ToUpper(r.Organization), "center", false)
	add("("+strings.ToUpper(r.Abbreviation)+")", "center", false)
	add(" ", "left", false)
	add("УДК "+r.UDC, "left", false)
	if r.ResearchNumber != "" {
		add("Регистрационный номер НИР "+r.ResearchNumber, "left", false)
	}
	if r.ReportNumber != "" {
		add("Регистрационный номер отчёта "+r.ReportNumber, "left", false)
	}
	add(" ", "left", false)
	add("УТВЕРЖДАЮ", "right", false)
	add(r.Approver, "right", false)
	add("________________  «___» __________ "+strconv.Itoa(r.Year)+" г.", "right", false)
	add(" ", "left", false)
	add("ОТЧЁТ", "center", true)
	add("О НАУЧНО-ИССЛЕДОВАТЕЛЬСКОЙ РАБОТЕ", "center", true)
	if strings.EqualFold(strings.TrimSpace(r.Topic), strings.TrimSpace(r.Title)) {
		add(strings.ToUpper(r.Title), "center", true)
	} else {
		add(r.Topic, "center", false)
		add("по теме:", "center", false)
		add(strings.ToUpper(r.Title), "center", true)
	}
	kind := "заключительный"
	if r.Kind == "interim" {
		kind = "промежуточный"
	}
	add("("+kind+")", "center", false)
	if r.Book != nil {
		add(fmt.Sprintf("Книга %d", r.Book.Number), "center", false)
		add(r.Book.Titles[r.Book.Number-1], "center", false)
	}
	if r.Kind == "interim" {
		add("Этап "+strconv.Itoa(r.Stage), "center", false)
	}
	add(r.Code, "center", false)
	add(r.Supervisor, "left", false)
	add("________________  «___» __________ "+strconv.Itoa(r.Year)+" г.", "left", false)
	add(" ", "center", false)
	onTitle = false
	b.WriteString(reportP("СПИСОК ИСПОЛНИТЕЛЕЙ", "center", true, true, false))
	b.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="9355" w:type="dxa"/><w:tblLayout w:type="fixed"/><w:tblBorders><w:top w:val="nil"/><w:left w:val="nil"/><w:bottom w:val="nil"/><w:right w:val="nil"/><w:insideH w:val="nil"/><w:insideV w:val="nil"/></w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="3300"/><w:gridCol w:w="2500"/><w:gridCol w:w="3555"/></w:tblGrid>`)
	for _, a := range r.Authors {
		b.WriteString(`<w:tr><w:trPr><w:cantSplit/></w:trPr>`)
		for j, s := range []string{a.Role, "____________\nподпись, дата", a.Name + "\n(" + a.Sections + ")"} {
			b.WriteString(fmt.Sprintf(`<w:tc><w:tcPr><w:tcW w:w="%d" w:type="dxa"/></w:tcPr>`, []int{3300, 2500, 3555}[j]))
			for _, line := range strings.Split(s, "\n") {
				b.WriteString(reportP(line, "left", false, false, false))
			}
			b.WriteString(`</w:tc>`)
		}
		b.WriteString(`</w:tr>`)
	}
	b.WriteString(`</w:tbl><w:p/>`)
	b.WriteString(reportP("РЕФЕРАТ", "center", true, true, false))
	label, books := "Отчёт ", 1
	if r.Book != nil {
		label = fmt.Sprintf("Книга %d: ", r.Book.Number)
		books = len(r.Book.Titles)
	}
	b.WriteString(`<w:p><w:pPr><w:ind w:firstLine="709"/></w:pPr>` + reportRun(label) + reportField("NUMPAGES") + reportRun(fmt.Sprintf(" с., %d рис., %d табл., %d источн., %d прил.; отчёт в %d кн.", pictures, tables, len(r.Sources), len(r.Appendices), books)) + `</w:p>`)
	keys := make([]string, len(r.Keywords))
	for i, s := range r.Keywords {
		keys[i] = strings.ToUpper(strings.TrimSpace(s))
	}
	add(strings.Join(keys, ", "), "left", false)
	b.WriteString(reportText(r.Abstract))
	b.WriteString(reportP("СОДЕРЖАНИЕ", "center", true, true, false))
	b.WriteString("<!--MANGO_GOST_CONTENTS-->")
	for _, section := range []struct {
		title string
		items []Definition
	}{{"ТЕРМИНЫ И ОПРЕДЕЛЕНИЯ", r.Terms}, {"ПЕРЕЧЕНЬ СОКРАЩЕНИЙ И ОБОЗНАЧЕНИЙ", r.Abbreviations}} {
		if len(section.items) == 0 {
			continue
		}
		b.WriteString(index.heading(section.title, "center", true))
		items := append([]Definition(nil), section.items...)
		sort.SliceStable(items, func(i, j int) bool {
			return strings.Map(unicode.ToLower, items[i].Name) < strings.Map(unicode.ToLower, items[j].Name)
		})
		for _, d := range items {
			add(d.Name+" — "+d.Meaning, "left", false)
		}
	}
	b.WriteString(index.heading("ВВЕДЕНИЕ", "center", true))
	b.WriteString(reportText(r.Introduction))
	return b.String()
}

type reportIndexEntry struct {
	title, bookmark string
	level           int
}
type reportIndex struct {
	prefix  string
	next    int
	entries []reportIndexEntry
}

func (i *reportIndex) anchor(title string, level int) (reportIndexEntry, string, string) {
	id := strconv.Itoa(i.next)
	i.next++
	entry := reportIndexEntry{title, i.prefix + id, level}
	return entry, `<w:bookmarkStart w:id="` + id + `" w:name="` + entry.bookmark + `"/>`, `<w:bookmarkEnd w:id="` + id + `"/>`
}
func (i *reportIndex) heading(title, align string, page bool) string {
	entry, start, end := i.anchor(title, 1)
	i.entries = append(i.entries, entry)
	p := reportP(title, align, true, page, true)
	p = strings.Replace(p, "</w:pPr>", "</w:pPr>"+start, 1)
	return strings.Replace(p, "</w:p>", end+"</w:p>", 1)
}
func (i *reportIndex) contents() string {
	var b strings.Builder
	for _, e := range i.entries {
		b.WriteString(fmt.Sprintf(`<w:p><w:pPr><w:tabs><w:tab w:val="right" w:leader="dot" w:pos="9355"/></w:tabs><w:spacing w:line="360" w:lineRule="auto"/><w:ind w:left="%d" w:firstLine="0"/><w:jc w:val="left"/></w:pPr>`, (e.level-1)*283))
		b.WriteString(reportRun(e.title) + `<w:r><w:tab/></w:r>` + reportField("PAGEREF "+e.bookmark+" \\h"))
		b.WriteString(`</w:p>`)
	}
	return b.String()
}
