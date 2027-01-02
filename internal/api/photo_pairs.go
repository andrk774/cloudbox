package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/andrk774/cloudbox/internal/files"
	"github.com/corona10/goimagehash"
	"github.com/lib/pq"
)

const photoLimit = 60

var photoJobs = make(chan struct{}, 1)

type photoCandidate struct {
	ID                      string `json:"id"`
	Name                    string `json:"name"`
	Size                    int64  `json:"size"`
	version, checksum, mime string
	hash                    *goimagehash.ImageHash
}

type photoPair struct {
	A, B     photoCandidate
	Distance int
}

// Compare thumbnails, never persist perceptual hashes or expose them to other
// accounts. Exact copies already have a separate report.
func findPhotoPairs(photos []photoCandidate) []photoPair {
	pairs := []photoPair{}
	for i, a := range photos {
		for _, b := range photos[:i] {
			if a.checksum != "" && a.checksum == b.checksum {
				continue
			}
			if distance, err := a.hash.Distance(b.hash); err == nil && distance <= 8 {
				pairs = append(pairs, photoPair{a, b, distance})
			}
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].Distance < pairs[j].Distance })
	return pairs
}

// An empty object or an empty ids list selects recent photos. Accept exactly
// one object, with at most one "ids" key, so an invalid selection cannot
// silently become a request for the recent-photo report.
func photoSelection(r io.Reader) ([]string, bool) {
	dec := json.NewDecoder(r)
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	var ids []string
	if dec.More() {
		if key, err := dec.Token(); err != nil || key != "ids" {
			return nil, false
		}
		if err := dec.Decode(&ids); err != nil || ids == nil || len(ids) == 1 || len(ids) > photoLimit {
			return nil, false
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		key := strings.ToLower(id)
		if !files.ValidID(id) || seen[key] {
			return nil, false
		}
		seen[key] = true
	}
	return ids, true
}

func (s *Server) similarPhotos(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	ids, ok := photoSelection(http.MaxBytesReader(w, r.Body, 8192))
	if !ok {
		writeErr(w, 400, "Выберите от 2 до 60 разных снимков или используйте последние фото")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	var disabled bool
	if err := s.DB.QueryRowContext(ctx, "SELECT coalesce((config->>'disable_duplicates')::boolean,false) FROM ai_settings WHERE id=1").Scan(&disabled); err != nil {
		fail(w, err)
		return
	}
	if disabled {
		writeErr(w, 403, "Поиск копий отключён администратором")
		return
	}
	select {
	case photoJobs <- struct{}{}:
		defer func() { <-photoJobs }()
	default:
		writeErr(w, 429, "Поиск уже выполняется. Повторите позже")
		return
	}
	uid := userFrom(r).ID
	rows, err := s.DB.QueryContext(ctx, `
        SELECT n.id,n.name,n.mime,v.id,v.size,v.sha256
        FROM nodes n JOIN versions v ON v.id=n.current_version_id AND v.node_id=n.id AND v.owner_id=n.owner_id
        WHERE n.owner_id=$1 AND n.deleted_at IS NULL AND NOT n.e2e AND NOT n.is_dir
          AND n.mime IN ('image/jpeg','image/png','image/webp') AND v.size BETWEEN 1 AND 20971520
          AND ($2 OR n.id=ANY($3::uuid[]))
        ORDER BY n.updated_at DESC,n.id LIMIT $4`, uid, len(ids) == 0, pq.Array(ids), photoLimit)
	if err != nil {
		fail(w, err)
		return
	}
	defer rows.Close()
	var photos []photoCandidate
	for rows.Next() {
		var f photoCandidate
		if err := rows.Scan(&f.ID, &f.Name, &f.mime, &f.version, &f.Size, &f.checksum); err != nil {
			fail(w, err)
			return
		}
		photos = append(photos, f)
	}
	if err := rows.Err(); err != nil {
		fail(w, err)
		return
	}
	valid := make([]photoCandidate, 0, len(photos))
	for _, p := range photos {
		if ctx.Err() != nil {
			break
		}
		thumb, err := s.Files.Thumbnail(ctx, &files.Node{ID: p.ID, OwnerID: uid, Mime: p.mime, VersionID: &p.version}, 128)
		if err != nil {
			continue
		}
		img, err := jpeg.Decode(bytes.NewReader(thumb))
		if err != nil {
			continue
		}
		p.hash, err = goimagehash.PerceptionHash(img)
		if err == nil {
			valid = append(valid, p)
		}
	}
	if ctx.Err() != nil {
		writeErr(w, 503, "Не удалось обработать все фото. Выберите меньше файлов")
		return
	}
	// Do not return stale names or pairs when a file changed during decoding.
	for _, p := range valid {
		n, err := s.Files.Get(ctx, uid, p.ID)
		if err != nil || n.E2E || n.VersionID == nil || *n.VersionID != p.version || n.Name != p.Name {
			writeErr(w, 409, "Файлы изменились. Запустите поиск ещё раз")
			return
		}
	}
	// Count only owner-visible candidates here. Ineligible or foreign IDs do
	// not imply a decoding failure. Keep partial reports if a pair is possible.
	if len(valid) < 2 && len(valid) < len(photos) {
		writeErr(w, http.StatusUnprocessableEntity, "Не удалось прочитать достаточно миниатюр. Выберите другие снимки")
		return
	}
	pairs := findPhotoPairs(valid)
	writeJSON(w, 200, map[string]any{"checked": len(valid), "skipped": max(len(photos), len(ids)) - len(valid),
		"more": len(pairs) > 30, "pairs": pairs[:min(30, len(pairs))]})
}
