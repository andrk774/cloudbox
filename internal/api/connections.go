package api

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andrk774/cloudbox/internal/connections"
	"github.com/andrk774/cloudbox/internal/secure"
)

func (s *Server) connectionProvider(id string) (connections.Provider, bool) {
	p := connections.Provider{ID: id}
	switch id {
	case "socialnet":
		p.BaseURL = s.Cfg.SocialNetURL
		p.ClientID = s.Cfg.SocialNetClientID
		p.ClientSecret = s.Cfg.SocialNetClientSecret
	case "messenger":
		p.BaseURL = s.Cfg.MessengerURL
		p.ClientID = "cloudbox"
	default:
		return p, false
	}
	return p, connections.ValidBase(p.BaseURL) && p.ClientID != "" && connections.ValidBase(s.Cfg.PublicURL) && len(s.Cfg.Secret) >= 32 && !s.Cfg.SecretGenerated
}
func (s *Server) connectionCipher() cipher.AEAD {
	key := sha256.Sum256([]byte("cloudbox-service-connection-v1\x00" + s.Cfg.Secret))
	b, _ := aes.NewCipher(key[:])
	g, _ := cipher.NewGCM(b)
	return g
}
func (s *Server) sealConnection(value, aad string) ([]byte, error) {
	g := s.connectionCipher()
	n := make([]byte, g.NonceSize())
	if _, e := rand.Read(n); e != nil {
		return nil, e
	}
	return g.Seal(n, n, []byte(value), []byte(aad)), nil
}
func (s *Server) openConnection(value []byte, aad string) (string, error) {
	g := s.connectionCipher()
	if len(value) < g.NonceSize() {
		return "", errors.New("invalid credential")
	}
	v, e := g.Open(nil, value[:g.NonceSize()], value[g.NonceSize():], []byte(aad))
	return string(v), e
}
func connectionAAD(user int64, p connections.Provider) string {
	return fmt.Sprintf("%d\x00%s\x00%s\x00%s", user, p.ID, p.BaseURL, p.ClientID)
}

type connectionRecord struct {
	Client     connections.Client
	Generation string
	Chats      bool
	Contacts   bool
}

func (s *Server) loadConnection(r *http.Request) (connectionRecord, error) {
	p, ok := s.connectionProvider(r.PathValue("provider"))
	if !ok {
		return connectionRecord{}, connections.ErrRemote
	}
	out := connectionRecord{Client: connections.Client{Provider: p, HTTP: s.connectionsHTTP}}
	var enc []byte
	e := s.DB.QueryRowContext(r.Context(), `SELECT encrypted_token,remote_id,generation,chats,contacts FROM service_connections WHERE user_id=$1 AND provider=$2 AND base_url=$3 AND client_id=$4`, userFrom(r).ID, p.ID, p.BaseURL, p.ClientID).Scan(&enc, &out.Client.UserID, &out.Generation, &out.Chats, &out.Contacts)
	if e != nil {
		return out, connections.ErrRemote
	}
	out.Client.Token, e = s.openConnection(enc, connectionAAD(userFrom(r).ID, p))
	if e != nil {
		return out, connections.ErrRemote
	}
	return out, nil
}
func (s *Server) sameConnection(r *http.Request, c connectionRecord) bool {
	var present bool
	e := s.DB.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM service_connections WHERE user_id=$1 AND provider=$2 AND generation=$3)`, userFrom(r).ID, c.Client.ID, c.Generation).Scan(&present)
	return e == nil && present
}
func (s *Server) connectionList(w http.ResponseWriter, r *http.Request) {
	out := []map[string]any{}
	for _, id := range []string{"socialnet", "messenger"} {
		p, configured := s.connectionProvider(id)
		var account string
		var chats, contacts bool
		e := s.DB.QueryRowContext(r.Context(), `SELECT account_name,chats,contacts FROM service_connections WHERE user_id=$1 AND provider=$2 AND base_url=$3 AND client_id=$4`, userFrom(r).ID, id, p.BaseURL, p.ClientID).Scan(&account, &chats, &contacts)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			fail(w, e)
			return
		}
		out = append(out, map[string]any{"provider": id, "configured": configured, "connected": configured && e == nil, "account": account, "chats": chats, "contacts": contacts, "url": p.BaseURL})
	}
	writeJSON(w, 200, out)
}
func (s *Server) connectionStart(w http.ResponseWriter, r *http.Request) {
	p, ok := s.connectionProvider(r.PathValue("provider"))
	if !ok {
		writeErr(w, 409, "Администратор ещё не настроил подключение этого сервиса")
		return
	}
	if tokenFrom(r) == "" {
		writeErr(w, 403, "Для подключения войдите в CloudBox в браузере")
		return
	}
	if !s.allow(r, "connection-start", 20, time.Minute) {
		writeErr(w, 429, "Повторите позже")
		return
	}
	var in struct {
		Chats    bool  `json:"chats"`
		Contacts *bool `json:"contacts"`
	}
	if readJSON(r, &in) != nil {
		writeErr(w, 400, "Неверный запрос")
		return
	}
	// Older clients always requested contacts. Only Messenger supports chat-only.
	contacts := p.ID == "socialnet" || in.Contacts == nil || *in.Contacts
	if !contacts && !in.Chats {
		writeErr(w, 400, "Выберите контакты или чаты")
		return
	}
	state := secure.Token(32)
	verifier := secure.Token(32)
	hash := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(hash[:])
	enc, e := s.sealConnection(verifier, secure.SHA256Hex(state))
	if e != nil {
		fail(w, e)
		return
	}
	tx, e := s.DB.BeginTx(r.Context(), nil)
	if e != nil {
		fail(w, e)
		return
	}
	defer tx.Rollback()
	_, e = tx.ExecContext(r.Context(), `DELETE FROM service_connection_states WHERE expires_at<=now() OR (user_id=$1 AND provider=$2)`, userFrom(r).ID, p.ID)
	if e == nil {
		_, e = tx.ExecContext(r.Context(), `INSERT INTO service_connection_states(hash,user_id,session_hash,provider,encrypted_verifier,chats,contacts,base_url,client_id,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,now()+interval '5 minutes')`, secure.SHA256Hex(state), userFrom(r).ID, secure.SHA256Hex(tokenFrom(r)), p.ID, enc, in.Chats, contacts, p.BaseURL, p.ClientID)
	}
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		fail(w, e)
		return
	}
	callback := strings.TrimRight(s.Cfg.PublicURL, "/") + "/api/connections/" + p.ID + "/callback"
	writeJSON(w, 200, map[string]string{"authorization_url": p.Authorize(callback, state, challenge, contacts, in.Chats)})
}
func (s *Server) connectionCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	p, ok := s.connectionProvider(r.PathValue("provider"))
	if !ok {
		writeErr(w, 409, "Интеграция отключена")
		return
	}
	state := r.URL.Query().Get("state")
	if !mobileValue.MatchString(state) {
		writeErr(w, 400, "Неверное подтверждение")
		return
	}
	var enc []byte
	var chats, contacts bool
	e := s.DB.QueryRowContext(r.Context(), `UPDATE service_connection_states SET consumed=true WHERE hash=$1 AND user_id=$2 AND session_hash=$3 AND provider=$4 AND base_url=$5 AND client_id=$6 AND expires_at>now() AND NOT consumed RETURNING encrypted_verifier,chats,contacts`, secure.SHA256Hex(state), userFrom(r).ID, secure.SHA256Hex(tokenFrom(r)), p.ID, p.BaseURL, p.ClientID).Scan(&enc, &chats, &contacts)
	if e != nil {
		writeErr(w, 400, "Подключение истекло или уже использовано. Начните заново во вкладке Контакты.")
		return
	}
	if r.URL.Query().Get("error") != "" {
		http.Redirect(w, r, "/#/contacts", 303)
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" || len(code) > 1024 {
		writeErr(w, 400, "Нет кода подтверждения")
		return
	}
	verifier, e := s.openConnection(enc, secure.SHA256Hex(state))
	if e != nil {
		writeErr(w, 400, "Подключение истекло")
		return
	}
	client := connections.Client{Provider: p, HTTP: s.connectionsHTTP}
	t, e := client.Exchange(r.Context(), strings.TrimRight(s.Cfg.PublicURL, "/")+"/api/connections/"+p.ID+"/callback", code, verifier)
	if e != nil {
		writeErr(w, 502, connections.ErrRemote.Error())
		return
	}
	client.Token = t.AccessToken
	for _, scope := range strings.Fields(p.Scopes(contacts, chats)) {
		if !slices.Contains(strings.Fields(t.Scope), scope) {
			_ = client.Revoke(r.Context())
			writeErr(w, 403, "Сервис не предоставил запрошенные права")
			return
		}
	}
	id, name, e := client.Me(r.Context())
	if e != nil {
		_ = client.Revoke(r.Context())
		writeErr(w, 502, connections.ErrRemote.Error())
		return
	}
	enc, e = s.sealConnection(t.AccessToken, connectionAAD(userFrom(r).ID, p))
	if e != nil {
		_ = client.Revoke(r.Context())
		fail(w, e)
		return
	}
	old, _ := s.loadConnection(r)
	tx, e := s.DB.BeginTx(r.Context(), nil)
	if e != nil {
		_ = client.Revoke(r.Context())
		fail(w, e)
		return
	}
	defer tx.Rollback()
	var intent bool
	e = tx.QueryRowContext(r.Context(), `SELECT consumed FROM service_connection_states WHERE hash=$1 AND user_id=$2 AND expires_at>now() FOR UPDATE`, secure.SHA256Hex(state), userFrom(r).ID).Scan(&intent)
	if e != nil || !intent {
		_ = client.Revoke(r.Context())
		writeErr(w, 409, "Подключение отменено. Начните заново.")
		return
	}
	_, e = tx.ExecContext(r.Context(), `INSERT INTO service_connections(user_id,provider,generation,base_url,client_id,encrypted_token,remote_id,account_name,chats,contacts) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(user_id,provider) DO UPDATE SET generation=EXCLUDED.generation,base_url=EXCLUDED.base_url,client_id=EXCLUDED.client_id,encrypted_token=EXCLUDED.encrypted_token,remote_id=EXCLUDED.remote_id,account_name=EXCLUDED.account_name,chats=EXCLUDED.chats,contacts=EXCLUDED.contacts,updated_at=now()`, userFrom(r).ID, p.ID, secure.Token(32), p.BaseURL, p.ClientID, enc, id, name, chats, contacts)
	if e == nil {
		_, e = tx.ExecContext(r.Context(), `DELETE FROM service_connection_states WHERE hash=$1`, secure.SHA256Hex(state))
	}
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		_ = client.Revoke(r.Context())
		fail(w, e)
		return
	}
	if old.Client.Token != "" && old.Client.Token != client.Token {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		_ = old.Client.Revoke(ctx)
	}
	http.Redirect(w, r, "/#/contacts", 303)
}
func (s *Server) connectionDelete(w http.ResponseWriter, r *http.Request) {
	c, _ := s.loadConnection(r)
	tx, e := s.DB.BeginTx(r.Context(), nil)
	if e != nil {
		fail(w, e)
		return
	}
	defer tx.Rollback()
	_, e = tx.ExecContext(r.Context(), `DELETE FROM service_connection_states WHERE user_id=$1 AND provider=$2`, userFrom(r).ID, r.PathValue("provider"))
	if e == nil {
		_, e = tx.ExecContext(r.Context(), `DELETE FROM service_connections WHERE user_id=$1 AND provider=$2`, userFrom(r).ID, r.PathValue("provider"))
	}
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		fail(w, e)
		return
	}
	revoked := true
	if c.Client.Token != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		revoked = c.Client.Revoke(ctx) == nil
	}
	writeJSON(w, 200, map[string]bool{"ok": true, "remote_revoked": revoked})
}
func (s *Server) connectionData(w http.ResponseWriter, r *http.Request) {
	c, e := s.loadConnection(r)
	if e != nil {
		writeErr(w, 409, "Подключите аккаунт заново")
		return
	}
	var out any
	switch r.PathValue("kind") {
	case "contacts":
		if !c.Contacts {
			writeErr(w, 403, "Контакты не подключены")
			return
		}
		out, e = c.Client.Contacts(r.Context(), r.URL.Query().Get("after"))
	case "chats":
		if !c.Chats {
			writeErr(w, 403, "Чаты не подключены")
			return
		}
		var chats connections.ChatPage
		chats, e = c.Client.Chats(r.Context(), r.URL.Query().Get("before"))
		if c.Client.ID == "messenger" {
			chats.Generation = c.Generation
		}
		out = chats
	default:
		writeErr(w, 404, "Не найдено")
		return
	}
	if e != nil || !s.sameConnection(r, c) {
		writeErr(w, 502, connections.ErrRemote.Error())
		return
	}
	writeJSON(w, 200, out)
}

var connectionRequestID = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)

func (s *Server) connectionMessages(w http.ResponseWriter, r *http.Request) {
	c, e := s.loadConnection(r)
	if e != nil {
		writeErr(w, 409, "Подключите аккаунт заново")
		return
	}
	if !c.Chats {
		writeErr(w, 403, "Чаты не подключены")
		return
	}
	id := r.PathValue("id")
	if !connections.ValidID(id) {
		writeErr(w, 400, "Неверный чат")
		return
	}
	if r.Method == "POST" {
		var body struct {
			Text       string `json:"text"`
			Generation string `json:"generation"`
			RequestID  string `json:"request_id"`
		}
		if readJSON(r, &body) != nil || !connectionRequestID.MatchString(body.RequestID) || strings.TrimSpace(body.Text) == "" || utf8.RuneCountInString(body.Text) > 4000 {
			writeErr(w, 400, "Введите сообщение до 4000 символов")
			return
		}
		if body.Generation != "" && body.Generation != c.Generation {
			writeErr(w, 409, "Подключение изменилось")
			return
		}
		if !s.allow(r, "connection-send", 60, time.Minute) {
			writeErr(w, 429, "Слишком много сообщений")
			return
		}
		if e = c.Client.Send(r.Context(), id, body.Text, body.RequestID); e != nil {
			writeErr(w, 502, e.Error())
			return
		}
		okJSON(w)
		return
	}
	out, e := c.Client.Messages(r.Context(), id, r.URL.Query().Get("before"))
	if e != nil || !s.sameConnection(r, c) {
		writeErr(w, 502, connections.ErrRemote.Error())
		return
	}
	writeJSON(w, 200, out)
}
func (s *Server) connectionEvents(w http.ResponseWriter, r *http.Request) {
	c, e := s.loadConnection(r)
	if e != nil || !c.Chats {
		writeErr(w, 409, "Подключите чаты")
		return
	}
	// Reconnect periodically; every reconnect triggers a full current-view refresh.
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	hc := http.Client{Timeout: 65 * time.Second}
	if s.connectionsHTTP != nil {
		hc = *s.connectionsHTTP
		hc.Timeout = 65 * time.Second
	}
	c.Client.HTTP = &hc
	res, e := c.Client.Request(ctx, "GET", c.Client.Path("/api/v1/connections/events", "/v1/cloudbox/events"), nil, "")
	if e != nil {
		writeErr(w, 502, connections.ErrRemote.Error())
		return
	}
	defer res.Body.Close()
	fl, ok := w.(http.Flusher)
	if !ok {
		w.WriteHeader(500)
		return
	}
	changes := make(chan bool, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if sc.Text() == "event: change" {
				select {
				case changes <- true:
				default:
				}
			}
		}
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	emit := func(v string) bool { _, err := fmt.Fprint(w, v); fl.Flush(); return err == nil }
	if !emit("retry: 3000\nevent: change\ndata: {}\n\n") {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-changes:
			if !s.sameConnection(r, c) || !emit("event: change\ndata: {}\n\n") {
				return
			}
		case <-tick.C:
			u, _ := s.sessionUser(r)
			if u == nil || u.ID != userFrom(r).ID || !s.sameConnection(r, c) {
				return
			}
			if !emit(": heartbeat\n\n") {
				return
			}
		}
	}
}
