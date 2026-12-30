package api

import (
	"bytes"
	"context"
	"image/jpeg"
	"net/http"
	"sort"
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

func (s *Server) similarPhotos(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	var in struct {
		IDs []string `json:"ids"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if readJSON(r, &in) != nil || len(in.IDs) > photoLimit || len(in.IDs) == 1 {
		writeErr(w, 400, "Выберите от 2 до 60 снимков или используйте последние фото")
		return
	}
	for _, id := range in.IDs {
		if !files.ValidID(id) {
			writeErr(w, 400, "Неверный файл")
			return
		}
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
        ORDER BY n.updated_at DESC,n.id LIMIT $4`, uid, len(in.IDs) == 0, pq.Array(in.IDs), photoLimit)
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
	pairs := findPhotoPairs(valid)
	writeJSON(w, 200, map[string]any{"checked": len(valid), "skipped": max(len(photos), len(in.IDs)) - len(valid),
		"more": len(pairs) > 30, "pairs": pairs[:min(30, len(pairs))]})
}
