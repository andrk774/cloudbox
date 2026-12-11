// Package errorreport delivers bounded code metadata, never exception messages.
package errorreport

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

type Event struct {
	Type      string   `json:"type"`
	Component string   `json:"component"`
	Frames    []string `json:"frames"`
}
type Envelope struct {
	Source string `json:"source"`
	Event  Event  `json:"event"`
}

var clientType = regexp.MustCompile(`^[A-Za-z0-9_.$]{1,120}$`)
var clientFrame = regexp.MustCompile(`^(?:/web/[A-Za-z0-9_./-]{1,120}\.js:[0-9]{1,8}:[0-9]{1,8}|package:cloudbox/[A-Za-z0-9_./-]{1,120}\.dart:[0-9]{1,8}:[0-9]{1,8})$`)

func ValidClient(e Envelope) bool {
	if (e.Source != "web" && e.Source != "android") || !clientType.MatchString(e.Event.Type) || (e.Event.Component != "web" && e.Event.Component != "android") || len(e.Event.Frames) > 12 {
		return false
	}
	for _, frame := range e.Event.Frames {
		if !clientFrame.MatchString(frame) {
			return false
		}
	}
	return true
}

type Reporter struct {
	url, key string
	client   *http.Client
	queue    chan Envelope
	cancel   context.CancelFunc
	once     sync.Once
}

func NewFromEnv(product string) *Reporter {
	endpoint := os.Getenv("MANGO_ERROR_TRACKER_URL")
	if endpoint == "" {
		return nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "/api/v1/error-ingest" {
		return nil
	}
	production := u.Scheme == "https" && u.Host == "social.mangoecosystem.ru"
	test := os.Getenv("MANGO_ENV") == "TEST" && u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")
	if !production && !test {
		return nil
	}
	file, err := os.Open(os.Getenv("MANGO_ERROR_TRACKER_KEY_FILE")) // #nosec G703 -- trusted operator configuration
	if err != nil {
		return nil
	}
	defer func() { _ = file.Close() }()
	b, err := io.ReadAll(io.LimitReader(file, 130))
	if err != nil {
		return nil
	}
	key := strings.TrimSpace(string(b))
	if len(key) != 64 {
		return nil
	}
	if _, err = hex.DecodeString(key); err != nil {
		return nil
	}
	if product != "socialnet" && product != "cloudbox" && product != "messenger" {
		return nil
	}
	r := &Reporter{url: endpoint, key: product + "." + key, queue: make(chan Envelope, 32), client: &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	ctx, cancel := context.WithCancel(context.Background()) // #nosec G118 -- returned Reporter owns cancel; Close calls it once
	r.cancel = cancel
	go r.run(ctx)
	return r
}

func (r *Reporter) Close() {
	if r != nil {
		r.once.Do(r.cancel)
	}
}
func (r *Reporter) Report(source string, e Event) {
	if r == nil {
		return
	}
	select {
	case r.queue <- Envelope{source, e}:
	default:
	}
}
func (r *Reporter) run(ctx context.Context) {
	reset := time.Now()
	budget := 30
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-r.queue:
			if time.Since(reset) >= time.Minute {
				reset = time.Now()
				budget = 30
			}
			if budget <= 0 {
				continue
			}
			budget--
			payload, err := json.Marshal(event)
			if err != nil || len(payload) > 8192 {
				continue
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, bytes.NewReader(payload))
			if err != nil {
				continue
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+r.key)
			if res, err := r.client.Do(req); err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1024))
				_ = res.Body.Close()
			}
		}
	}
}

func CodeEvent(kind, component string, skip int) Event {
	pcs := make([]uintptr, 32)
	n := runtime.Callers(skip+1, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	out := []string{}
	for {
		f, more := frames.Next()
		if (strings.HasPrefix(f.Function, "github.com/andrk774/cloudbox/") || strings.HasPrefix(f.Function, "socialnet/")) && !strings.Contains(f.Function, "/errorreport.") {
			name := strings.ReplaceAll(strings.ReplaceAll(f.Function, "(", ""), ")", "")
			name = strings.ReplaceAll(name, "*", "")
			out = append(out, fmt.Sprintf("%s@%s:%d", name, filepath.Base(f.File), f.Line))
		}
		if !more || len(out) == 12 {
			break
		}
	}
	return Event{kind, component, out}
}

// Handler ignores log messages and arbitrary attributes, including request data.
// WithAttrs/WithGroup retain normal logging, but never add attributes to telemetry.
type Handler struct {
	Next       slog.Handler
	Reporter   *Reporter
	SkipServer bool
}

func (h Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.Next.Enabled(ctx, level)
}
func (h Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return Handler{h.Next.WithAttrs(attrs), h.Reporter, h.SkipServer}
}
func (h Handler) WithGroup(name string) slog.Handler {
	return Handler{h.Next.WithGroup(name), h.Reporter, h.SkipServer}
}
func (h Handler) Handle(ctx context.Context, record slog.Record) error {
	if record.Level >= slog.LevelError {
		kind := "LogError"
		summary := false
		record.Attrs(func(a slog.Attr) bool {
			if a.Key == "status" {
				summary = true
			}
			if err, ok := a.Value.Any().(error); ok {
				kind = fmt.Sprintf("%T", err)
			}
			return true
		})
		if !summary {
			event := CodeEvent(kind, "background", 3)
			source := "worker"
			for _, frame := range event.Frames {
				if strings.Contains(frame, "/api.") || strings.Contains(frame, "/httpapi.") {
					source = "server"
					event.Component = "api"
					break
				}
			}
			if source != "server" || !h.SkipServer {
				h.Reporter.Report(source, event)
			}
		}
	}
	return h.Next.Handle(ctx, record)
}
