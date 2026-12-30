package textext

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const MaxOCRBytes = 20 << 20
const maxOCRPages = 5
const maxOCRText = 128 << 10

// The runtime image includes both dictionaries. An installation missing either
// language must not silently produce an English-only transcript.
var OCRAvailable = sync.OnceValue(func() bool {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	langs, err := exec.CommandContext(ctx, "tesseract", "--list-langs").Output()
	if err != nil {
		return false
	}
	var ru, en bool
	for _, l := range strings.Fields(string(langs)) {
		ru = ru || l == "rus"
		en = en || l == "eng"
	}
	return ru && en
})

type Scan struct {
	Text  string `json:"text"`
	Pages int    `json:"pages"`
	PDF   bool   `json:"pdf"`
}

type textBuffer struct{ buffer bytes.Buffer }

func (b *textBuffer) Write(p []byte) (int, error) {
	if b.buffer.Len()+len(p) > maxOCRText {
		return 0, errors.New("OCR output too large")
	}
	return b.buffer.Write(p)
}

// Use only a private directory, generated names, validated image formats and
// an explicit page limit. Do not pass arbitrary file contents as an OCR file
// list, or forward the application's environment (including provider keys).
func ocrCmd(ctx context.Context, dir, tool string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = dir
	cmd.Env = []string{"OMP_THREAD_LIMIT=1", "TMPDIR=" + dir, "HOME=" + dir}
	if prefix := os.Getenv("TESSDATA_PREFIX"); prefix != "" {
		cmd.Env = append(cmd.Env, "TESSDATA_PREFIX="+prefix)
	}
	return cmd
}

func OCR(ctx context.Context, r io.Reader, tmp string) (Scan, error) {
	var result Scan
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	raw, err := io.ReadAll(io.LimitReader(r, MaxOCRBytes+1))
	if err != nil || len(raw) > MaxOCRBytes {
		return result, ErrUnsupported
	}
	dir, err := os.MkdirTemp(tmp, "scan-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(dir)
	var names []string
	if bytes.HasPrefix(raw, []byte("%PDF-")) {
		result.PDF = true
		// No password prompts and no user-supplied path or options.
		cmd := ocrCmd(ctx, dir, "pdftoppm", "-q", "-l", strconv.Itoa(maxOCRPages), "-scale-to", "1900", "-gray", "-png", "-", "page")
		cmd.Stdin = bytes.NewReader(raw)
		if err = cmd.Run(); err != nil {
			return result, err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return result, err
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "page-") && filepath.Ext(entry.Name()) == ".png" && entry.Type().IsRegular() {
				names = append(names, entry.Name())
			}
		}
		if len(names) == 0 || len(names) > maxOCRPages {
			return result, ErrUnsupported
		}
	} else {
		var cfg image.Config
		switch {
		case bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")):
			cfg, err = png.DecodeConfig(bytes.NewReader(raw))
		case bytes.HasPrefix(raw, []byte("\xff\xd8\xff")):
			cfg, err = jpeg.DecodeConfig(bytes.NewReader(raw))
		default:
			return result, ErrUnsupported
		}
		if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 10000 || cfg.Height > 10000 || cfg.Width*cfg.Height > 20_000_000 {
			return result, ErrUnsupported
		}
		names = []string{"stdin"}
	}
	var b textBuffer
	for _, name := range names {
		cmd := ocrCmd(ctx, dir, "tesseract", name, "stdout", "-l", "rus+eng")
		if name == "stdin" {
			cmd.Stdin = bytes.NewReader(raw)
		}
		cmd.Stdout = &b
		if err = cmd.Run(); err != nil {
			return result, err
		}
		result.Pages++
		b.buffer.WriteByte('\n')
	}
	result.Text = strings.TrimSpace(clip(b.buffer.String()))
	if result.Text == "" {
		return Scan{}, errors.New("empty scan")
	}
	return result, nil
}
