package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/textext"
)

var scanWorkers = make(chan struct{}, 1)

// fileOCR is independent of configured AI providers. It reads exactly one
// current owner-authorized version and never sends the document off-host.
func (s *Server) fileOCR(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	_, n, ok := s.acc(w, r, r.PathValue("id"), false)
	if !ok {
		return
	}
	uid := userFrom(r).ID
	if n.OwnerID != uid {
		writeErr(w, 403, "Распознать текст может только владелец")
		return
	}
	if n.E2E || n.IsDir || n.VersionID == nil {
		writeErr(w, 422, "Нужен обычный файл без сквозного шифрования")
		return
	}
	ctx := r.Context()
	vid := *n.VersionID
	if r.Method == http.MethodGet {
		var indexed bool
		if err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM private_ocr WHERE node_id=$1 AND owner_id=$2 AND version_id=$3)", n.ID, uid, vid).Scan(&indexed); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"available": textext.OCRAvailable(), "indexed": indexed, "version_id": vid})
		return
	}
	var in struct {
		Version string `json:"version_id"`
		Index   bool   `json:"index"`
	}
	if readJSON(r, &in) != nil || !files.ValidID(in.Version) {
		writeErr(w, 422, "Выберите версию файла")
		return
	}
	if in.Version != vid || !s.aiDocumentValid(r, n, vid, true) {
		writeErr(w, 409, "Файл изменился. Откройте его заново.")
		return
	}
	if r.Method == http.MethodDelete {
		if _, err := s.DB.ExecContext(ctx, "DELETE FROM private_ocr WHERE node_id=$1 AND owner_id=$2 AND version_id=$3", n.ID, uid, vid); err != nil {
			fail(w, err)
			return
		}
		okJSON(w)
		return
	}
	if n.Size > textext.MaxOCRBytes {
		writeErr(w, 413, "Выберите файл до 20 МиБ")
		return
	}
	if !textext.OCRAvailable() {
		writeErr(w, 503, "Распознавание пока недоступно")
		return
	}
	if !s.allow(r, fmt.Sprintf("file-ocr-%d", uid), 10, time.Minute) {
		writeErr(w, 429, "Подождите минуту перед следующим распознаванием")
		return
	}
	select {
	case scanWorkers <- struct{}{}:
		defer func() { <-scanWorkers }()
	default:
		writeErr(w, 429, "Распознавание занято. Попробуйте чуть позже.")
		return
	}
	blob, current, err := s.Files.Open(ctx, uid, n.ID, vid)
	if err != nil {
		fail(w, err)
		return
	}
	defer blob.Close()
	if current.E2E || current.Size > textext.MaxOCRBytes {
		writeErr(w, 422, "Нужен обычный файл до 20 МиБ")
		return
	}
	scan, err := textext.OCR(ctx, blob, s.Files.TmpDir)
	if err != nil {
		writeErr(w, 422, "Не удалось прочитать текст. Проверьте качество скана и формат файла.")
		return
	}
	if in.Index {
		// Serialize with version changes and trash operations. No stale result
		// can be inserted after the trigger has discarded the previous version.
		saved, err := s.DB.ExecContext(ctx, `INSERT INTO private_ocr(node_id,version_id,owner_id,content,tsv)
            SELECT n.id,n.current_version_id,n.owner_id,$4,to_tsvector('russian',$4)||to_tsvector('simple',$4)
            FROM nodes n WHERE n.id=$1 AND n.owner_id=$2 AND n.current_version_id=$3
            AND NOT n.is_dir AND NOT n.e2e AND n.deleted_at IS NULL AND n.name=$5 FOR UPDATE OF n
            ON CONFLICT (node_id) DO UPDATE SET version_id=EXCLUDED.version_id,owner_id=EXCLUDED.owner_id,
            content=EXCLUDED.content,tsv=EXCLUDED.tsv`, n.ID, uid, vid, scan.Text, n.Name)
		if err != nil {
			fail(w, err)
			return
		}
		if count, err := saved.RowsAffected(); err != nil || count != 1 {
			writeErr(w, 409, "Файл изменился. Откройте его заново.")
			return
		}
	}
	if !s.aiDocumentValid(r, n, vid, true) {
		writeErr(w, 409, "Файл изменился. Откройте его заново.")
		return
	}
	writeJSON(w, 200, scan)
}
