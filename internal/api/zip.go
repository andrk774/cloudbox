package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/andrk774/cloudbox/internal/archivezip"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/metrics"
	"io"
	"net/http"
	"os"
	"time"
)

var zipSlots = make(chan struct{}, 2)

type zipSource struct {
	service *files.Service
	owner   int64
	guard   func(context.Context, string) error
}

func zipEntry(n *files.Node) archivezip.Entry {
	v := ""
	if n.VersionID != nil {
		v = *n.VersionID
	}
	return archivezip.Entry{ID: n.ID, Version: v, Name: n.Name, Directory: n.IsDir, Encrypted: n.E2E, Modified: n.UpdatedAt}
}
func (s zipSource) List(ctx context.Context, e archivezip.Entry) ([]archivezip.Entry, error) {
	if err := s.guard(ctx, e.ID); err != nil {
		return nil, err
	}
	nodes, err := s.service.List(ctx, s.owner, &e.ID)
	if err != nil {
		return nil, err
	}
	out := make([]archivezip.Entry, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, zipEntry(&n))
	}
	return out, nil
}
func (s zipSource) Open(ctx context.Context, e archivezip.Entry) (io.ReadCloser, int64, string, error) {
	if err := s.guard(ctx, e.ID); err != nil {
		return nil, 0, "", err
	}
	if e.Version == "" {
		return nil, 0, "", files.ErrNotFound
	}
	b, n, err := s.service.Open(ctx, s.owner, e.ID, e.Version)
	if err != nil {
		return nil, 0, "", err
	}
	return b, n.Size, n.SHA256, nil
}
func (s *Server) writeZip(w http.ResponseWriter, r *http.Request, owner int64, root *files.Node) {
	select {
	case zipSlots <- struct{}{}:
		defer func() { <-zipSlots }()
	default:
		writeErr(w, 429, "Подготовка других архивов ещё идёт. Повторите позже.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	f, err := os.CreateTemp(s.Files.TmpDir, "cloudbox-export-*.zip")
	if err != nil {
		writeErr(w, 507, "Недостаточно места для подготовки архива")
		return
	}
	defer os.Remove(f.Name())
	defer f.Close()
	hash := sha256.New()
	visited := make(map[string]struct{})
	guard := func(ctx context.Context, id string) error {
		inside, err := s.Files.IsInside(ctx, owner, root.ID, id)
		if err != nil {
			return err
		}
		if !inside {
			return files.ErrNotFound
		}
		if user := userFrom(r); user != nil {
			perm, _, err := s.Files.Access(ctx, user.ID, id)
			if err != nil {
				return err
			}
			if perm.Owner != owner {
				return files.ErrNotFound
			}
		} else {
			share, err := s.Files.ShareByToken(ctx, r.PathValue("token"))
			if err != nil {
				return err
			}
			if !s.shareAuthorized(r, share) || share.OwnerID != owner {
				return files.ErrForbidden
			}
			inside, err = s.Files.IsInside(ctx, owner, share.NodeID, id)
			if err != nil {
				return err
			}
			if !inside {
				return files.ErrNotFound
			}
		}
		visited[id] = struct{}{}
		return nil
	}
	report, err := archivezip.Build(ctx, zipSource{s.Files, owner, guard}, zipEntry(root), io.MultiWriter(f, hash))
	if err != nil || !report.Complete {
		writeJSON(w, 409, map[string]any{"error": "Архив не создан полностью. Исправьте ошибки и повторите выгрузку.", "report": report})
		return
	}
	// Access can change during preparation. Re-check before delivering private data.
	for id := range visited {
		if err := guard(ctx, id); err != nil {
			writeErr(w, 403, "Доступ к архиву изменился во время подготовки")
			return
		}
	}
	if userFrom(r) != nil {
		if _, _, ok := s.acc(w, r, root.ID, false); !ok {
			return
		}
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		writeErr(w, 500, "Не удалось прочитать подготовленный архив")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", contentDisposition("attachment", root.Name+".zip"))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Checksum-SHA256", hex.EncodeToString(hash.Sum(nil)))
	w.Header().Set("X-CloudBox-Archive-Complete", "true")
	cw := &countingWriter{ResponseWriter: w}
	http.ServeContent(cw, r, root.Name+".zip", time.Time{}, f)
	metrics.DownloadBytes.Add(cw.n)
}
