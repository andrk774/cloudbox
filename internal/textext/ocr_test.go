package textext

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

func TestScanLimits(t *testing.T) {
	dir := t.TempDir()
	for _, raw := range []string{"/etc/passwd\n", "text", "\xff\xd8\xfftruncated", "\x89PNG\r\n\x1a\n"} {
		if _, err := OCR(t.Context(), strings.NewReader(raw), dir); !errors.Is(err, ErrUnsupported) {
			t.Fatal(err)
		}
	}
	var out textBuffer
	if _, err := io.Copy(&out, io.LimitReader(strings.NewReader(strings.Repeat("a", maxOCRText+1)), maxOCRText+1)); err == nil {
		t.Fatal("OCR output limit bypassed")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("temporary files left", err)
	}
}

func TestScanPDFPageLimit(t *testing.T) {
	if !OCRAvailable() {
		t.Skip("requires Tesseract and Poppler")
	}
	// Generate six pages so the limit can be verified without a binary fixture.
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	add := func(data string) {
		offsets = append(offsets, pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", len(offsets)-1, data)
	}
	add("<< /Type /Catalog /Pages 2 0 R >>")
	add("<< /Type /Pages /Count 6 /Kids [4 0 R 6 0 R 8 0 R 10 0 R 12 0 R 14 0 R] >>")
	add("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	for i := 0; i < 6; i++ {
		add(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 500 200] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+i*2))
		text := fmt.Sprintf("BT /F1 32 Tf 50 100 Td (Payment %d) Tj ET\n", 7000+i)
		add(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(text), text))
	}
	start := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), start)
	dir := t.TempDir()
	scan, err := OCR(t.Context(), &pdf, dir)
	if err != nil || scan.Pages != 5 || !scan.PDF || !strings.Contains(scan.Text, "7004") || strings.Contains(scan.Text, "7005") {
		t.Fatalf("invalid scan %+v %v", scan, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("pages left in temporary directory", err)
	}
}
