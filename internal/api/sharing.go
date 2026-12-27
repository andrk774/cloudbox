package api

import (
	"io/fs"
	"net/http"
	"time"
)

func (s *Server) sharingRoutes(mux *http.ServeMux) {
	h := mux.HandleFunc
	h("GET /api/connections", s.need(s.connectionList))
	h("POST /api/connections/{provider}/start", s.need(s.connectionStart))
	h("GET /api/connections/{provider}/callback", s.need(s.connectionCallback))
	h("DELETE /api/connections/{provider}", s.need(s.connectionDelete))
	h("GET /api/connections/{provider}/events", s.need(s.connectionEvents))
	h("GET /api/connections/{provider}/{kind}", s.need(s.connectionData))
	h("GET /api/connections/{provider}/chats/{id}/messages", s.need(s.connectionMessages))
	h("POST /api/connections/{provider}/chats/{id}/messages", s.need(s.connectionMessages))
	h("POST /api/connections/{provider}/chats/{id}/files", s.need(s.connectionFiles))
	h("GET /api/files/{id}/access", s.need(s.fileAccess))
	h("POST /api/user-shares", s.need(s.createUserShare))
	h("PATCH /api/user-shares/{id}", s.need(s.updateUserShare))
	h("DELETE /api/user-shares/{id}", s.need(s.deleteUserShare))
	h("GET /api/shared-with-me", s.need(s.sharedWithMe))
}

// SharingHandler complements an existing CloudBox. The host retains sessions,
// uploads, public links, reviews, the full-text indexer, and all call signaling.
func (s *Server) SharingHandler(compat fs.FS) http.Handler {
	mux := http.NewServeMux()
	s.sharingRoutes(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/access/events", s.need(s.accessEvents))
	mux.HandleFunc("GET /api/access/files/{id}", s.need(s.getFile))
	mux.HandleFunc("GET /api/search", s.need(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("scope") != "shared" {
			http.NotFound(w, r)
			return
		}
		s.search(w, r)
	}))
	// Do not expose the standalone shell or return a fallback HTML page for JS.
	for _, name := range []string{"app.js", "app.css", "views.js", "workspace.js", "share.js", "connections.js", "talk.js"} {
		content := compat
		if name == "connections.js" || name == "talk.js" {
			content = s.Web
		}
		mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, content, name)
		})
	}
	return s.middleware(mux)
}

// The accessory process uses a private hub with no chat or WebRTC routes.
// Forward only a refresh signal, never messages, files or memberships.
func (s *Server) accessEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "Потоковая передача недоступна")
		return
	}
	u := userFrom(r)
	sub := s.Talk.Hub.Subscribe(u.ID, u.Username)
	defer s.Talk.Hub.Unsubscribe(sub)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	write := func(data string) bool {
		if _, err := w.Write([]byte(data)); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	if !write("retry: 3000\n\n") {
		return
	}
	live := func() bool { current, _ := s.sessionUser(r); return current != nil && current.ID == u.ID }
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case _, ok := <-sub.C:
			if !ok || !live() || !write("event: access_changed\ndata: {}\n\n") {
				return
			}
		case <-ping.C:
			if !live() || !write(": ping\n\n") {
				return
			}
		}
	}
}
