// Package syncclient — движок двусторонней синхронизации локальной папки с CloudBox.
// Им пользуются консольный клиент (cmd/cloudbox-sync) и графический (cmd/cloudbox-desktop).
//
//	cloudbox-sync -server https://cloud.example.ru -user andrey -local ~/CloudBox -remote /Документы -watch 30s
//
// Пароль — пароль приложения из настроек CloudBox: флаг -password или переменная CLOUDBOX_PASSWORD.
//
// Правила:
//   - изменилось только с одной стороны — копируем на другую;
//   - изменилось с обеих — локальная копия переименовывается в «имя (конфликт …)», серверная скачивается,
//     конфликтная копия загружается следующим проходом — ничего не теряется;
//   - удалено с одной стороны и не менялось на другой — удаляем (на сервере — в корзину,
//     локально — в папку .cloudbox-trash внутри синхронизируемой папки).
package syncclient

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	stateFile   = ".cloudbox-sync.json"
	trashDir    = ".cloudbox-trash"
	recoveryDir = ".cloudbox-recovered"
	tmpPrefix   = ".cloudbox-tmp-"
	chunk       = 8 << 20
)

type entry struct {
	Dir   bool   `json:"dir,omitempty"`
	Size  int64  `json:"size,omitempty"`
	MTime int64  `json:"mtime,omitempty"` // локальное время изменения, нс
	SHA   string `json:"sha,omitempty"`
	Ver   string `json:"ver,omitempty"` // версия на сервере
}

type state struct {
	User       string           `json:"user"`
	Server     string           `json:"server"`
	RemoteRoot string           `json:"remote_root"`
	Etag       string           `json:"etag"`
	Entries    map[string]entry `json:"entries"`
	// E2ERoots — зашифрованные (E2E) папки на сервере: их содержимое — шифротекст с случайными именами,
	// расшифровать его может только веб-интерфейс. Клиент синхронизации их не трогает ни с одной стороны.
	E2ERoots []string `json:"e2e_roots,omitempty"`
}

type remoteEntry struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	IsDir     bool      `json:"is_dir"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	VersionID string    `json:"version_id"`
	UpdatedAt time.Time `json:"updated_at"`
	E2E       bool      `json:"e2e"`
}

type client struct {
	base, user, pass string
	bearer           bool
	http             *http.Client
}

type syncer struct {
	deleteApproval string
	c              *client
	local          string
	remote         string
	st             state
	dry            bool
	stats          struct{ up, down, delL, delR, conflicts int }
	log            func(format string, a ...any)
}

// ExpandHome раскрывает ~ в начале пути.
func ExpandHome(p string) string {
	if strings.HasPrefix(p, "~") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[1:])
		}
	}
	return p
}

// ---------- HTTP ----------

type apiError struct {
	Status int
	Msg    string
}

func (e *apiError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Msg) }

func (c *client) do(method, p string, body io.Reader, ctype string, out any) error {
	req, err := http.NewRequest(method, c.base+p, body)
	if err != nil {
		return err
	}
	c.authorize(req)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		json.Unmarshal(b, &e)
		if e.Error == "" {
			e.Error = strings.TrimSpace(string(b))
		}
		return &apiError{resp.StatusCode, e.Error}
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	io.Copy(io.Discard, resp.Body)
	return nil
}

func (c *client) json(method, p string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	return c.do(method, p, body, "application/json", out)
}

type node struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	IsDir bool   `json:"is_dir"`
}

// resolveRemote находит (или создаёт) папку на сервере по пути.
func (c *client) resolveRemote(p string) (string, error) {
	cur := ""
	for _, part := range strings.Split(strings.Trim(path.Clean("/"+p), "/"), "/") {
		if part == "" {
			continue
		}
		var list struct {
			Items []node `json:"items"`
		}
		q := ""
		if cur != "" {
			q = "?parent=" + cur
		}
		if err := c.json("GET", "/api/files"+q, nil, &list); err != nil {
			return "", err
		}
		found := ""
		for _, n := range list.Items {
			if n.Name == part && n.IsDir {
				found = n.ID
			}
		}
		if found == "" {
			var n node
			if err := c.json("POST", "/api/files/folder", map[string]string{"parent": cur, "name": part}, &n); err != nil {
				return "", err
			}
			found = n.ID
		}
		cur = found
	}
	return cur, nil
}

// ---------- состояние ----------

func (s *syncer) statePath() string { return filepath.Join(s.local, stateFile) }

func (s *syncer) loadState() {
	b, err := os.ReadFile(s.statePath())
	if err == nil {
		json.Unmarshal(b, &s.st)
	}
	if s.st.Server != s.c.base+"|"+s.remote || s.st.User != s.c.user {
		// другая пара сервер/папка — начинаем заново (ничего не удаляем, только сравниваем)
		s.st = state{Server: s.c.base + "|" + s.remote, User: s.c.user}
	}
	if s.st.Entries == nil {
		s.st.Entries = map[string]entry{}
	}
}

func (s *syncer) saveState() error {
	if s.dry {
		return nil
	}
	b, _ := json.MarshalIndent(s.st, "", " ")
	tmp := s.statePath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.statePath())
}

// ---------- сканирование ----------

type localEntry struct {
	Dir   bool
	Size  int64
	MTime int64
	SHA   string
}

func editorLock(name string) bool {
	// Microsoft Office owner files and LibreOffice document locks.
	return strings.HasPrefix(name, "~$") ||
		(strings.HasPrefix(name, ".~lock.") && strings.HasSuffix(name, "#"))
}

func skipName(name string) bool {
	return name == stateFile || name == stateFile+".tmp" || name == trashDir || strings.HasPrefix(name, tmpPrefix) ||
		name == ".DS_Store" || name == "Thumbs.db" || name == "desktop.ini" || editorLock(name) || name == recoveryDir
}

func (s *syncer) scanLocal() (map[string]localEntry, error) {
	out := map[string]localEntry{}
	err := filepath.WalkDir(s.local, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == s.local {
			return nil
		}
		if skipName(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		rel, _ := filepath.Rel(s.local, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			out[rel] = localEntry{Dir: true}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		le := localEntry{Size: info.Size(), MTime: info.ModTime().UnixNano()}
		if prev, ok := s.st.Entries[rel]; ok && !prev.Dir && prev.Size == le.Size && prev.MTime == le.MTime && prev.SHA != "" {
			le.SHA = prev.SHA // не изменился — не пересчитываем хеш
		} else if le.SHA, err = hashFile(p); err != nil {
			return err
		}
		out[rel] = le
		return nil
	})
	return out, err
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *syncer) scanRemote() (map[string]remoteEntry, string, bool, error) {
	var resp struct {
		Etag      string        `json:"etag"`
		Unchanged bool          `json:"unchanged"`
		Entries   []remoteEntry `json:"entries"`
	}
	q := "/api/sync/tree?etag=" + url.QueryEscape(s.st.Etag)
	if s.st.RemoteRoot != "" {
		q += "&root=" + s.st.RemoteRoot
	}
	if err := s.c.json("GET", q, nil, &resp); err != nil {
		return nil, "", false, err
	}
	// A successful HTTP status alone does not prove a complete snapshot. In
	// particular, missing/null entries must never mean "delete local files".
	if resp.Etag == "" || (!resp.Unchanged && resp.Entries == nil) ||
		(resp.Unchanged && (s.st.Etag == "" || resp.Etag != s.st.Etag)) {
		return nil, "", false, errors.New("неполный или несогласованный список файлов сервера; локальные файлы сохранены")
	}
	out := map[string]remoteEntry{}
	e2e := map[string]bool{}
	for _, e := range resp.Entries {
		if !e.IsDir && editorLock(path.Base(e.Path)) {
			continue
		}
		if err := validateRemotePath(e.Path); err != nil {
			return nil, "", false, fmt.Errorf("некорректный путь в ответе сервера: %w", err)
		}
		if err := rejectSymlinkPath(s.local, e.Path); err != nil {
			return nil, "", false, err
		}
		if _, exists := out[e.Path]; exists || e2e[e.Path] {
			return nil, "", false, errors.New("повторяющийся путь в ответе сервера")
		}
		if e.E2E {
			e2e[e.Path] = true
			continue
		}
		if e.IsDir && e.ID == "" {
			return nil, "", false, fmt.Errorf("сервер не вернул идентификатор папки %s", e.Path)
		}
		out[e.Path] = e
	}
	if !resp.Unchanged {
		var roots []string
		for p := range e2e {
			if !e2e[path.Dir(p)] { // родитель — обычная папка: это корень E2E-папки
				roots = append(roots, p)
				if !slicesContains(s.st.E2ERoots, p) {
					s.log("пропускаю зашифрованную папку %s — её открывают в веб-интерфейсе CloudBox", p)
				}
			}
		}
		sort.Strings(roots)
		s.st.E2ERoots = roots
	}
	return out, resp.Etag, resp.Unchanged, nil
}

func slicesContains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// dropE2E убирает из локального дерева пути под зашифрованными папками: иначе одноимённая
// локальная папка выглядела бы новой и уехала бы на сервер (или наоборот считалась удалённой).
func (s *syncer) dropE2E(local map[string]localEntry) map[string]localEntry {
	if len(s.st.E2ERoots) == 0 {
		return local
	}
	for p := range local {
		for _, r := range s.st.E2ERoots {
			if p == r || strings.HasPrefix(p, r+"/") {
				delete(local, p)
				break
			}
		}
	}
	return local
}

// ---------- проход синхронизации ----------

func (s *syncer) run() error {
	s.stats = struct{ up, down, delL, delR, conflicts int }{}
	if s.st.RemoteRoot == "" && strings.Trim(s.remote, "/") != "" {
		id, err := s.c.resolveRemote(s.remote)
		if err != nil {
			return fmt.Errorf("папка на сервере: %w", err)
		}
		s.st.RemoteRoot = id
	}
	local, err := s.scanLocal()
	if err != nil {
		return err
	}
	remote, etag, unchanged, err := s.scanRemote()
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.Status == 404 && s.st.RemoteRoot != "" {
			return errors.New("папка синхронизации недоступна на сервере; файлы сохранены, проверьте папку и доступ")
		}
		return err
	}
	local = s.dropE2E(local)
	if unchanged {
		// на сервере ничего не менялось — берём дерево из состояния
		remote = map[string]remoteEntry{}
		for p, e := range s.st.Entries {
			remote[p] = remoteEntry{Path: p, IsDir: e.Dir, Size: e.Size, SHA256: e.SHA, VersionID: e.Ver, ID: "?"}
		}
		if s.localUnchanged(local) {
			return nil
		}
		// нужны настоящие id — перечитаем дерево целиком
		s.st.Etag = ""
		if remote, etag, _, err = s.scanRemote(); err != nil {
			return err
		}
	}

	if err := s.reviewDeletions(local, remote, etag); err != nil {
		return err
	}
	// Do not let an older client restore a server deletion by uploading
	// a modified local file. Save it outside the synchronised namespace
	// before deciding whether its parent folder has also been deleted.
	for p, l := range local {
		prev, known := s.st.Entries[p]
		_, exists := remote[p]
		if !exists && known && !prev.Dir && !l.Dir && l.SHA != prev.SHA {
			if err := s.recoverOffline(p); err != nil {
				return err
			}
			delete(local, p)
		}
	}
	paths := map[string]bool{}
	for p := range local {
		paths[p] = true
	}
	for p := range remote {
		paths[p] = true
	}
	for p := range s.st.Entries {
		paths[p] = true
	}
	all := make([]string, 0, len(paths))
	for p := range paths {
		all = append(all, p)
	}
	sort.Strings(all) // родители раньше детей

	dirIDs := map[string]string{"": s.st.RemoteRoot}
	for p, e := range remote {
		if e.IsDir {
			dirIDs[p] = e.ID
		}
	}

	var deleteLocalDirs, deleteRemoteDirs []string
	for _, p := range all {
		l, lok := local[p]
		r, rok := remote[p]
		prev, sok := s.st.Entries[p]

		// Move a deleted directory in one piece. Trashing its children first
		// would create the destination and make the parent rename fail.
		if lok && !rok && parentIn(p, deleteLocalDirs) {
			continue
		}

		// --- папки
		if (lok && l.Dir) || (rok && r.IsDir) || (sok && prev.Dir) {
			switch {
			case lok && l.Dir && rok && r.IsDir:
				s.st.Entries[p] = entry{Dir: true}
			case lok && l.Dir && !rok:
				if sok && prev.Dir && s.subtreeUnchangedLocal(p, local) {
					deleteLocalDirs = append(deleteLocalDirs, p) // удалили на сервере
				} else if err := s.mkdirRemote(p, dirIDs); err != nil {
					return err
				}
			case rok && r.IsDir && !lok:
				if sok && prev.Dir && s.subtreeUnchangedRemote(p, remote) {
					deleteRemoteDirs = append(deleteRemoteDirs, p) // удалили локально
				} else {
					s.logf("mkdir local %s", p)
					if !s.dry {
						if err := os.MkdirAll(s.abs(p), 0o755); err != nil {
							return err
						}
					}
					s.st.Entries[p] = entry{Dir: true}
				}
			case !lok && !rok:
				delete(s.st.Entries, p)
			default:
				s.log("пропуск %s: с одной стороны файл, с другой папка", p)
			}
			continue
		}

		// --- файлы
		switch {
		case lok && rok:
			if l.SHA == r.SHA256 {
				s.st.Entries[p] = entry{Size: l.Size, MTime: l.MTime, SHA: l.SHA, Ver: r.VersionID}
				continue
			}
			lChanged := !sok || l.SHA != prev.SHA
			rChanged := !sok || r.VersionID != prev.Ver
			switch {
			case lChanged && !rChanged:
				if err := s.upload(p, dirIDs, l); err != nil {
					return err
				}
			case !lChanged && rChanged:
				if err := s.download(p, r, l.SHA); err != nil {
					return err
				}
			default:
				if err := s.conflict(p, r, l.SHA); err != nil {
					return err
				}
			}
		case lok && !rok:
			if sok && l.SHA == prev.SHA {
				if err := s.trashLocal(p); err != nil { // удалён на сервере
					return err
				}
				delete(s.st.Entries, p)
			} else if err := s.upload(p, dirIDs, l); err != nil {
				return err
			}
		case rok && !lok:
			if sok && r.VersionID == prev.Ver {
				if err := s.trashRemote(p, r.ID); err != nil { // удалён локально
					return err
				}
				delete(s.st.Entries, p)
			} else if err := s.download(p, r, ""); err != nil {
				return err
			}
		default:
			delete(s.st.Entries, p)
		}
	}

	// папки удаляем в конце, начиная с самых глубоких
	sort.Sort(sort.Reverse(sort.StringSlice(deleteRemoteDirs)))
	for _, p := range deleteRemoteDirs {
		if parentIn(p, deleteRemoteDirs) {
			delete(s.st.Entries, p)
			continue
		}
		if err := s.trashRemote(p, remote[p].ID); err != nil {
			return err
		}
		s.forget(p)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(deleteLocalDirs)))
	for _, p := range deleteLocalDirs {
		if parentIn(p, deleteLocalDirs) {
			continue
		}
		if err := s.trashLocal(p); err != nil {
			return err
		}
		s.forget(p)
	}

	// Cache only an ETag whose tree we reconciled. Reading a fresh tag after
	// an upload could acknowledge unseen writes made by another client.
	s.st.Etag = etag
	return s.saveState()
}

func parentIn(p string, list []string) bool {
	for _, q := range list {
		if q != p && strings.HasPrefix(p, q+"/") {
			return true
		}
	}
	return false
}

func (s *syncer) forget(p string) {
	for k := range s.st.Entries {
		if k == p || strings.HasPrefix(k, p+"/") {
			delete(s.st.Entries, k)
		}
	}
}

func (s *syncer) localUnchanged(local map[string]localEntry) bool {
	if len(local) != len(s.st.Entries) {
		return false
	}
	for p, l := range local {
		e, ok := s.st.Entries[p]
		if !ok || e.Dir != l.Dir || (!l.Dir && e.SHA != l.SHA) {
			return false
		}
	}
	return true
}

func (s *syncer) subtreeUnchangedLocal(dir string, local map[string]localEntry) bool {
	for p, l := range local {
		if strings.HasPrefix(p, dir+"/") {
			e, ok := s.st.Entries[p]
			if !ok || (!l.Dir && e.SHA != l.SHA) {
				return false
			}
		}
	}
	return true
}

func (s *syncer) subtreeUnchangedRemote(dir string, remote map[string]remoteEntry) bool {
	for p, r := range remote {
		if strings.HasPrefix(p, dir+"/") {
			e, ok := s.st.Entries[p]
			if !ok || (!r.IsDir && e.Ver != r.VersionID) {
				return false
			}
		}
	}
	return true
}

func (s *syncer) abs(rel string) string { return filepath.Join(s.local, filepath.FromSlash(rel)) }

func (s *syncer) logf(f string, a ...any) {
	if s.dry {
		f = "[dry-run] " + f
	}
	s.log(f, a...)
}

// ---------- действия ----------

func (s *syncer) mkdirRemote(p string, dirIDs map[string]string) error {
	if _, ok := dirIDs[p]; ok {
		return nil
	}
	parent, name := path.Split(p)
	parent = strings.TrimSuffix(parent, "/")
	if _, ok := dirIDs[parent]; !ok {
		if err := s.mkdirRemote(parent, dirIDs); err != nil {
			return err
		}
	}
	s.logf("mkdir remote %s", p)
	if s.dry {
		dirIDs[p] = "dry"
		return nil
	}
	var n node
	err := s.c.json("POST", "/api/files/folder", map[string]string{"parent": dirIDs[parent], "name": name}, &n)
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == 409 {
		return fmt.Errorf("папка %s изменилась на сервере, повторите синхронизацию: %w", p, err)
	}
	if err != nil {
		return err
	}
	if n.ID == "" {
		return fmt.Errorf("сервер не вернул идентификатор папки %s", p)
	}
	dirIDs[p] = n.ID
	s.st.Entries[p] = entry{Dir: true}
	return nil
}

func (s *syncer) recoverOffline(p string) error {
	s.stats.conflicts++
	if s.dry {
		s.logf("Локальные правки будут сохранены отдельно: %s", p)
		return nil
	}
	if err := rejectSymlinkPath(s.local, p); err != nil {
		return err
	}
	directory := filepath.Join(s.local, recoveryDir)
	if err := os.Mkdir(directory, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if info, err := os.Lstat(directory); err != nil || !info.IsDir() || redirected(info) {
		return errors.New("недоступна папка локальных копий " + recoveryDir)
	}
	// Rename inside this volume. No existing recovery file can be overwritten.
	batch, err := os.MkdirTemp(directory, "offline-")
	if err != nil {
		return err
	}
	dst := filepath.Join(batch, filepath.FromSlash(p))
	if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	if err = os.Rename(s.abs(p), dst); err != nil {
		return err
	}
	s.logf("На сервере удалено. Локальные правки сохранены: %s", dst)
	return nil
}

func (s *syncer) upload(p string, dirIDs map[string]string, expected localEntry) error {
	parentRel, name := path.Split(p)
	parentRel = strings.TrimSuffix(parentRel, "/")
	if err := s.mkdirRemote(parentRel, dirIDs); err != nil && parentRel != "" {
		return err
	}
	s.logf("↑ %s", p)
	s.stats.up++
	if s.dry {
		return nil
	}
	// Freeze the reviewed local bytes before sending the first chunk. A file
	// still being modified must be re-scanned on the next pass.
	if err := rejectSymlinkPath(s.local, p); err != nil {
		return err
	}
	source, err := os.Open(s.abs(p))
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	changed := errors.New("файл изменился во время подготовки, повторите синхронизацию")
	if !info.Mode().IsRegular() || info.Size() != expected.Size || info.ModTime().UnixNano() != expected.MTime {
		return changed
	}
	if err = requireFreeSpace(s.local, expected.Size); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.local, tmpPrefix+"upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	count, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(source, expected.Size+1))
	if err != nil {
		return err
	}
	sha := hex.EncodeToString(h.Sum(nil))
	current, err := os.Lstat(s.abs(p))
	if err != nil {
		return err
	}
	if count != expected.Size || sha != expected.SHA || !os.SameFile(info, current) || current.Size() != expected.Size || !info.ModTime().Equal(current.ModTime()) {
		return changed
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	parent := dirIDs[parentRel]
	var n struct {
		VersionID string `json:"version_id"`
	}
	if info.Size() <= 2*chunk {
		q := url.Values{"name": {name}}
		if parent != "" {
			q.Set("parent", parent)
		}
		err = s.c.do("POST", "/api/files/upload?"+q.Encode(), f, "application/octet-stream", &n)
	} else {
		err = s.chunkedUpload(f, info.Size(), parent, name, &n)
	}
	if err != nil {
		return fmt.Errorf("загрузка %s: %w", p, err)
	}
	s.st.Entries[p] = entry{Size: info.Size(), MTime: info.ModTime().UnixNano(), SHA: sha, Ver: n.VersionID}
	return nil
}

// chunkedUpload — загрузка частями с продолжением после обрыва.
func (s *syncer) chunkedUpload(f *os.File, size int64, parent, name string, out any) error {
	var up struct {
		ID       string `json:"id"`
		Received int64  `json:"received"`
	}
	if err := s.c.json("POST", "/api/uploads", map[string]any{"parent": parent, "name": name, "size": size}, &up); err != nil {
		return err
	}
	off := int64(0)
	retries := 0
	for off < size {
		n := min(int64(chunk), size-off)
		sec := io.NewSectionReader(f, off, n)
		var res struct {
			Received int64 `json:"received"`
		}
		err := s.c.do("PUT", fmt.Sprintf("/api/uploads/%s?offset=%d", up.ID, off), sec, "application/octet-stream", &res)
		if err != nil {
			retries++
			if retries > 10 {
				return err
			}
			time.Sleep(time.Duration(retries) * 2 * time.Second)
			var cur struct {
				Received int64 `json:"received"`
			}
			if e := s.c.json("GET", "/api/uploads/"+up.ID, nil, &cur); e == nil {
				off = cur.Received
			}
			continue
		}
		retries = 0
		off = res.Received
	}
	return s.c.json("POST", "/api/uploads/"+up.ID+"/complete", nil, out)
}

var errDigestMismatch = errors.New("контрольная сумма не совпала")

func (s *syncer) download(p string, r remoteEntry, expectedSHA string) error {
	s.logf("↓ %s", p)
	s.stats.down++
	if s.dry {
		return nil
	}
	err := s.downloadOnce(p, r, expectedSHA)
	if errors.Is(err, errDigestMismatch) {
		s.logf("Повтор скачивания после ошибки проверки: %s", p)
		return s.downloadOnce(p, r, expectedSHA)
	}
	return err
}

func (s *syncer) downloadOnce(p string, r remoteEntry, expectedSHA string) error {
	dst := s.abs(p)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := requireFreeSpace(filepath.Dir(dst), r.Size); err != nil {
		return err
	}
	req, _ := http.NewRequest("GET", s.c.base+"/api/files/"+r.ID+"/content", nil)
	s.c.authorize(req)
	resp, err := s.c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("скачивание %s: HTTP %d", p, resp.StatusCode)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), tmpPrefix+"*")
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(tmp, h), resp.Body)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	sha := hex.EncodeToString(h.Sum(nil))
	if r.SHA256 != "" && sha != r.SHA256 {
		os.Remove(tmp.Name())
		return fmt.Errorf("скачивание %s: %w", p, errDigestMismatch)
	}
	// Do not publish over a new file or a local edit made while the network
	// request was in flight. A retry must still compare against the initial scan.
	if err := s.checkDestination(p, expectedSHA); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	os.Chtimes(tmp.Name(), r.UpdatedAt, r.UpdatedAt)
	if err := os.Rename(tmp.Name(), dst); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	info, err := os.Stat(dst)
	if err != nil {
		return err
	}
	s.st.Entries[p] = entry{Size: info.Size(), MTime: info.ModTime().UnixNano(), SHA: sha, Ver: r.VersionID}
	return nil
}

func (s *syncer) checkDestination(p, expectedSHA string) error {
	if err := rejectSymlinkPath(s.local, p); err != nil {
		return err
	}
	dst := s.abs(p)
	info, err := os.Lstat(dst)
	if os.IsNotExist(err) && expectedSHA == "" {
		return nil
	}
	if err != nil {
		return err
	}
	if expectedSHA != "" && info.Mode().IsRegular() {
		sha, err := hashFile(dst)
		if err != nil {
			return err
		}
		current, err := os.Lstat(dst)
		if err != nil {
			return err
		}
		if sha == expectedSHA && os.SameFile(info, current) && info.Size() == current.Size() && info.ModTime().Equal(current.ModTime()) {
			return nil
		}
	}
	return fmt.Errorf("файл %s изменился локально во время скачивания, повторите синхронизацию", p)
}

func (s *syncer) conflict(p string, r remoteEntry, expectedSHA string) error {
	host, _ := os.Hostname()
	ext := path.Ext(p)
	base := strings.TrimSuffix(p, ext)
	cp := fmt.Sprintf("%s (конфликт %s %s)%s", base, host, time.Now().Format("2006-01-02 1504"), ext)
	s.logf("конфликт %s → локальная копия сохранена как %s", p, path.Base(cp))
	s.stats.conflicts++
	if s.dry {
		return nil
	}
	if err := preserveConflict(s.abs(p), s.abs(cp)); err != nil {
		return err
	}
	return s.download(p, r, expectedSHA) // конфликтная копия загрузится следующим проходом как новый файл
}

// Keep the original until a complete, verified download atomically replaces it.
// O_EXCL also protects copies made by another process or in the same minute.
func preserveConflict(source, candidate string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	ext := filepath.Ext(candidate)
	base := strings.TrimSuffix(candidate, ext)
	for n := 0; ; n++ {
		dst := candidate
		if n > 0 {
			dst = fmt.Sprintf("%s-%d%s", base, n, ext)
		}
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		if err == nil {
			err = out.Sync()
		}
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			os.Remove(dst)
			return err
		}
		return os.Chtimes(dst, info.ModTime(), info.ModTime())
	}
}

func (s *syncer) trashLocal(p string) error {
	s.logf("✕ local %s (в %s)", p, trashDir)
	s.stats.delL++
	if s.dry {
		return nil
	}
	dst := filepath.Join(s.local, trashDir, time.Now().Format("2006-01-02_150405"), filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(s.abs(p), dst)
}

func (s *syncer) trashRemote(p, id string) error {
	s.logf("✕ remote %s (в корзину)", p)
	s.stats.delR++
	if s.dry {
		return nil
	}
	err := s.c.json("DELETE", "/api/files/"+id, nil, nil)
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == 404 {
		return nil
	}
	return err
}

// ---------- публичный API ----------

// Config — что и с чем синхронизировать.
type Config struct {
	// DeleteApproval permits only the exact deletion plan identified by its token.
	DeleteApproval string
	Server         string // https://cloud.example.ru
	User           string
	MangoID        bool   // Password holds a revocable CloudBox session for this mode.
	Password       string // пароль приложения из настроек CloudBox
	Local          string // локальная папка (~ раскрывается)
	Remote         string // папка на сервере, например /Документы
	DryRun         bool   // только показать, что будет сделано
}

// Stats — итог одного прохода.
type Stats struct {
	Up, Down, DelLocal, DelRemote, Conflicts int
}

// Changed — сделал ли проход хоть что-нибудь.
func (s Stats) Changed() bool { return s.Up+s.Down+s.DelLocal+s.DelRemote+s.Conflicts > 0 }

// Syncer — синхронизация одной пары папок. Состояние хранится в .cloudbox-sync.json внутри локальной папки.
type Syncer struct{ s *syncer }

// New готовит синхронизацию. logf получает строки журнала (nil — молча).
func New(cfg Config, logf func(format string, a ...any)) (*Syncer, error) {
	if cfg.Server == "" || cfg.User == "" || cfg.Password == "" || cfg.Local == "" {
		return nil, errors.New("укажите сервер, пользователя, пароль приложения и локальную папку")
	}
	if cfg.MangoID {
		if err := validateOrigin(cfg.Server); err != nil {
			return nil, err
		}
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	abs, err := filepath.Abs(ExpandHome(cfg.Local))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	remote := cfg.Remote
	if remote == "" {
		remote = "/"
	}
	s := &syncer{
		deleteApproval: cfg.DeleteApproval,
		c:              &client{base: strings.TrimRight(cfg.Server, "/"), user: cfg.User, pass: cfg.Password, bearer: cfg.MangoID, http: &http.Client{CheckRedirect: noRedirect}},
		local:          abs, remote: remote, dry: cfg.DryRun, log: logf,
	}
	s.loadState()
	return &Syncer{s: s}, nil
}

// Local — абсолютный путь синхронизируемой папки.
func (x *Syncer) Local() string { return x.s.local }

// Run — один проход синхронизации.
func (x *Syncer) Run() (Stats, error) {
	err := x.s.run()
	st := x.s.stats
	return Stats{Up: st.up, Down: st.down, DelLocal: st.delL, DelRemote: st.delR, Conflicts: st.conflicts}, err
}

// Check проверяет адрес сервера и пароль приложения (для мастера настройки).
func Check(server, user, password string) error {
	c := &client{base: strings.TrimRight(server, "/"), user: user, pass: password, http: &http.Client{Timeout: 15 * time.Second}}
	var me struct {
		User struct {
			Username string `json:"username"`
		} `json:"user"`
	}
	if err := c.json("GET", "/api/me", nil, &me); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.Status == 401 {
			return errors.New("неверное имя пользователя или пароль приложения")
		}
		return fmt.Errorf("сервер недоступен: %v", err)
	}
	return nil
}
