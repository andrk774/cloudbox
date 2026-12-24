package studio

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

var reviewName = regexp.MustCompile("^[a-f0-9]{64}[.]mreview$")
var reviewError = errors.New("Проверьте целостность файла правок и доступ к папке")

func (s *Studio) attachReviews(mux *http.ServeMux) {
	mux.HandleFunc("GET /studio/review.html", func(w http.ResponseWriter, r *http.Request) {
		exe, e := os.Executable()
		if e != nil {
			http.Error(w, "Mango Review", 500)
			return
		}
		path := filepath.Join(filepath.Dir(exe), "Mango-Review.html")
		bad := func() {
			http.Error(w, "Поместите Mango-Review.html из этой же сборки рядом с mango-desktop.", 409)
		}
		if fi, e := os.Lstat(path); e != nil || !fi.Mode().IsRegular() || fi.Size() > 24<<20 {
			bad()
			return
		}
		b, e := os.ReadFile(path)
		hash := sha256.Sum256(b)
		if e != nil || hex.EncodeToString(hash[:]) != reviewHash {
			bad()
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Write(b)
	})
	for _, op := range []string{"review-save", "review-list", "review-read"} {
		mux.HandleFunc("POST /studio/api/"+op, func(w http.ResponseWriter, r *http.Request) {
			res, e := s.reviews(op, r)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if b, ok := res.([]byte); ok && e == nil {
				w.Header().Set("Content-Type", "application/octet-stream")
				w.Write(b)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if e != nil {
				w.WriteHeader(400)
				res = reply{"error": e.Error()}
			}
			json.NewEncoder(w).Encode(res)
		})
	}
}

func (s *Studio) reviews(op string, r *http.Request) (any, error) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	q := r.URL.Query()
	root := s.direct()
	scope := q.Get("scope")
	if scope != "direct" {
		root = s.active()
		if root == "" || key(root) != scope {
			return nil, errors.New("Профиль изменился. Вернитесь в Mango Direct")
		}
	}
	if e := ensure(root); e != nil {
		return nil, reviewError
	}
	for _, sub := range []string{"Artex", "Reviews"} {
		root = filepath.Join(root, sub)
		if e := ensure(root); e != nil {
			return nil, reviewError
		}
	}
	dir, e := os.OpenRoot(root)
	if e != nil {
		return nil, reviewError
	}
	defer dir.Close()
	if op == "review-list" {
		entries, e := os.ReadDir(root)
		if e != nil {
			return nil, reviewError
		}
		list := []reply{}
		for _, f := range entries {
			if !reviewName.MatchString(f.Name()) {
				continue
			}
			if fi, e := f.Info(); e == nil && fi.Mode().IsRegular() && fi.Size() > 0 && fi.Size() <= maxFile {
				list = append(list, reply{"name": f.Name(), "size": fi.Size(), "when": fi.ModTime().UnixMilli()})
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i]["when"].(int64) > list[j]["when"].(int64) })
		return list, nil
	}
	read := func(name string) ([]byte, error) {
		if !reviewName.MatchString(name) {
			return nil, reviewError
		}
		fi, e := dir.Lstat(name)
		if e != nil || !fi.Mode().IsRegular() || fi.Size() < 1 || fi.Size() > maxFile {
			return nil, reviewError
		}
		f, e := dir.Open(name)
		if e != nil {
			return nil, reviewError
		}
		defer f.Close()
		data, e := io.ReadAll(io.LimitReader(f, maxFile+1))
		sum := sha256.Sum256(data)
		if e != nil || int64(len(data)) != fi.Size() || hex.EncodeToString(sum[:])+".mreview" != name {
			return nil, reviewError
		}
		return data, nil
	}
	if op == "review-read" {
		return read(q.Get("name"))
	}
	if op != "review-save" || r.ContentLength > maxFile {
		return nil, reviewError
	}
	tmp, e := os.CreateTemp(root, ".cloudbox-tmp-")
	if e != nil {
		return nil, reviewError
	}
	defer os.Remove(tmp.Name())
	hash := sha256.New()
	size, e := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(r.Body, maxFile+1))
	if e == nil {
		e = tmp.Sync()
	}
	ce := tmp.Close()
	if e != nil || ce != nil || size < 1 || size > maxFile {
		return nil, reviewError
	}
	name := hex.EncodeToString(hash.Sum(nil)) + ".mreview"
	if scope != "direct" && s.active() != rootOfReviews(root) {
		return nil, reviewError
	}
	if e = dir.Link(filepath.Base(tmp.Name()), name); e != nil {
		if !os.IsExist(e) {
			return nil, reviewError
		}
		if _, e = read(name); e != nil {
			return nil, e
		}
	}
	return reply{"name": name}, nil
}
func rootOfReviews(p string) string { return filepath.Dir(filepath.Dir(p)) }
