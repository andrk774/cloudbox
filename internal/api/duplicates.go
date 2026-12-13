package api

import (
	"net/http"
	"strconv"
)

type duplicateFile struct {
	Group  int64  `json:"group"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Copies int64  `json:"copies"`
}

func (s *Server) duplicates(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeErr(w, 400, "Invalid offset")
			return
		}
		offset = n
	}
	var disabled bool
	if err := s.DB.QueryRowContext(r.Context(), "SELECT coalesce((config->>'disable_duplicates')::boolean,false) FROM ai_settings WHERE id=1").Scan(&disabled); err != nil {
		fail(w, err)
		return
	}
	if disabled {
		writeErr(w, 403, "Поиск копий отключён администратором")
		return
	}
	// Scope the window before grouping. Never expose a content hash to clients.
	rows, err := s.DB.QueryContext(r.Context(), `
 WITH candidates AS (
   SELECT n.id,n.name,v.size,v.sha256,count(*) OVER (PARTITION BY v.size,v.sha256) AS copies
   FROM nodes n JOIN versions v ON v.id=n.current_version_id AND v.node_id=n.id AND v.owner_id=n.owner_id
   WHERE n.owner_id=$1 AND n.deleted_at IS NULL AND NOT n.is_dir AND NOT n.e2e
     AND v.size>0 AND v.sha256 ~ '^[a-f0-9]{64}$'
 )
 SELECT dense_rank() OVER (ORDER BY size DESC,sha256),id,name,size,copies
 FROM candidates WHERE copies>1 ORDER BY size DESC,sha256,id LIMIT 101 OFFSET $2`, userFrom(r).ID, offset)
	if err != nil {
		fail(w, err)
		return
	}
	defer rows.Close()
	items := make([]duplicateFile, 0, 101)
	for rows.Next() {
		var d duplicateFile
		if err := rows.Scan(&d.Group, &d.ID, &d.Name, &d.Size, &d.Copies); err != nil {
			fail(w, err)
			return
		}
		items = append(items, d)
	}
	if err := rows.Err(); err != nil {
		fail(w, err)
		return
	}
	more := len(items) > 100
	if more {
		items = items[:100]
	}
	writeJSON(w, 200, map[string]any{"items": items, "more": more})
}
