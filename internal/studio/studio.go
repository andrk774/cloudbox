// Package studio provides tools in the existing, authenticated desktop window.
// No handler in this file is shared with the file transfer listener.
package studio

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed ui
var web embed.FS

type Studio struct {
	home, config string
	active       func() string
	open         func(string) error
	mu           sync.Mutex
	backupMu     sync.Mutex
	saveMu       sync.Mutex
	closed       bool
	peer         *process
	hand         *exchange
}

func Attach(mux *http.ServeMux, home, config string, active func() string, open func(string) error) func() {
	s := &Studio{home: home, config: filepath.Join(config, "direct33"), active: active, open: open}
	s.attachReviews(mux)
	ui, _ := fs.Sub(web, "ui")
	files := http.StripPrefix("/studio/", http.FileServer(http.FS(ui)))
	mux.HandleFunc("GET /studio/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("POST /studio/api/{op}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		res, err := s.run(r)
		if err != nil {
			w.WriteHeader(400)
			res = map[string]string{"error": err.Error()}
		}
		json.NewEncoder(w).Encode(res)
	})
	return s.close
}
func (s *Studio) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.peer != nil {
		s.peer.cancel()
		<-s.peer.done
	}
	if s.hand != nil {
		s.hand.stop()
	}
}
func (s *Studio) direct() string { return filepath.Join(s.home, "Mango Direct") }
func (s *Studio) inbox() string  { return filepath.Join(s.home, "Mango Received") }
func ensure(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("Укажите домашнюю папку")
	}
	if e := os.MkdirAll(path, 0700); e != nil {
		return e
	}
	p, e := filepath.EvalSymlinks(path)
	if e != nil || p != path {
		return errors.New("Используйте папку без символических ссылок")
	}
	return nil
}

type request struct {
	Scope, Name, IP, PIN, ID, Password, Action, PeerIP string
	Port                                               int
	Accept                                             bool
}
type reply map[string]any

func key(path string) string { h := sha256.Sum256([]byte(path)); return hex.EncodeToString(h[:10]) }
func (s *Studio) run(r *http.Request) (any, error) {
	op := r.PathValue("op")
	var in request
	raw := op == "offer" || op == "write"
	if raw {
		in.Scope = r.URL.Query().Get("scope")
		in.Name = r.URL.Query().Get("name")
	} else if json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&in) != nil {
		return nil, errors.New("Проверьте параметры")
	}
	root := s.direct()
	cloud := s.active()
	if in.Scope != "" && in.Scope != "direct" {
		if cloud == "" || in.Scope != key(cloud) {
			return nil, errors.New("Профиль изменился. Заново откройте страницу")
		}
		root = cloud
	}
	if e := ensure(root); e != nil {
		return nil, e
	}
	if e := ensure(s.config); e != nil {
		return nil, e
	}
	switch op {
	case "state":
		s.mu.Lock()
		defer s.mu.Unlock()
		result := reply{"root": root, "ips": addresses(), "current": "", "running": false}
		if cloud != "" {
			result["current"] = key(cloud)
		}
		if s.peer != nil {
			result["running"] = s.peer.running()
			result["peer"] = s.peer.ID
		}
		if s.hand != nil {
			result["exchange"] = s.hand.info()
		}
		return result, nil
	case "open":
		if in.Action == "received" {
			root = s.inbox()
		} else if in.Action == "backup" {
			root = s.repo()
		} else if in.Action == "restored" {
			root = filepath.Join(s.home, "Mango Restored")
		}
		if e := ensure(root); e != nil {
			return nil, e
		}
		return reply{}, s.open(root)
	case "identity", "start", "stop":
		return s.link(op, in)
	case "backup":
		if !s.backupMu.TryLock() {
			return nil, errors.New("Уже выполняется копирование")
		}
		defer s.backupMu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Hour)
		defer cancel()
		return s.backup(ctx, root, in)
	case "receive", "cancel", "approve", "offer":
		return s.transfer(op, in, r)
	case "list", "read", "write":
		return s.change(root, op, in, r.Body)
	}
	return nil, errors.New("Нет такой операции")
}

var valid = regexp.MustCompile("^[0-9a-f]{64}[.](note|parts)$")

const chunk = 1024 * 1024

// One file per immutable CRDT update. Deduplication is content based and
// concurrent writers never replace another device's state.
func (s *Studio) change(root, op string, in request, body io.Reader) (any, error) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	p := filepath.Join(root, "Mango Notes")
	if e := ensure(p); e != nil {
		return nil, e
	}
	dir, e := os.OpenRoot(p)
	if e != nil {
		return nil, e
	}
	defer dir.Close()
	if op == "list" {
		files, e := os.ReadDir(p)
		if e != nil {
			return nil, e
		}
		names := []string{}
		for _, f := range files {
			if valid.MatchString(f.Name()) && f.Type().IsRegular() {
				names = append(names, f.Name())
			}
		}
		return names, nil
	}
	var data []byte
	if op == "read" {
		if !valid.MatchString(in.Name) {
			return nil, errors.New("Неверная запись")
		}
		if fi, e := dir.Lstat(in.Name); e != nil || !fi.Mode().IsRegular() {
			return nil, errors.New("Файл недоступен")
		}
		f, e := dir.Open(in.Name)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		body = f
	} else if in.Name != "parts" && in.Name != "note" {
		return nil, errors.New("Неверный тип данных")
	}
	data, e = io.ReadAll(io.LimitReader(body, chunk+1))
	if e != nil || len(data) == 0 || len(data) > chunk {
		return nil, errors.New("Пустое или слишком большое изменение")
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	if op == "read" {
		if !strings.HasPrefix(in.Name, sum+".") {
			return nil, errors.New("Контрольная сумма не совпала")
		}
		return data, nil
	}
	name := sum + "." + in.Name
	tmp, e := os.CreateTemp(p, ".cloudbox-tmp-")
	if e != nil {
		return nil, e
	}
	defer os.Remove(tmp.Name())
	_, e = tmp.Write(data)
	if e == nil {
		e = tmp.Sync()
	}
	if closeErr := tmp.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return nil, e
	}
	if e = dir.Link(filepath.Base(tmp.Name()), name); e != nil {
		if !os.IsExist(e) {
			return nil, e
		}
		fi, err := dir.Lstat(name)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() != int64(len(data)) {
			return nil, errors.New("Конфликт данных")
		}
		prev, err := dir.ReadFile(name)
		if err != nil || sha256.Sum256(prev) != sha256.Sum256(data) {
			return nil, errors.New("Конфликт данных")
		}
	}
	return reply{"name": name}, nil
}

// Reserved prevents two independent sync engines sharing files.
func Reserved(home, folder string) bool {
	inside := func(root, child string) bool {
		rel, e := filepath.Rel(root, child)
		return e == nil && (rel == "." || filepath.IsLocal(rel))
	}
	for _, name := range []string{"Mango Direct", "Mango Backups", "Mango Received", "Mango Restored"} {
		root := filepath.Join(home, name)
		if inside(root, folder) || inside(folder, root) {
			return true
		}
	}
	return false
}
