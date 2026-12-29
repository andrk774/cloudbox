package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/andrk774/cloudbox/internal/files"
)

func linkRequest(w http.ResponseWriter, r *http.Request, dst any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil || decoder.Decode(new(any)) != io.EOF {
		writeErr(w, 400, "Проверьте параметры ссылки.")
		return false
	}
	return true
}

func (s *Server) rotateLink(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if !linkRequest(w, r, &req) {
		return
	}
	if err := s.Files.RotateShare(r.Context(), userFrom(r).ID, r.PathValue("id"), req.Token); err != nil {
		fail(w, err)
		return
	}
	okJSON(w)
}

func (s *Server) shortenLink(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string    `json:"token"`
		Until time.Time `json:"expires_at"`
	}
	if !linkRequest(w, r, &req) {
		return
	}
	if !req.Until.After(time.Now()) {
		writeErr(w, 400, "Укажите будущую дату окончания.")
		return
	}
	if err := s.Files.ShortenShare(r.Context(), userFrom(r).ID, r.PathValue("id"), req.Token, req.Until); err != nil {
		fail(w, err)
		return
	}
	okJSON(w)
}

func (s *Server) reviewLinks(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	review, err := s.Files.ReviewLinks(r.Context(), userFrom(r).ID, r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, review)
}

func (s *Server) revokeLinks(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version string `json:"version"`
	}
	if !linkRequest(w, r, &req) {
		return
	}
	review, err := s.Files.RevokeLinks(r.Context(), userFrom(r).ID, r.PathValue("id"), req.Version)
	if errors.Is(err, files.ErrConflict) {
		writeErr(w, 409, "Список ссылок изменился. Проверьте его ещё раз.")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, review)
}

// Guest addresses are bearer capabilities. Keep them out of HTTP access logs.
func requestLogPath(path string) string {
	if strings.HasPrefix(path, "/api/public/") {
		return "/api/public/[private]"
	}
	if strings.HasPrefix(path, "/s/") {
		return "/s/[private]"
	}
	return path
}

func (s *Server) reviewMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Parent string `json:"parent"`
	}
	if !linkRequest(w, r, &req) {
		return
	}
	uid := userFrom(r).ID
	w.Header().Set("Cache-Control", "private, no-store")
	perm, _, ok := s.acc(w, r, r.PathValue("id"), true)
	if !ok {
		return
	}
	if perm.Owner != uid {
		// A collaborator can move within a grant but cannot inspect the album's audience.
		writeJSON(w, 200, map[string]bool{"restricted": true})
		return
	}
	review, err := s.Files.ReviewMove(r.Context(), uid, r.PathValue("id"), req.Parent)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, review)
}
