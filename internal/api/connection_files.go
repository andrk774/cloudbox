package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/andrk774/cloudbox/internal/connections"
	"github.com/andrk774/cloudbox/internal/files"
)

const messengerCopyLimit = 10 << 20

// The grants are ordered by creation time and ID. Recheck the reviewed
// audience immediately before sending a private locator.
func audienceRevision(grants []files.UserShare) string {
	encoded, _ := json.Marshal(grants)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func (s *Server) connectionFiles(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Generation       string `json:"generation"`
		NodeID           string `json:"node_id"`
		VersionID        string `json:"version_id"`
		Name             string `json:"name"`
		Mode             string `json:"mode"`
		AudienceRevision string `json:"audience_revision"`
		Confirmed        bool   `json:"confirmed"`
		RequestID        string `json:"request_id"`
	}
	chat := r.PathValue("id")
	if r.PathValue("provider") != "messenger" || !connectionRequestID.MatchString(chat) ||
		readJSON(r, &in) != nil || !in.Confirmed || !connectionRequestID.MatchString(in.RequestID) ||
		!files.ValidID(in.NodeID) || (in.Mode != "link" && in.Mode != "copy") {
		writeErr(w, 400, "Укажите файл, беседу и подтвердите способ отправки")
		return
	}
	if !s.allow(r, "connection-send", 60, time.Minute) {
		writeErr(w, 429, "Слишком много сообщений")
		return
	}
	c, err := s.loadConnection(r)
	if err != nil || !c.Chats {
		writeErr(w, 403, "Подключите чаты Mango Messenger")
		return
	}
	// Only the owner can redistribute a file. A link is an authenticated
	// locator, never a grant. It discloses neither name nor parent.
	uid := userFrom(r).ID
	n, err := s.Files.Get(r.Context(), uid, in.NodeID)
	if err != nil {
		fail(w, err)
		return
	}
	if n.E2E || n.IsDir || n.VersionID == nil {
		writeErr(w, 400, "Выберите обычный файл")
		return
	}
	if *n.VersionID != in.VersionID || n.Name != in.Name {
		fail(w, files.ErrConflict)
		return
	}
	var data []byte
	if in.Mode == "copy" {
		if n.Size > messengerCopyLimit || n.Size == 0 {
			writeErr(w, 400, "Для копии допустим непустой файл до 10 МиБ")
			return
		}
		blob, _, err := s.Files.Open(r.Context(), uid, n.ID, *n.VersionID)
		if err != nil {
			fail(w, err)
			return
		}
		data, err = io.ReadAll(io.LimitReader(blob, messengerCopyLimit+1))
		blob.Close()
		if err != nil || int64(len(data)) != n.Size {
			writeErr(w, 409, "Не удалось прочитать выбранную версию")
			return
		}
	}
	if c.Generation != in.Generation || !s.sameConnection(r, c) {
		writeErr(w, 409, "Подключение изменилось")
		return
	}
	if in.Mode == "link" {
		grants, e := s.Files.Audience(r.Context(), n.ID)
		if e != nil {
			fail(w, e)
			return
		}
		if in.AudienceRevision != audienceRevision(grants) {
			writeErr(w, 409, "Доступ изменился. Проверьте получателей и сроки ещё раз.")
			return
		}
		link := strings.TrimRight(s.Cfg.PublicURL, "/") + "/#/file-id/" + n.ID
		err = c.Client.Send(r.Context(), chat, link, in.RequestID)
	} else {
		err = c.Client.SendFile(r.Context(), chat, n.Name, in.RequestID, bytes.NewReader(data))
	}
	if err != nil {
		writeErr(w, 502, connections.ErrRemote.Error())
		return
	}
	okJSON(w)
}
