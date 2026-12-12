// Package docformat applies a bounded, explicit layout to a DOCX copy.
// It preserves all ZIP parts and text; it never asks a model to rewrite content.
package docformat

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"

	"github.com/andrk774/cloudbox/internal/mangodocs"
)

const ns = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

type Profile struct {
	Font   string  `json:"font"`
	Size   float64 `json:"size_pt"`
	Line   float64 `json:"line_spacing"`
	Left   float64 `json:"left_mm"`
	Right  float64 `json:"right_mm"`
	Top    float64 `json:"top_mm"`
	Bottom float64 `json:"bottom_mm"`
	Indent float64 `json:"indent_mm"`
	Align  string  `json:"alignment"`
}

func (p Profile) Validate() error {
	if p.Font != "Times New Roman" && p.Font != "Arial" && p.Font != "Calibri" {
		return errors.New("выберите Times New Roman, Arial или Calibri")
	}
	if p.Align != "left" && p.Align != "both" {
		return errors.New("выравнивание: left или both")
	}
	for _, r := range [][3]float64{{p.Size, 8, 24}, {p.Line, 1, 2}, {p.Left, 10, 40}, {p.Right, 10, 40}, {p.Top, 10, 40}, {p.Bottom, 10, 40}, {p.Indent, 0, 20}} {
		if math.IsNaN(r[0]) || math.IsInf(r[0], 0) || r[0] < r[1] || r[0] > r[2] {
			return errors.New("параметры оформления выходят за допустимые пределы")
		}
	}
	if p.Size*2 != math.Round(p.Size*2) {
		return errors.New("шаг размера шрифта: 0,5 пункта")
	}
	return nil
}

type node struct {
	name                            xml.Name
	attrs                           []xml.Attr
	start, openEnd, closeStart, end int
	children                        []*node
	parent                          *node
}

func parse(data []byte) (*node, error) {
	root := &node{}
	stack := []*node{root}
	d := xml.NewDecoder(bytes.NewReader(data))
	for {
		start := int(d.InputOffset())
		t, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		end := int(d.InputOffset())
		switch v := t.(type) {
		case xml.StartElement:
			if len(stack) > 128 {
				return nil, errors.New("XML too deep")
			}
			parent := stack[len(stack)-1]
			n := &node{name: v.Name, attrs: v.Attr, start: start, openEnd: end, parent: parent}
			parent.children = append(parent.children, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) < 2 {
				return nil, errors.New("invalid XML")
			}
			n := stack[len(stack)-1]
			n.closeStart = start
			n.end = end
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) != 1 || len(root.children) != 1 {
		return nil, errors.New("invalid XML root")
	}
	return root.children[0], nil
}
func child(n *node, name string) *node {
	for _, c := range n.children {
		if c.name.Space == ns && c.name.Local == name {
			return c
		}
	}
	return nil
}
func prop(name, attrs string) string { return `<w:` + name + ` xmlns:w="` + ns + `" ` + attrs + `/>` }

type edit struct {
	start, end int
	text       string
}

func properties(data []byte, parent *node, name string, values map[string]string, order []string) edit {
	p := child(parent, name)
	var fragments []struct {
		rank int
		text string
	}
	rank := func(n string) int {
		for i, k := range order {
			if k == n {
				return i
			}
		}
		return len(order)
	}
	if p != nil {
		for _, c := range p.children {
			if c.name.Space == ns {
				if _, ok := values[c.name.Local]; ok {
					continue
				}
			}
			fragments = append(fragments, struct {
				rank int
				text string
			}{rank(c.name.Local), string(data[c.start:c.end])})
		}
	}
	for k, v := range values {
		fragments = append(fragments, struct {
			rank int
			text string
		}{rank(k), v})
	}
	sort.SliceStable(fragments, func(i, j int) bool { return fragments[i].rank < fragments[j].rank })
	text := `<w:` + name + ` xmlns:w="` + ns + `">`
	for _, f := range fragments {
		text += f.text
	}
	text += `</w:` + name + `>`
	if p != nil {
		return edit{p.start, p.end, text}
	}
	if parent.openEnd == parent.end {
		open := string(data[parent.start:parent.openEnd])
		tag := strings.Fields(strings.TrimPrefix(open, "<"))[0]
		tag = strings.TrimSuffix(strings.TrimSuffix(tag, ">"), "/")
		return edit{parent.start, parent.end, strings.TrimSuffix(open, "/>") + ">" + text + "</" + tag + ">"}
	}
	return edit{parent.openEnd, parent.openEnd, text}
}

var pOrder = strings.Fields("pStyle keepNext keepLines pageBreakBefore framePr widowControl numPr suppressLineNumbers pBdr shd tabs suppressAutoHyphens kinsoku wordWrap overflowPunct topLinePunct autoSpaceDE autoSpaceDN bidi adjustRightInd snapToGrid spacing ind contextualSpacing mirrorIndents suppressOverlap jc textDirection textAlignment textboxTightWrap outlineLvl divId cnfStyle rPr sectPr pPrChange")
var rOrder = strings.Fields("rStyle rFonts b bCs i iCs caps smallCaps strike dstrike outline shadow emboss imprint noProof snapToGrid vanish webHidden color spacing w kern position sz szCs highlight u effect bdr shd fitText vertAlign rtl cs em lang eastAsianLayout specVanish oMath rPrChange")
var sectionOrder = strings.Fields("headerReference footerReference footnotePr endnotePr type pgSz pgMar paperSrc pgBorders lnNumType pgNumType cols formProt vAlign noEndnote titlePg textDirection bidi rtlGutter docGrid printerSettings sectPrChange")

func Apply(data []byte, p Profile) ([]byte, error) {
	if e := p.Validate(); e != nil {
		return nil, e
	}
	if e := mangodocs.Validate(data, "docx"); e != nil {
		return nil, e
	}
	z, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for _, f := range z.File {
		if f.Name != "word/document.xml" {
			if e := writer.Copy(f); e != nil {
				return nil, e
			}
			continue
		}
		rc, e := f.Open()
		if e != nil {
			return nil, e
		}
		body, e := io.ReadAll(io.LimitReader(rc, mangodocs.MaxDocumentBytes+1))
		rc.Close()
		if e != nil {
			return nil, e
		}
		root, e := parse(body)
		if e != nil {
			return nil, e
		}
		if root.name.Space != ns || root.name.Local != "document" {
			return nil, errors.New("поддерживается стандартный Word DOCX")
		}
		var changes []edit
		var visit func(*node, bool)
		visit = func(n *node, special bool) {
			if n.name.Space != ns {
				for _, c := range n.children {
					visit(c, special)
				}
				return
			}
			if n.name.Local == "p" {
				if pp := child(n, "pPr"); pp != nil {
					if child(pp, "sectPr") != nil {
						special = true
					}
					if style := child(pp, "pStyle"); style != nil {
						for _, a := range style.attrs {
							if a.Name.Local == "val" && a.Value != "Normal" && a.Value != "BodyText" {
								special = true
							}
						}
					}
				}
				if !special {
					values := map[string]string{"spacing": prop("spacing", fmt.Sprintf(`w:line="%d" w:lineRule="auto" w:after="0" w:before="0"`, int(math.Round(p.Line*240)))), "jc": prop("jc", `w:val="`+p.Align+`"`)}
					table := false
					for a := n.parent; a != nil; a = a.parent {
						if a.name.Local == "tc" && a.name.Space == ns {
							table = true
						}
					}
					if !table {
						values["ind"] = prop("ind", fmt.Sprintf(`w:firstLine="%d"`, twips(p.Indent)))
					}
					changes = append(changes, properties(body, n, "pPr", values, pOrder))
				}
			}
			if n.name.Local == "r" && !special {
				changes = append(changes, properties(body, n, "rPr", map[string]string{"rFonts": prop("rFonts", fmt.Sprintf(`w:ascii="%s" w:hAnsi="%s" w:cs="%s" w:eastAsia="%s"`, p.Font, p.Font, p.Font, p.Font)), "sz": prop("sz", fmt.Sprintf(`w:val="%d"`, int(p.Size*2))), "szCs": prop("szCs", fmt.Sprintf(`w:val="%d"`, int(p.Size*2)))}, rOrder))
			}
			if n.name.Local == "sectPr" {
				// Replace only page size and margins; keep references, columns and section breaks.
				replacement := propertiesForSection(body, n, p)
				changes = append(changes, replacement)
				return
			}
			for _, c := range n.children {
				if c.name.Space == ns && (c.name.Local == "pPr" || c.name.Local == "rPr") {
					if c.name.Local == "pPr" {
						if section := child(c, "sectPr"); section != nil {
							visit(section, true)
						}
					}
					continue
				}
				visit(c, special)
			}
		}
		visit(root, false)
		sort.SliceStable(changes, func(i, j int) bool { return changes[i].start < changes[j].start })
		var result bytes.Buffer
		pos := 0
		for _, c := range changes {
			if c.start < pos {
				return nil, errors.New("перекрывающиеся свойства документа")
			}
			result.Write(body[pos:c.start])
			result.WriteString(c.text)
			pos = c.end
		}
		result.Write(body[pos:])
		if _, e = parse(result.Bytes()); e != nil {
			return nil, e
		}
		h := f.FileHeader
		h.Method = zip.Deflate
		w, e := writer.CreateHeader(&h)
		if e != nil {
			return nil, e
		}
		if _, e = w.Write(result.Bytes()); e != nil {
			return nil, e
		}
	}
	if e := writer.Close(); e != nil {
		return nil, e
	}
	if e := mangodocs.Validate(out.Bytes(), "docx"); e != nil {
		return nil, e
	}
	return out.Bytes(), nil
}
func twips(mm float64) int { return int(math.Round(mm * 1440 / 25.4)) }
func propertiesForSection(data []byte, n *node, p Profile) edit {
	// Reuse property ordering with a synthetic parent, preserving the original section.
	parent := &node{children: []*node{n}}
	return properties(data, parent, "sectPr", map[string]string{"pgSz": prop("pgSz", `w:w="11906" w:h="16838"`), "pgMar": prop("pgMar", fmt.Sprintf(`w:left="%d" w:right="%d" w:top="%d" w:bottom="%d" w:header="720" w:footer="720" w:gutter="0"`, twips(p.Left), twips(p.Right), twips(p.Top), twips(p.Bottom)))}, sectionOrder)
}
