package api

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/textext"
)

type scanPNG struct{ data bytes.Buffer }

func (p *scanPNG) Write(b []byte) (int, error) {
	if p.data.Len()+len(b) > 10<<20 {
		return 0, errors.New("image too large")
	}
	return p.data.Write(b)
}

// Render one page only, in a private directory without application credentials.
// Range, resolution, process lifetime and output are bounded independently.
func renderScanPage(ctx context.Context, tmp string, src io.Reader, page int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(tmp, "compare-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	input, err := io.ReadAll(io.LimitReader(src, textext.MaxOCRBytes+1))
	if err != nil || len(input) > textext.MaxOCRBytes || !bytes.HasPrefix(input, []byte("%PDF-")) {
		return nil, errors.New("expected PDF")
	}
	p := strconv.Itoa(page)
	cmd := exec.CommandContext(ctx, "pdftoppm", "-q", "-f", p, "-l", p, "-singlefile", "-scale-to", "1400", "-png", "-")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir, "OMP_THREAD_LIMIT=1"}
	cmd.Stdin = bytes.NewReader(input)
	var out scanPNG
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	raw := out.data.Bytes()
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width > 1401 || cfg.Height > 1401 {
		return nil, errors.New("invalid PDF page")
	}
	return raw, nil
}

func (s *Server) scanPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	id, v := r.PathValue("id"), r.URL.Query().Get("version")
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if !files.ValidID(id) || !files.ValidID(v) || err != nil || page < 1 || page > 500 {
		writeErr(w, 400, "Нужны версия и номер страницы от 1 до 500")
		return
	}
	perm, n, ok := s.acc(w, r, id, false)
	if !ok {
		return
	}
	if n.E2E || n.IsDir || n.Mime != "application/pdf" {
		writeErr(w, 422, "Выберите PDF без E2E")
		return
	}
	var disabled bool
	if err := s.DB.QueryRowContext(r.Context(), "SELECT coalesce((config->>'disable_comparison')::boolean,false) FROM ai_settings WHERE id=1").Scan(&disabled); err != nil {
		fail(w, err)
		return
	}
	if disabled {
		writeErr(w, 403, "Сравнение отключено администратором")
		return
	}
	select {
	case comparisons <- struct{}{}:
		defer func() { <-comparisons }()
	default:
		writeErr(w, 429, "Повторите сравнение позже")
		return
	}
	blob, node, err := s.Files.Open(r.Context(), perm.Owner, id, v)
	if err != nil {
		fail(w, err)
		return
	}
	defer blob.Close()
	if node.E2E || node.Size > textext.MaxOCRBytes {
		writeErr(w, 422, "Нужен обычный PDF до 20 МиБ")
		return
	}
	data, err := renderScanPage(r.Context(), s.Files.TmpDir, blob, page)
	if err != nil {
		writeErr(w, 422, "Страница недоступна. Проверьте номер и формат PDF")
		return
	}
	current, file, ok := s.acc(w, r, id, false)
	if !ok {
		return
	}
	if file.E2E || current.Owner != perm.Owner {
		writeErr(w, 409, "Доступ изменился")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(data)
}
