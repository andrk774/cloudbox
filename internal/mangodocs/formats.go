package mangodocs

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

const MaxDocumentBytes int64 = 32 << 20

func Format(name string) string { return strings.ToLower(strings.TrimPrefix(path.Ext(name), ".")) }
func Supported(ext string) bool {
	return ext == "docx" || ext == "xlsx" || ext == "pptx" || ext == "pdf"
}

// Validate checks the container before handing bytes to the engine. It does not
// claim semantic OOXML fidelity or antivirus scanning.
func Validate(data []byte, ext string) error {
	var expanded uint64
	return validateContainer(data, ext, 0, &expanded)
}
func validateContainer(data []byte, ext string, depth int, expanded *uint64) error {
	if int64(len(data)) > MaxDocumentBytes {
		return errors.New("document exceeds 32 MiB")
	}
	if ext == "pdf" {
		if !bytes.HasPrefix(data, []byte("%PDF-")) {
			return errors.New("invalid PDF")
		}
		return nil
	}
	required := map[string]string{"docx": "word/document.xml", "xlsx": "xl/workbook.xml", "pptx": "ppt/presentation.xml"}[ext]
	if required == "" {
		return errors.New("unsupported format")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	if len(z.File) > 10000 {
		return errors.New("too many ZIP entries")
	}
	seen := map[string]bool{}
	for _, f := range z.File {
		name := f.Name
		low := strings.ToLower(name)
		if f.FileInfo().IsDir() {
			clean := strings.TrimSuffix(name, "/")
			if path.Clean(clean) != clean || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || strings.Contains(clean, "\\") {
				return errors.New("invalid ZIP directory")
			}
			continue
		}
		if path.Clean(name) != name || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") || seen[name] {
			return errors.New("invalid ZIP path")
		}
		if strings.Contains(low, "vbaproject") || strings.Contains(low, "/activex/") {
			return errors.New("active/embedded content is disabled")
		}
		if f.UncompressedSize64 > 32<<20 {
			return errors.New("expanded entry too large")
		}
		*expanded += f.UncompressedSize64
		if *expanded > 128<<20 {
			return errors.New("expanded document too large")
		}
		seen[name] = true
		if strings.Contains(low, "/embeddings/") {
			// Chart datasets are genuine OOXML workbooks, not executable OLE
			// packages. Validate them recursively under the same expansion budget.
			if depth != 0 || (ext != "pptx" && ext != "docx") || !strings.HasSuffix(low, ".xlsx") {
				return errors.New("active/embedded content is disabled")
			}
			rc, e := f.Open()
			if e != nil {
				return e
			}
			nested, e := io.ReadAll(io.LimitReader(rc, MaxDocumentBytes+1))
			rc.Close()
			if e != nil {
				return e
			}
			if e = validateContainer(nested, "xlsx", depth+1, expanded); e != nil {
				return e
			}
		}
		if strings.HasSuffix(low, ".xml") || strings.HasSuffix(low, ".rels") {
			rc, e := f.Open()
			if e != nil {
				return e
			}
			d, e := io.ReadAll(io.LimitReader(rc, (32<<20)+1))
			rc.Close()
			if e != nil {
				return e
			}
			if bytes.Contains(bytes.ToUpper(d), []byte("<!DOCTYPE")) {
				return errors.New("DTD not allowed")
			}
			dec := xml.NewDecoder(bytes.NewReader(d))
			for {
				_, e = dec.Token()
				if e == io.EOF {
					break
				}
				if e != nil {
					return fmt.Errorf("invalid XML: %w", e)
				}
			}
			// External hyperlink relationships are permitted; external images/data are not.
			if strings.HasSuffix(low, ".rels") {
				var rel struct {
					Items []struct {
						Mode string `xml:"TargetMode,attr"`
						Type string `xml:"Type,attr"`
					} `xml:"Relationship"`
				}
				if e = xml.Unmarshal(d, &rel); e != nil {
					return e
				}
				for _, r := range rel.Items {
					if r.Mode == "External" && !strings.HasSuffix(r.Type, "/hyperlink") {
						return errors.New("external document resources disabled")
					}
				}
			}
		}
	}
	if !seen[required] || !seen["[Content_Types].xml"] || !seen["_rels/.rels"] {
		return errors.New("missing OOXML parts")
	}
	return nil
}

func Template(ext string) ([]byte, error) {
	var main, kind, body string
	parts := map[string]string{}
	switch ext {
	case "docx":
		main = "word/document.xml"
		kind = "wordprocessingml.document"
		body = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p/><w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440"/></w:sectPr></w:body></w:document>`
	case "xlsx":
		main = "xl/workbook.xml"
		kind = "spreadsheetml.sheet"
		body = `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Лист 1" sheetId="1" r:id="rId1"/></sheets></workbook>`
		parts["xl/_rels/workbook.xml.rels"] = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`
		parts["xl/worksheets/sheet1.xml"] = `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData/></worksheet>`
	case "pptx":
		main = "ppt/presentation.xml"
		kind = "presentationml.presentation"
		body = `<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"><p:sldSz cx="12192000" cy="6858000"/><p:notesSz cx="6858000" cy="9144000"/></p:presentation>`
	default:
		return nil, errors.New("template format not supported")
	}
	parts[main] = body
	extra := ""
	if ext == "xlsx" {
		extra = `<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`
	}
	parts["[Content_Types].xml"] = `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/` + main + `" ContentType="application/vnd.openxmlformats-officedocument.` + kind + `.main+xml"/>` + extra + `</Types>`
	parts["_rels/.rels"] = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="` + main + `"/></Relationships>`
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, s := range parts {
		w, e := zw.Create(name)
		if e != nil {
			return nil, e
		}
		if _, e = w.Write([]byte(s)); e != nil {
			return nil, e
		}
	}
	if e := zw.Close(); e != nil {
		return nil, e
	}
	return buf.Bytes(), nil
}
