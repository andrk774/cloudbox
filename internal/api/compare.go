package api

import (
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/textext"
	"net/http"
	"strings"
	"unicode/utf8"
)

type revisionEdit struct {
	Kind string `json:"kind"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Bound the LCS matrix independently of input byte size. Never report
// equality for documents beyond this budget.
func revisionDiff(before, after string) ([]revisionEdit, bool) {
	split := func(text string) []string {
		var lines []string
		for _, line := range strings.SplitAfter(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
			if strings.TrimSpace(line) != "" {
				lines = append(lines, strings.TrimSuffix(line, "\n"))
			}
			if len(lines) > 1600 {
				break
			}
		}
		return lines
	}
	a, b := split(before), split(after)
	n, m := len(a), len(b)
	if n > 1600 || m > 1600 {
		return nil, false
	}
	dp := make([]uint16, (n+1)*(m+1))
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			k := i*(m+1) + j
			if a[i] == b[j] {
				dp[k] = 1 + dp[k+m+2]
			} else {
				dp[k] = max(dp[k+1], dp[k+m+1])
			}
		}
	}
	changes := []revisionEdit{}
	for i, j := 0, 0; i < n || j < m; {
		k := i*(m+1) + j
		switch {
		case i < n && j < m && a[i] == b[j]:
			i++
			j++
		case j == m || i < n && dp[k+m+1] >= dp[k+1]:
			changes = append(changes, revisionEdit{"removed", i + 1, a[i]})
			i++
		default:
			changes = append(changes, revisionEdit{"added", j + 1, b[j]})
			j++
		}
	}
	return changes, true
}

var comparisons = make(chan struct{}, 2)

func (s *Server) compareVersions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	id := r.PathValue("id")
	q := r.URL.Query()
	a, b := q.Get("from"), q.Get("to")
	if !files.ValidID(a) || !files.ValidID(b) || a == b {
		writeErr(w, 400, "Выберите две разные версии")
		return
	}
	perm, n, ok := s.acc(w, r, id, false)
	if !ok {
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
	if n.E2E || n.IsDir {
		writeErr(w, 422, "Нужен обычный документ без E2E")
		return
	}
	select {
	case comparisons <- struct{}{}:
		defer func() { <-comparisons }()
	default:
		writeErr(w, 429, "Повторите сравнение позже")
		return
	}
	texts := [2]string{}
	partial := strings.HasSuffix(strings.ToLower(n.Name), ".pdf") || n.Mime == "application/pdf"
	for i, v := range []string{a, b} {
		var size int64
		if err := s.DB.QueryRowContext(r.Context(), "SELECT size FROM versions WHERE node_id=$1 AND id=$2", id, v).Scan(&size); err != nil {
			writeErr(w, 404, "Версия недоступна")
			return
		}
		if size > 20<<20 {
			writeErr(w, 422, "Максимум 20 МиБ на версию")
			return
		}
		blob, _, err := s.Files.Open(r.Context(), perm.Owner, id, v)
		if err != nil {
			fail(w, err)
			return
		}
		texts[i], err = textext.Extract(r.Context(), n.Name, n.Mime, blob, size, s.Files.TmpDir)
		_ = blob.Close()
		if err != nil || strings.TrimSpace(texts[i]) == "" {
			writeErr(w, 422, "Не удалось извлечь текст")
			return
		}
		partial = partial || utf8.RuneCountInString(texts[i]) >= textext.MaxText
	}
	changes, ok := revisionDiff(texts[0], texts[1])
	if !ok {
		writeErr(w, 422, "Для сравнения доступно до 1600 строк на версию")
		return
	}
	current, node, ok := s.acc(w, r, id, false)
	if !ok {
		return
	}
	if node.E2E || current.Owner != perm.Owner {
		writeErr(w, 409, "Доступ изменился")
		return
	}
	writeJSON(w, 200, map[string]any{"changes": changes, "partial": partial})
}
