package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andrk774/cloudbox/internal/files"
)

type formFile struct {
	Name string `json:"name"`
	Data []byte `json:"data"`
}
type formUpload struct {
	SubmissionID string     `json:"submission_id"`
	Files        []formFile `json:"files"`
}
type formReceipt struct {
	FolderID string              `json:"folder_id"`
	Files    []map[string]string `json:"files"`
}

// A separate capability, disabled by default: write this inbox only; never list/read arbitrary files.
func (s *Server) formInbox(w http.ResponseWriter, r *http.Request) {
	key := os.Getenv("CB_FORMS_KEY")
	owner, _ := strconv.ParseInt(os.Getenv("CB_FORMS_OWNER_ID"), 10, 64)
	parent := os.Getenv("CB_FORMS_FOLDER_ID")
	if len(key) < 32 || owner <= 0 || !files.ValidID(parent) {
		http.NotFound(w, r)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+key)) != 1 {
		http.Error(w, "Forbidden", 403)
		return
	}
	ctx := r.Context()
	root, e := s.Files.Get(ctx, owner, parent)
	if e != nil || !root.IsDir || root.E2E {
		http.Error(w, "Inbox unavailable", 409)
		return
	}
	var input formUpload
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 7<<20))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || !files.ValidID(input.SubmissionID) || len(input.Files) > 5 {
		http.Error(w, "Invalid submission", 422)
		return
	}
	if decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "Invalid body", 422)
		return
	}
	total := 0
	names := map[string]bool{}
	for _, f := range input.Files {
		total += len(f.Data)
		if f.Name == "" || f.Name == "." || f.Name == ".." || strings.ContainsAny(f.Name, "/\\\x00\r\n") || !utf8.ValidString(f.Name) || len(f.Name) > 180 || names[f.Name] || len(f.Data) == 0 || total > 4<<20 {
			http.Error(w, "Invalid files (maximum 5 files, 4 MiB total)", 422)
			return
		}
		names[f.Name] = true
	}
	canonical, _ := json.Marshal(input)
	digest := sha256.Sum256(canonical)
	hash := hex.EncodeToString(digest[:])
	// Session lock serializes retries across API replicas. File service uses its own transactions.
	conn, e := s.DB.Conn(ctx)
	if e != nil {
		http.Error(w, "Storage unavailable", 503)
		return
	}
	defer conn.Close()
	lockKey := "forms:" + strconv.FormatInt(owner, 10) + ":" + input.SubmissionID
	var locked bool
	if e = conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1,0))", lockKey).Scan(&locked); e != nil || !locked {
		http.Error(w, "Submission busy; retry", 503)
		return
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn.ExecContext(unlockCtx, "SELECT pg_advisory_unlock(hashtextextended($1,0))", lockKey)
	}()
	_, e = conn.ExecContext(ctx, `INSERT INTO form_inbox(owner_id,submission_id,payload_hash) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, owner, input.SubmissionID, hash)
	if e != nil {
		http.Error(w, "Storage unavailable", 503)
		return
	}
	var previous string
	var folder sql.NullString
	var result []byte
	e = conn.QueryRowContext(ctx, `SELECT payload_hash,folder_id,result FROM form_inbox WHERE owner_id=$1 AND submission_id=$2`, owner, input.SubmissionID).Scan(&previous, &folder, &result)
	if e != nil {
		http.Error(w, "Storage unavailable", 503)
		return
	}
	if previous != hash {
		http.Error(w, "Submission content conflict", 409)
		return
	}
	var saved *formReceipt
	if len(result) > 0 {
		saved = new(formReceipt)
		if json.Unmarshal(result, saved) != nil || !folder.Valid || saved.FolderID != folder.String || len(saved.Files) != len(input.Files) {
			http.Error(w, "Submission receipt conflict", 409)
			return
		}
	}
	var dir *files.Node
	if folder.Valid {
		dir, e = s.Files.Get(ctx, owner, folder.String)
		if e != nil || dir.ParentID == nil || *dir.ParentID != parent || !dir.IsDir || dir.E2E {
			http.Error(w, "Submission folder changed", 409)
			return
		}
	} else {
		name := "SocialNet-" + input.SubmissionID
		dir, e = s.Files.Lookup(ctx, owner, &parent, name)
		if errors.Is(e, files.ErrNotFound) {
			dir, e = s.Files.Mkdir(ctx, owner, &parent, name)
		}
		if e != nil || dir == nil || !dir.IsDir || dir.E2E {
			http.Error(w, "Cannot create submission folder", 409)
			return
		}
		_, e = conn.ExecContext(ctx, `UPDATE form_inbox SET folder_id=$3 WHERE owner_id=$1 AND submission_id=$2`, owner, input.SubmissionID, dir.ID)
		if e != nil {
			http.Error(w, "Storage unavailable", 503)
			return
		}
	}
	receipt := formReceipt{FolderID: dir.ID, Files: []map[string]string{}}
	for i, f := range input.Files {
		sum := sha256.Sum256(f.Data)
		expected := hex.EncodeToString(sum[:])
		node, err := s.Files.Lookup(ctx, owner, &dir.ID, f.Name)
		if saved != nil && (err != nil || node == nil || saved.Files[i]["id"] != node.ID || saved.Files[i]["name"] != f.Name || saved.Files[i]["sha256"] != expected) {
			http.Error(w, "Submission file changed", 409)
			return
		}
		if errors.Is(err, files.ErrNotFound) && saved == nil {
			node, err = s.Files.Write(ctx, owner, &dir.ID, f.Name, bytes.NewReader(f.Data))
		}
		if err != nil || node == nil || node.IsDir || node.E2E {
			http.Error(w, "Cannot store file; retry later", 503)
			return
		}
		var actual string
		err = conn.QueryRowContext(ctx, `SELECT v.sha256 FROM nodes n JOIN versions v ON v.id=n.current_version_id WHERE n.id=$1 AND n.owner_id=$2 AND n.deleted_at IS NULL`, node.ID, owner).Scan(&actual)
		if err != nil || actual != expected {
			http.Error(w, "File content conflict", 409)
			return
		}
		receipt.Files = append(receipt.Files, map[string]string{"id": node.ID, "name": f.Name, "sha256": actual})
	}
	if saved != nil {
		writeJSON(w, 200, receipt)
		return
	}
	encoded, _ := json.Marshal(receipt)
	_, e = conn.ExecContext(ctx, `UPDATE form_inbox SET result=$3 WHERE owner_id=$1 AND submission_id=$2`, owner, input.SubmissionID, string(encoded))
	if e != nil {
		http.Error(w, "Storage unavailable", 503)
		return
	}
	writeJSON(w, 201, receipt)
}
