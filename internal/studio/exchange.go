package studio

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/andrk774/cloudbox/internal/secure"
)

const maxFile = 128 << 20
const proto = "/api/localsend/v2/"

type metadata struct {
	ID   string `json:"id"`
	Name string `json:"fileName"`
	Size int64  `json:"size"`
	Hash string `json:"sha256,omitempty"`
	Type string `json:"fileType"`
}

var badName = regexp.MustCompile("(?i)^((con|nul|aux|prn|lpt[0-9]|com[0-9])([.]|$)|[. ])|[[:cntrl:]/\\\\:*?\"<>|]|[. ]$")

func safe(name string) bool {
	return name != "" && len(name) < 200 && !badName.MatchString(name) && filepath.IsLocal(name) && filepath.Base(name) == name
}

type exchange struct {
	mu                                     sync.Mutex
	cert                                   *x509.Certificate
	server                                 *http.Server
	timer                                  *time.Timer
	pin, qr, fp, addr, invite              string
	path, inbox                            string
	failures                               int
	state, peer, session, token, requestID string
	file                                   metadata
	accept                                 chan bool
}

func (h *exchange) stop() {
	h.mu.Lock()
	if h.timer != nil {
		h.timer.Stop()
	}
	h.state = "closed"
	h.mu.Unlock()
	h.server.Close()
	if h.path != "" {
		os.Remove(h.path)
	}
}
func (h *exchange) info() reply {
	h.mu.Lock()
	defer h.mu.Unlock()
	return reply{"address": h.addr, "pin": h.pin, "qr": h.qr, "state": h.state, "request": h.requestID, "name": h.file.Name, "size": h.file.Size, "peer": h.peer, "offering": h.path != ""}
}
func (s *Studio) transfer(op string, in request, r *http.Request) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("Клиент закрыт")
	}
	if op == "cancel" {
		if s.hand != nil {
			s.hand.stop()
			s.hand = nil
		}
		return reply{}, nil
	}
	if op == "approve" {
		h := s.hand
		if h != nil {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.state == "pending" && in.ID == h.requestID {
				select {
				case h.accept <- in.Accept:
					return reply{}, nil
				default:
				}
			}
		}
		return nil, errors.New("Запрос уже закрыт")
	}
	ip := in.IP
	if op == "offer" {
		ip = r.URL.Query().Get("ip")
	}
	if !local(ip) {
		return nil, errors.New("Выберите частный IPv4 этого ПК")
	}
	if e := ensure(s.inbox()); e != nil {
		return nil, e
	}
	h := &exchange{inbox: s.inbox()}
	if op == "offer" {
		if !safe(in.Name) {
			return nil, errors.New("Недопустимое имя файла")
		}
		tmp, e := os.CreateTemp(s.config, "offer-")
		if e != nil {
			return nil, e
		}
		hash := sha256.New()
		n, e := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(r.Body, maxFile+1))
		ce := tmp.Close()
		if e != nil || ce != nil || n > maxFile || n < 1 {
			os.Remove(tmp.Name())
			return nil, errors.New("Нужен непустой файл до 128 МиБ")
		}
		h.path = tmp.Name()
		h.file = metadata{"one", in.Name, n, fmt.Sprintf("%x", hash.Sum(nil)), "application/octet-stream"}
	}
	if s.hand != nil {
		s.hand.stop()
		s.hand = nil
	}
	if e := h.listen(ip, 53317); e != nil {
		if h.path != "" {
			os.Remove(h.path)
		}
		return nil, e
	}
	s.hand = h
	return h.info(), nil
}
func (h *exchange) listen(ip string, port int) error {
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return e
	}
	crt := x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), NotBefore: time.Now().Add(-5 * time.Minute), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP(ip)}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, e := x509.CreateCertificate(rand.Reader, &crt, &crt, &k.PublicKey, k)
	if e != nil {
		return e
	}
	h.cert, e = x509.ParseCertificate(der)
	if e != nil {
		return e
	}
	h.fp = fmt.Sprintf("%x", sha256.Sum256(der))
	pin, e := rand.Int(rand.Reader, big.NewInt(1000000))
	if e != nil {
		return e
	}
	h.pin = fmt.Sprintf("%06d", pin)
	h.invite = secure.Token(32)
	l, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.ParseIP(ip), Port: port})
	if e != nil {
		return e
	}
	h.addr = l.Addr().String()
	h.qr = fmt.Sprintf("mangobridge://hub/%s/%d/%s/%s", ip, l.Addr().(*net.TCPAddr).Port, h.fp, h.invite)
	h.state = "waiting"
	h.server = &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 4 * time.Minute, WriteTimeout: 4 * time.Minute, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16384}
	h.timer = time.AfterFunc(10*time.Minute, h.stop)
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: k}}}
	go h.server.Serve(tls.NewListener(l, cfg))
	return nil
}
func (h *exchange) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if (!private(ip) && ip != "127.0.0.1") || r.Host != h.addr || r.Header.Get("Origin") != "" {
		w.WriteHeader(403)
		return
	}
	q := r.URL.Query()
	info := reply{"version": "2.1", "alias": "Mango Direct", "protocol": "https", "fingerprint": h.fp, "deviceType": "desktop", "download": h.path != "", "port": 53317}
	out := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
	action := r.Method + " " + r.URL.Path
	switch action {
	case "POST " + proto + "register", "GET " + proto + "info":
		out(info)
		return
	case "POST " + proto + "prepare-upload", "POST " + proto + "prepare-download":
		down := strings.HasSuffix(action, "download")
		if down != (h.path != "") {
			w.WriteHeader(403)
			return
		}
		var f metadata
		if !down {
			var data struct {
				Files map[string]metadata `json:"files"`
			}
			if json.NewDecoder(io.LimitReader(r.Body, 32768)).Decode(&data) != nil || len(data.Files) != 1 {
				w.WriteHeader(400)
				return
			}
			for id, x := range data.Files {
				if id == "" || id != x.ID || len(id) > 128 || !safe(x.Name) || x.Size <= 0 || x.Size > maxFile {
					w.WriteHeader(400)
					return
				}
				f = x
			}
		}
		h.mu.Lock()
		if h.failures >= 8 {
			h.mu.Unlock()
			w.WriteHeader(429)
			return
		}
		if !secure.Equal(q.Get("pin"), h.pin) && !secure.Equal(q.Get("pin"), h.invite) {
			if q.Get("pin") != "" {
				h.failures++
			}
			h.mu.Unlock()
			w.WriteHeader(401)
			return
		}
		if h.state != "waiting" {
			h.mu.Unlock()
			w.WriteHeader(409)
			return
		}
		h.state = "pending"
		h.peer = ip
		h.requestID = secure.Token(16)
		if !down {
			h.file = f
		}
		ch := make(chan bool, 1)
		h.accept = ch
		h.mu.Unlock()
		ok := false
		select {
		case ok = <-ch:
		case <-time.After(65 * time.Second):
		case <-r.Context().Done():
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.state != "pending" || !ok {
			if h.state == "pending" {
				h.state = "waiting"
			}
			w.WriteHeader(403)
			return
		}
		h.session = secure.Token(32)
		h.token = secure.Token(32)
		h.state = "accepted"
		if down {
			out(reply{"sessionId": h.session, "info": info, "files": reply{h.file.ID: h.file}})
		} else {
			out(reply{"sessionId": h.session, "files": reply{h.file.ID: h.token}})
		}
		return
	case "GET " + proto + "download", "POST " + proto + "upload":
		down := r.Method == "GET"
		h.mu.Lock()
		if h.state != "accepted" || ip != h.peer || down != (h.path != "") || !secure.Equal(q.Get("sessionId"), h.session) || q.Get("fileId") != h.file.ID || (!down && !secure.Equal(q.Get("token"), h.token)) {
			h.mu.Unlock()
			w.WriteHeader(403)
			return
		}
		h.state = "moving"
		f := h.file
		h.mu.Unlock()
		ok := false
		defer func() {
			h.mu.Lock()
			if h.state == "moving" {
				h.state = "error"
				if ok {
					h.state = "done"
				}
			}
			h.mu.Unlock()
		}()
		if down {
			file, e := os.Open(h.path)
			if e != nil {
				w.WriteHeader(404)
				return
			}
			defer file.Close()
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", fmt.Sprint(f.Size))
			n, e := io.Copy(w, file)
			ok = e == nil && n == f.Size
			return
		}
		if e := receive(r.Context(), h.inbox, f, r.Body); e != nil {
			if errors.Is(e, os.ErrExist) {
				h.mu.Lock()
				if h.state == "moving" {
					h.state = "exists"
				}
				h.mu.Unlock()
				w.WriteHeader(http.StatusConflict)
				return
			}
			w.WriteHeader(422)
			return
		}
		ok = true
		w.WriteHeader(200)
	default:
		w.WriteHeader(404)
	}
}
func receive(ctx context.Context, inbox string, f metadata, body io.Reader) error {
	if !safe(f.Name) || f.Size < 1 || f.Size > maxFile {
		return errors.New("invalid file")
	}
	tmp, e := os.CreateTemp(inbox, ".mango-part-")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	hash := sha256.New()
	n, e := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(body, f.Size+1))
	closed := tmp.Close()
	if e != nil || closed != nil || n != f.Size || ctx.Err() != nil || f.Hash != "" && !strings.EqualFold(f.Hash, fmt.Sprintf("%x", hash.Sum(nil))) {
		return errors.New("incomplete transfer")
	}
	return os.Link(tmp.Name(), filepath.Join(inbox, f.Name))
}
