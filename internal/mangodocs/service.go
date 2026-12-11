package mangodocs

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/andrk774/cloudbox/internal/files"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Service struct {
	DB                                      *sql.DB
	Storage                                 StorageAdapter
	Engine                                  DocumentEngineAdapter
	Identity                                IdentityAdapter
	InternalURL, CallbackBaseURL, PublicURL string
	EnginePublicURL                         string
	SessionValid                            func(context.Context, string, int64) bool
	gateOnce                                sync.Once
	gate                                    chan struct{}
	lockGate                                chan struct{}
}

func (s *Service) acquire(ctx context.Context) (func(), error) {
	s.initGates()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case s.gate <- struct{}{}:
		return func() { <-s.gate }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errors.New("document workers busy")
	}
}

type generation struct {
	Actor                                                         int64
	Key, File, Version, Secret, State, Pending, Hash, Base, Error string
	Closed                                                        bool
}

func (s *Service) initGates() {
	s.gateOnce.Do(func() { s.gate = make(chan struct{}, 2); s.lockGate = make(chan struct{}, 4) })
}

func randomID() string {
	var b [24]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func (s *Service) gen(ctx context.Context, key string) (g generation, e error) {
	e = s.DB.QueryRowContext(ctx, `SELECT key,file_id::text,version,source_secret,state,closed,pending,intent_hash,intent_base,error,COALESCE(pending_actor,0) FROM docs_generations WHERE key=$1`, key).Scan(&g.Key, &g.File, &g.Version, &g.Secret, &g.State, &g.Closed, &g.Pending, &g.Hash, &g.Base, &g.Error, &g.Actor)
	return
}

var errCoordinatorBusy = errors.New("document coordinator busy")
var errDocumentBusy = errors.New("document operation already in progress")

// A database lock serializes generations and callbacks across app processes.
func (s *Service) serialize(ctx context.Context, file string) (func(), error) {
	s.initGates()
	select {
	case s.lockGate <- struct{}{}:
	default:
		return nil, errCoordinatorBusy
	}
	c, e := s.DB.Conn(ctx)
	if e != nil {
		<-s.lockGate
		return nil, e
	}
	var acquired bool
	if e = c.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,19841))`, file).Scan(&acquired); e != nil || !acquired {
		c.Close()
		<-s.lockGate
		if e != nil {
			return nil, e
		}
		return nil, errDocumentBusy
	}
	return func() {
		c.ExecContext(context.Background(), `SELECT pg_advisory_unlock(hashtextextended($1,19841))`, file)
		c.Close()
		<-s.lockGate
	}, nil
}

// Joining editors share a generation. Brief contention must not make a healthy
// document fail to open. The caller already holds a bounded worker slot; retries
// hold neither a connection nor the coordinator slot while waiting. Mutating
// save/callback paths retain their existing fail-fast serialization policy.
func (s *Service) serializeForOpen(ctx context.Context, file string) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for {
		unlock, err := s.serialize(ctx, file)
		if err == nil || (!errors.Is(err, errCoordinatorBusy) && !errors.Is(err, errDocumentBusy)) {
			return unlock, err
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
func jsonOut(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, status int, msg string) {
	jsonOut(w, status, map[string]any{"error": msg})
}
func (s *Service) who(w http.ResponseWriter, r *http.Request) (Identity, bool) {
	u, ok := s.Identity(r)
	if !ok {
		problem(w, 401, "Войдите в аккаунт")
	}
	return u, ok
}
func (s *Service) Routes(m *http.ServeMux) {
	m.HandleFunc("GET /api/docs/status", func(w http.ResponseWriter, r *http.Request) {
		_, ok := s.who(w, r)
		if !ok {
			return
		}
		ctx, c := context.WithTimeout(r.Context(), 3*time.Second)
		defer c()
		healthy := s.Engine.Healthy(ctx)
		notice := "Редактор ONLYOFFICE Docs Community. До 20 одновременных подключений. Мобильное веб-редактирование не входит в эту редакцию."
		if !healthy {
			notice = "Офисный редактор пока недоступен. Создание, загрузка и управление файлами работают. " + notice
		}
		jsonOut(w, 200, map[string]any{"enabled": healthy, "engine": "ONLYOFFICE Docs Community", "formats": []string{"docx", "xlsx", "pptx", "pdf"}, "notice": notice})
	})
	m.HandleFunc("POST /api/docs/create", s.create)
	m.HandleFunc("POST /api/docs/editor/{file}", s.editor)
	m.HandleFunc("GET /api/docs/sessions/{session}", s.sessionStatus)
	m.HandleFunc("POST /api/docs/sessions/{session}/save", s.save)
	m.HandleFunc("DELETE /api/docs/sessions/{session}", s.closeSession)
	m.HandleFunc("GET /docs/source/{key}", s.source)
	m.HandleFunc("POST /docs/callback/{key}", s.callback)
	m.HandleFunc("GET /docs/engine/{session}/{rest...}", s.proxy)
	m.HandleFunc("POST /docs/engine/{session}/{rest...}", s.proxy)
}
func (s *Service) create(w http.ResponseWriter, r *http.Request) {
	u, ok := s.who(w, r)
	if !ok {
		return
	}
	var q struct {
		Name, Type string
		Parent     *string `json:"parent_id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&q) != nil {
		problem(w, 400, "Некорректный запрос")
		return
	}
	data, e := Template(q.Type)
	if e != nil {
		problem(w, 400, "Выберите DOCX, XLSX или PPTX")
		return
	}
	if !strings.HasSuffix(strings.ToLower(q.Name), "."+q.Type) {
		q.Name += "." + q.Type
	}
	if e = files.ValidateName(q.Name); e != nil {
		problem(w, 400, "Недопустимое имя")
		return
	}
	owner, parentKey := u.ID, "root"
	if q.Parent != nil {
		permission, parent, err := s.Storage.Access(r.Context(), u.ID, *q.Parent)
		if err != nil || !permission.Write || !parent.IsDir || parent.E2E {
			problem(w, 403, "Нет доступа к созданию документов в этой папке")
			return
		}
		owner = permission.Owner
		parentKey = *q.Parent
	}
	unlock, e := s.serialize(r.Context(), fmt.Sprintf("create:%d:%s:%s", owner, parentKey, q.Name))
	if e != nil {
		problem(w, 503, "Хранилище недоступно")
		return
	}
	defer unlock()
	if _, e = s.Storage.Lookup(r.Context(), owner, q.Parent, q.Name); e == nil {
		problem(w, 409, "Файл с таким именем уже существует")
		return
	} else if !errors.Is(e, files.ErrNotFound) {
		problem(w, 403, "Папка недоступна")
		return
	}
	// Creation must not replace a file concurrently uploaded with this name.
	n, e := s.Storage.WriteOpt(r.Context(), owner, q.Parent, q.Name, bytes.NewReader(data), files.WriteOpts{CreateOnly: true, ActorID: u.ID})
	if e != nil {
		if errors.Is(e, files.ErrExists) || errors.Is(e, files.ErrConflict) {
			problem(w, 409, "Файл с таким именем уже существует")
			return
		}
		problem(w, 400, e.Error())
		return
	}
	jsonOut(w, 201, n)
}
func (s *Service) editor(w http.ResponseWriter, r *http.Request) {
	u, ok := s.who(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	healthCtx, healthCancel := context.WithTimeout(ctx, 3*time.Second)
	healthy := s.Engine.Healthy(healthCtx)
	healthCancel()
	if !healthy {
		problem(w, 503, "Офисный редактор пока недоступен. Файл сохранён в библиотеке.")
		return
	}
	var preferences struct{ Lang, Theme string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&preferences); err != nil && !errors.Is(err, io.EOF) {
		problem(w, 400, "Некорректные настройки редактора")
		return
	}
	language, theme := "ru", "theme-light"
	if preferences.Lang == "en" {
		language = "en"
	}
	if preferences.Theme == "dark" {
		theme = "theme-dark"
	}
	release, err := s.acquire(ctx)
	if err != nil {
		problem(w, 503, "Редактор занят. Повторите через несколько секунд.")
		return
	}
	defer release()
	id := r.PathValue("file")
	perm, n, e := s.Storage.Access(ctx, u.ID, id)
	if e != nil || n == nil {
		problem(w, 403, "Файл недоступен")
		return
	}
	ext := Format(n.Name)
	if n.IsDir || n.E2E || !Supported(ext) || n.VersionID == nil {
		problem(w, 400, "Этот файл нельзя открыть в Mango Docs")
		return
	}
	unlock, e := s.serializeForOpen(ctx, id)
	if e != nil {
		problem(w, 503, "Хранилище недоступно")
		return
	}
	defer unlock()
	// A final callback may have committed a newer version while this request
	// waited for the document lock. Read its current metadata under the lock.
	perm, n, e = s.Storage.Access(ctx, u.ID, id)
	if e != nil || n == nil || n.VersionID == nil {
		problem(w, 403, "Файл недоступен")
		return
	}
	blob, _, e := s.Storage.Open(ctx, perm.Owner, id, *n.VersionID)
	if e != nil {
		problem(w, 503, "Не удалось прочитать файл")
		return
	}
	data, e := io.ReadAll(io.LimitReader(blob, MaxDocumentBytes+1))
	blob.Close()
	if e != nil {
		problem(w, 503, "Не удалось прочитать файл")
		return
	}
	if e = Validate(data, ext); e != nil {
		problem(w, 400, e.Error())
		return
	}
	var key string
	e = s.DB.QueryRowContext(ctx, `SELECT key FROM docs_generations WHERE file_id=$1 AND NOT closed`, id).Scan(&key)
	if e == nil {
		// Never attach a new editor to a generation whose last session has
		// left. The engine's delayed final callback would revoke the newcomer
		// just after the open response, producing an intermittent HTTP 403.
		var active bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM docs_sessions WHERE generation=$1 AND NOT revoked AND expires_at>now())`, key).Scan(&active); err != nil {
			problem(w, 503, "Не удалось проверить предыдущий сеанс")
			return
		}
		if !active {
			w.Header().Set("Retry-After", "1")
			problem(w, 503, "Завершается сохранение предыдущего сеанса. Открываем документ повторно…")
			return
		}
	}
	if errors.Is(e, sql.ErrNoRows) {
		key = randomID()
		_, e = s.DB.ExecContext(ctx, `INSERT INTO docs_generations(key,file_id,version,source_secret) VALUES($1,$2,$3,$4)`, key, id, *n.VersionID, randomID())
	}
	if e != nil {
		problem(w, 503, "Не удалось создать сеанс")
		return
	}
	g, e := s.gen(ctx, key)
	if e != nil || g.Version != *n.VersionID {
		problem(w, 409, "Версия файла изменилась. Сначала завершите предыдущий сеанс.")
		return
	}
	if _, e = s.Storage.LockFor(ctx, id, key, "", time.Minute); e != nil {
		problem(w, 409, "Файл занят другим редактором")
		return
	}
	sid := randomID()
	_, e = s.DB.ExecContext(ctx, `INSERT INTO docs_sessions(id,generation,user_id,writable) VALUES($1,$2,$3,$4)`, sid, key, u.ID, perm.Write)
	if e != nil {
		problem(w, 503, "Не удалось создать сеанс")
		return
	}
	mode := "view"
	if perm.Write {
		mode = "edit"
	}
	kind := map[string]string{"docx": "word", "xlsx": "cell", "pptx": "slide", "pdf": "pdf"}[ext]
	config := map[string]any{"documentType": kind, "type": "desktop", "width": "100%", "height": "100%", "document": map[string]any{"fileType": ext, "key": key, "title": n.Name, "url": s.CallbackBaseURL + "/docs/source/" + key + "?access=" + g.Secret, "permissions": map[string]any{"edit": perm.Write, "comment": perm.Write, "review": perm.Write, "download": true, "print": true}}, "editorConfig": map[string]any{"mode": mode, "lang": "ru", "callbackUrl": s.CallbackBaseURL + "/docs/callback/" + key, "user": map[string]any{"id": strconv.FormatInt(u.ID, 10), "name": u.Name}, "customization": map[string]any{"forcesave": false, "autosave": true}}}
	editorConfig := config["editorConfig"].(map[string]any)
	editorConfig["lang"] = language
	editorConfig["customization"].(map[string]any)["uiTheme"] = theme
	token, e := s.Engine.Sign(config)
	if e != nil {
		problem(w, 503, "Не удалось подписать сеанс")
		return
	}
	config["token"] = token
	reply := map[string]any{"session_id": sid, "config": config, "api_url": "/docs/engine/" + sid + "/web-apps/apps/api/documents/api.js"}
	if s.EnginePublicURL != "" {
		ticket, err := s.issueEngineGrant(ctx, u, sid)
		if err != nil {
			s.DB.ExecContext(ctx, `UPDATE docs_sessions SET revoked=true WHERE id=$1`, sid)
			problem(w, 503, "Не удалось создать защищённый сеанс редактора")
			return
		}
		reply["frame_url"] = s.EnginePublicURL + "/docs/frame/" + sid
		reply["engine_origin"] = s.EnginePublicURL
		reply["engine_ticket"] = ticket
		reply["api_url"] = s.EnginePublicURL + reply["api_url"].(string)
	}
	jsonOut(w, 200, reply)
}
func (s *Service) access(ctx context.Context, uid int64, sid string) (generation, bool, error) {
	var key string
	var writer bool
	e := s.DB.QueryRowContext(ctx, `SELECT generation,writable FROM docs_sessions WHERE id=$1 AND user_id=$2 AND NOT revoked AND expires_at>now()`, sid, uid).Scan(&key, &writer)
	if e != nil {
		return generation{}, false, files.ErrForbidden
	}
	g, e := s.gen(ctx, key)
	if e != nil || g.Closed {
		return g, false, files.ErrForbidden
	}
	p, n, e := s.Storage.Access(ctx, uid, g.File)
	if e != nil || n.E2E || n.IsDir {
		return g, false, files.ErrForbidden
	}
	if writer && !p.Write {
		return g, false, files.ErrForbidden
	}
	if _, e = s.DB.ExecContext(ctx, `UPDATE docs_sessions SET expires_at=now()+interval '2 hours' WHERE id=$1 AND NOT revoked`, sid); e != nil {
		return g, false, e
	}
	return g, writer && p.Write, nil
}
func (s *Service) sessionStatus(w http.ResponseWriter, r *http.Request) {
	u, ok := s.who(w, r)
	if !ok {
		return
	}
	g, _, e := s.access(r.Context(), u.ID, r.PathValue("session"))
	if e != nil {
		jsonOut(w, 403, map[string]any{"revoked": true, "state": "revoked"})
		return
	}
	jsonOut(w, 200, map[string]any{"state": g.State, "version": g.Version, "error": g.Error, "revoked": false})
}
func (s *Service) save(w http.ResponseWriter, r *http.Request) {
	u, ok := s.who(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	sid := r.PathValue("session")
	g, write, e := s.access(ctx, u.ID, sid)
	if e != nil || !write {
		problem(w, 403, "Нет права редактирования")
		return
	}
	unlock, e := s.serialize(ctx, g.File)
	if e != nil {
		problem(w, 503, "Хранилище недоступно")
		return
	}
	defer unlock()
	g, _, e = s.access(ctx, u.ID, sid)
	if e != nil {
		problem(w, 403, "Доступ отозван")
		return
	}
	if e = s.reconcile(ctx, g); e != nil {
		problem(w, 503, "Не удалось проверить предыдущее сохранение")
		return
	}
	g, e = s.gen(ctx, g.Key)
	if e != nil || g.Closed {
		problem(w, 409, "Сеанс завершён. Откройте документ заново.")
		return
	}
	if g.Pending != "" && g.State == "error" {
		if _, e = s.DB.ExecContext(ctx, `UPDATE docs_generations SET pending='',intent_hash='',intent_base='' WHERE key=$1`, g.Key); e != nil {
			problem(w, 503, "Не удалось повторить сохранение")
			return
		}
		g.Pending = ""
	}
	if g.Pending != "" {
		jsonOut(w, 202, map[string]any{"state": "saving"})
		return
	}
	operation := randomID()
	_, e = s.DB.ExecContext(ctx, `UPDATE docs_generations SET pending=$2,pending_actor=$3,state='saving',error='',updated_at=now() WHERE key=$1`, g.Key, operation, u.ID)
	if e != nil {
		problem(w, 503, "Не удалось начать сохранение")
		return
	}
	if e = s.Engine.Command(ctx, g.Key, "forcesave", operation); e != nil {
		if errors.Is(e, ErrNoChanges) {
			if _, e = s.DB.ExecContext(ctx, `UPDATE docs_generations SET pending='',state='saved',error='' WHERE key=$1 AND pending=$2`, g.Key, operation); e != nil {
				problem(w, 503, "Ошибка подтверждения")
				return
			}
			jsonOut(w, 200, map[string]any{"state": "saved", "version": g.Version})
			return
		}
		s.DB.ExecContext(ctx, `UPDATE docs_generations SET pending='',state='error',error='Редактор не подтвердил команду сохранения' WHERE key=$1 AND pending=$2`, g.Key, operation)
		problem(w, 502, "Редактор не подтвердил команду сохранения")
		return
	}
	jsonOut(w, 202, map[string]any{"state": "saving"})
}
func (s *Service) closeSession(w http.ResponseWriter, r *http.Request) {
	u, ok := s.who(w, r)
	if !ok {
		return
	}
	_, e := s.DB.ExecContext(r.Context(), `UPDATE docs_sessions SET revoked=true WHERE id=$1 AND user_id=$2`, r.PathValue("session"), u.ID)
	if e != nil {
		problem(w, 503, "Ошибка закрытия")
		return
	}
	jsonOut(w, 200, map[string]any{"state": "closed"})
}
func (s *Service) source(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	g, e := s.gen(ctx, r.PathValue("key"))
	if e != nil || g.Closed || subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("access")), []byte(g.Secret)) != 1 {
		http.Error(w, "Forbidden", 403)
		return
	}
	if e = s.Engine.VerifyDownload(r, s.CallbackBaseURL+"/docs/source/"+g.Key+"?access="+g.Secret); e != nil {
		http.Error(w, "Forbidden", 403)
		return
	}
	uid, e := s.reader(ctx, g.Key, false)
	if e != nil {
		http.Error(w, "Forbidden", 403)
		return
	}
	p, n, e := s.Storage.Access(ctx, uid, g.File)
	if e != nil || n.E2E {
		http.Error(w, "Forbidden", 403)
		return
	}
	b, n, e := s.Storage.Open(ctx, p.Owner, g.File, g.Version)
	if e != nil {
		http.Error(w, "Unavailable", 503)
		return
	}
	defer b.Close()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", n.Mime)
	http.ServeContent(w, r, n.Name, n.UpdatedAt, b)
}
func (s *Service) reader(ctx context.Context, key string, write bool, final ...bool) (int64, error) {
	includeClosed := len(final) > 0 && final[0]
	rows, e := s.DB.QueryContext(ctx, `SELECT user_id,writable FROM docs_sessions WHERE generation=$1 AND expires_at>now() AND (NOT revoked OR $2) ORDER BY revoked,user_id`, key, includeClosed)
	if e != nil {
		return 0, e
	}
	defer rows.Close()
	for rows.Next() {
		var uid int64
		var writable bool
		if rows.Scan(&uid, &writable) != nil {
			continue
		}
		if write && !writable {
			continue
		}
		g, e := s.gen(ctx, key)
		if e != nil {
			return 0, e
		}
		p, n, e := s.Storage.Access(ctx, uid, g.File)
		if e == nil && !n.E2E && (!write || p.Write) {
			return uid, nil
		}
	}
	return 0, files.ErrForbidden
}
func (s *Service) callback(w http.ResponseWriter, r *http.Request) {
	fail := func() { jsonOut(w, 200, map[string]int{"error": 1}) }
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if e != nil {
		fail()
		return
	}
	authenticated, e := s.Engine.VerifyCallback(r, body)
	if e != nil {
		http.Error(w, "Forbidden", 403)
		return
	}
	body, e = json.Marshal(authenticated)
	if e != nil {
		fail()
		return
	}
	var q struct {
		Key      string `json:"key"`
		Status   int    `json:"status"`
		URL      string `json:"url"`
		Userdata string `json:"userdata"`
	}
	if json.Unmarshal(body, &q) != nil || q.Key != r.PathValue("key") {
		fail()
		return
	}
	ctx := r.Context()
	g, e := s.gen(ctx, q.Key)
	if e != nil {
		fail()
		return
	}
	// Presence notifications are informational. A concurrent editor opening or
	// save may hold the document lock; rejecting presence then makes the engine
	// report a save failure to every participant. Authentication, key matching
	// and generation existence are already checked, and this path changes nothing.
	if q.Status == 1 {
		jsonOut(w, 200, map[string]int{"error": 0})
		return
	}
	unlock, e := s.serialize(ctx, g.File)
	if e != nil {
		fail()
		return
	}
	defer unlock()
	g, e = s.gen(ctx, q.Key)
	if e != nil {
		fail()
		return
	}
	if !g.Closed {
		if e = s.reconcile(ctx, g); e != nil {
			fail()
			return
		}
		g, e = s.gen(ctx, q.Key)
		if e != nil {
			fail()
			return
		}
	}
	if q.Status == 3 || q.Status == 7 {
		if q.Status == 7 && q.Userdata != g.Pending {
			fail()
			return
		}
		s.DB.ExecContext(ctx, `UPDATE docs_generations SET pending='',state='error',error='Редактор сообщил об ошибке сохранения' WHERE key=$1`, g.Key)
		fail()
		return
	}
	if q.Status == 4 {
		if g.Pending != "" {
			fail()
			return
		}
		if _, e = s.DB.ExecContext(ctx, `UPDATE docs_generations SET closed=true WHERE key=$1`, g.Key); e != nil {
			fail()
			return
		}
		s.Storage.Unlock(ctx, g.File, g.Key)
		jsonOut(w, 200, map[string]int{"error": 0})
		return
	}
	if q.Status != 2 && q.Status != 6 {
		fail()
		return
	}
	op := q.Userdata
	if q.Status == 2 {
		op = "final"
	}
	if op == "" {
		fail()
		return
	}
	var receipt string
	if s.DB.QueryRowContext(ctx, `SELECT version FROM docs_receipts WHERE generation=$1 AND operation=$2`, g.Key, op).Scan(&receipt) == nil {
		jsonOut(w, 200, map[string]int{"error": 0})
		return
	}
	if g.Closed || (q.Status == 6 && op != g.Pending) {
		fail()
		return
	}
	uid, e := s.reader(ctx, g.Key, true, true)
	if q.Status == 6 {
		uid = g.Actor
		e = nil
		if uid == 0 {
			e = files.ErrForbidden
		}
	}
	if e != nil {
		fail()
		return
	}
	p, n, e := s.Storage.Access(ctx, uid, g.File)
	if e != nil || !p.Write || n.E2E {
		fail()
		return
	}
	release, err := s.acquire(ctx)
	if err != nil {
		fail()
		return
	}
	defer release()
	resultURL, err := s.resultURL(ctx, q.URL, g.Key)
	if err != nil {
		fail()
		return
	}
	b, e := s.Engine.FetchResult(ctx, resultURL, g.Key)
	if e != nil {
		fail()
		return
	}
	data, e := io.ReadAll(io.LimitReader(b, MaxDocumentBytes+1))
	b.Close()
	if e != nil || Validate(data, Format(n.Name)) != nil {
		fail()
		return
	}
	digest := sha256.Sum256(data)
	hash := hex.EncodeToString(digest[:])
	version := g.Version
	// Recover the narrow crash window between storage COMMIT and receipt COMMIT.
	recovered := false
	var committedVersion, committedBase, committedHash string
	var committedActor int64
	markerErr := s.DB.QueryRowContext(ctx, `SELECT version_id::text,base_version,digest,actor_id FROM file_write_operations WHERE operation=$1 AND node_id=$2`, g.Key+"/"+op, g.File).Scan(&committedVersion, &committedBase, &committedHash, &committedActor)
	if markerErr == nil {
		if n.VersionID == nil || *n.VersionID != committedVersion || committedBase != g.Version || committedHash != hash || committedActor != uid {
			fail()
			return
		}
		version = committedVersion
		recovered = true
	} else if !errors.Is(markerErr, sql.ErrNoRows) {
		fail()
		return
	}
	if !recovered {
		if _, e = s.DB.ExecContext(ctx, `UPDATE docs_generations SET intent_hash=$2,intent_base=version WHERE key=$1`, g.Key, hash); e != nil {
			fail()
			return
		}
		if _, e = s.Storage.LockFor(ctx, g.File, g.Key, "", time.Minute); e != nil {
			fail()
			return
		}
		updated, err := s.Storage.WriteByID(ctx, uid, g.File, bytes.NewReader(data), files.WriteOpts{IfVersion: g.Version, LockID: g.Key, OperationID: g.Key + "/" + op})
		if err != nil {
			s.DB.ExecContext(ctx, `UPDATE docs_generations SET state='error',error='Сохранение отклонено: проверьте права, версию и квоту' WHERE key=$1`, g.Key)
			fail()
			return
		}
		version = *updated.VersionID
	}
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		fail()
		return
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `INSERT INTO docs_receipts(generation,operation,digest,version) VALUES($1,$2,$3,$4)`, g.Key, op, hash, version); e != nil {
		fail()
		return
	}
	if _, e = tx.ExecContext(ctx, `UPDATE docs_generations SET version=$2,state='saved',pending='',intent_hash='',intent_base='',error='',closed=$3,updated_at=now() WHERE key=$1`, g.Key, version, q.Status == 2); e != nil {
		fail()
		return
	}
	if tx.Commit() != nil {
		fail()
		return
	}
	if q.Status == 2 {
		s.Storage.Unlock(ctx, g.File, g.Key)
	}
	jsonOut(w, 200, map[string]int{"error": 0})
}

// reconcile repairs a process crash after the atomic file-version commit but
// before the Docs receipt transaction. The storage operation marker, never a
// content-hash guess, proves which operation produced the current version.
// Caller must hold the document coordinator lock.
func (s *Service) reconcile(ctx context.Context, g generation) error {
	operations := []string{"final"}
	if g.Pending != "" {
		operations = append(operations, g.Pending)
	}
	for _, op := range operations {
		var version, base, digest, current string
		e := s.DB.QueryRowContext(ctx, `SELECT o.version_id::text,o.base_version,o.digest,n.current_version_id::text FROM file_write_operations o JOIN nodes n ON n.id=o.node_id WHERE o.operation=$1 AND o.node_id=$2`, g.Key+"/"+op, g.File).Scan(&version, &base, &digest, &current)
		if errors.Is(e, sql.ErrNoRows) {
			continue
		}
		if e != nil {
			return e
		}
		if base != g.Version || current != version {
			return files.ErrConflict
		}
		tx, e := s.DB.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO docs_receipts(generation,operation,digest,version) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, g.Key, op, digest, version)
		if e == nil {
			_, e = tx.ExecContext(ctx, `UPDATE docs_generations SET version=$2,state='saved',pending='',intent_hash='',intent_base='',error='',closed=$3,updated_at=now() WHERE key=$1`, g.Key, version, op == "final")
		}
		if e != nil {
			tx.Rollback()
			return e
		}
		if e = tx.Commit(); e != nil {
			return e
		}
		if op == "final" {
			s.Storage.Unlock(ctx, g.File, g.Key)
		}
		return nil
	}
	return nil
}

func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rows, e := s.DB.QueryContext(ctx, `SELECT key,file_id::text FROM docs_generations WHERE NOT closed`)
			if e != nil {
				continue
			}
			type item struct{ k, f string }
			var all []item
			for rows.Next() {
				var x item
				if rows.Scan(&x.k, &x.f) == nil {
					all = append(all, x)
				}
			}
			rows.Close()
			for _, x := range all {
				unlock, lockErr := s.serialize(ctx, x.f)
				if lockErr != nil {
					continue
				}
				g, genErr := s.gen(ctx, x.k)
				if genErr != nil || g.Closed {
					unlock()
					continue
				}
				if s.reconcile(ctx, g) != nil {
					unlock()
					continue
				}
				g, genErr = s.gen(ctx, x.k)
				if genErr != nil || g.Closed {
					unlock()
					continue
				}
				// Serialize timeouts with callbacks: a save in progress must finish
				// before its operation can be abandoned for an explicit retry.
				s.DB.ExecContext(ctx, `UPDATE docs_generations SET state='error',error='Сохранение не подтверждено. Повторите попытку.' WHERE key=$1 AND pending<>'' AND updated_at<now()-interval '2 minutes'`, x.k)
				if _, e = s.reader(ctx, x.k, false); e == nil {
					s.Storage.LockFor(ctx, x.f, x.k, "", time.Minute)
				}
				unlock()
			}
		}
	}
}

// Only an engine-produced link for this generation's own authenticated proxy
// session can be rewritten to the internal origin. The engine adapter still
// validates the resulting exact origin, cache path, redirects and size.
func (s *Service) resultURL(ctx context.Context, raw, key string) (string, error) {
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.Fragment != "" {
		return "", errors.New("invalid result URL")
	}
	internal, e := url.Parse(s.InternalURL)
	if e != nil {
		return "", e
	}
	if u.Scheme == internal.Scheme && u.Host == internal.Host {
		return raw, nil
	}
	publicOrigin := s.PublicURL
	if s.EnginePublicURL != "" {
		publicOrigin = s.EnginePublicURL
	}
	public, e := url.Parse(publicOrigin)
	if e != nil || u.Scheme != public.Scheme || u.Host != public.Host {
		return "", errors.New("untrusted result origin")
	}
	parts := strings.SplitN(strings.TrimPrefix(u.Path, "/"), "/", 4)
	if len(parts) != 4 || parts[0] != "docs" || parts[1] != "engine" {
		return "", errors.New("invalid result route")
	}
	var found bool
	e = s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM docs_sessions WHERE id=$1 AND generation=$2)`, parts[2], key).Scan(&found)
	if e != nil || !found {
		return "", errors.New("unknown result session")
	}
	u.Scheme = internal.Scheme
	u.Host = internal.Host
	u.Path = "/" + parts[3]
	u.RawPath = ""
	return u.String(), nil
}
