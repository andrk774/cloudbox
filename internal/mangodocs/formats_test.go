package mangodocs

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestCorpusContainers(t *testing.T) {
	count := 0
	for _, ext := range []string{"docx", "xlsx", "pptx", "pdf"} {
		paths, err := filepath.Glob(filepath.Join("..", "..", "tests", "corpus", ext, "*."+ext))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range paths {
			count++
			t.Run(filepath.Base(p), func(t *testing.T) {
				data, e := os.ReadFile(p)
				if e != nil {
					t.Fatal(e)
				}
				if e = Validate(data, ext); e != nil {
					t.Fatal(e)
				}
			})
		}
	}
	if count == 0 {
		t.Skip("corpus unavailable in packaged binary working directory")
	}
	if count != 35 {
		t.Fatalf("expected 35 fixtures, got %d", count)
	}
}

func TestTemplatesAreRealOOXML(t *testing.T) {
	for _, ext := range []string{"docx", "xlsx", "pptx"} {
		t.Run(ext, func(t *testing.T) {
			b, e := Template(ext)
			if e != nil {
				t.Fatal(e)
			}
			if e = Validate(b, ext); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestRejectActiveAndExternalResources(t *testing.T) {
	cases := map[string]map[string]string{
		"macro": {"word/vbaProject.bin": "macro"}, "embedded": {"word/embeddings/object.bin": "object"}, "traversal": {"../outside": "bad"},
		"doctype":        {"word/extra.xml": `<!DOCTYPE a [<!ENTITY b SYSTEM "file:///etc/passwd">]><a/>`},
		"external-image": {"word/_rels/document.xml.rels": `<Relationships><Relationship TargetMode="External" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="http://127.0.0.1/"/></Relationships>`},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			b, _ := Template("docx")
			zr, _ := zip.NewReader(bytes.NewReader(b), int64(len(b)))
			var out bytes.Buffer
			zw := zip.NewWriter(&out)
			for _, f := range zr.File {
				rc, _ := f.Open()
				w, _ := zw.Create(f.Name)
				io.Copy(w, rc)
				rc.Close()
			}
			for name, s := range extra {
				w, _ := zw.Create(name)
				w.Write([]byte(s))
			}
			zw.Close()
			if Validate(out.Bytes(), "docx") == nil {
				t.Fatal("unsafe document accepted")
			}
		})
	}
}
func TestEngineRoutes(t *testing.T) {
	for _, p := range []string{"doc/other/c", "cache/files/other/file.docx", "command", "converter", "web-apps/../command", "../../etc/passwd", "admin.json", "10.0.0-123/command.json", "themes.json/command", "plugins.json/../command"} {
		if enginePath(p, "mine") {
			t.Fatalf("unsafe route accepted: %s", p)
		}
	}
	for _, p := range []string{"doc/mine/c", "cache/files/mine/output.docx", "web-apps/apps/api/documents/api.js", "10.0.0-123/sdkjs/word/sdk-all.js", "plugins.json", "themes.json", "10.0.0-4ff8a7758a7ea91fc8f4d97f04f6fafc/plugins.json", "10.0.0-4ff8a7758a7ea91fc8f4d97f04f6fafc/themes.json"} {
		if !enginePath(p, "mine") {
			t.Fatalf("valid route denied: %s", p)
		}
	}
}
