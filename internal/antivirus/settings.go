package antivirus

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// A service instance has one operator-defined scanner policy. A user request
// cannot change the mode, register a new destination, or turn off inspection.
type Policy struct {
	Shared  bool
	path    string
	targets []string
}

type Selection struct {
	Target  string `json:"target"`
	Timeout int    `json:"timeout"`
}
type Info struct {
	Shared  bool     `json:"shared"`
	Targets []string `json:"targets,omitempty"`
	Selection
	Invalid  bool `json:"invalid"`
	Disabled bool `json:"disabled"`
}

var active atomic.Pointer[Policy]

// Configure once at startup, before starting workers or serving requests.
func Configure(directory string, connected bool) {
	p := NewPolicy(directory, connected)
	active.Store(&p)
}

func NewPolicy(directory string, connected bool) Policy {
	shared := connected || strings.EqualFold(strings.TrimSpace(os.Getenv("MANGO_ANTIVIRUS_SCOPE")), "shared")
	first := strings.TrimSpace(os.Getenv("MANGO_ANTIVIRUS_ADDR"))
	if first == "" {
		if shared {
			first = "mango-antivirus:3310"
		} else {
			first = "127.0.0.1:3310"
		}
	}
	p := Policy{Shared: shared, path: filepath.Join(directory, ".clamav", "selection.json"), targets: []string{first}}
	if !shared {
		for _, v := range strings.Split(os.Getenv("MANGO_ANTIVIRUS_TARGETS"), ",") {
			v = strings.TrimSpace(v)
			if v != "" && !slices.Contains(p.targets, v) {
				p.targets = append(p.targets, v)
			}
		}
	}
	return p
}

func (p Policy) valid(s Selection) bool {
	if s.Timeout < 5 || s.Timeout > 180 || !slices.Contains(p.targets, s.Target) {
		return false
	}
	host, port, err := net.SplitHostPort(s.Target)
	n, parse := strconv.Atoi(port)
	return err == nil && host != "" && !strings.ContainsAny(host, " \t\r\n/@") && parse == nil && n > 0 && n <= 65535
}

func (p Policy) Info() Info {
	in := Info{Shared: p.Shared, Disabled: os.Getenv("MANGO_ANTIVIRUS_MODE") == "disabled"}
	if p.Shared {
		// Report an unusable operator setting without exposing the address.
		in.Invalid = !p.valid(Selection{p.targets[0], 45})
		return in
	}
	in.Targets = slices.Clone(p.targets)
	in.Selection = Selection{p.targets[0], 45}
	var saved Selection
	b, err := os.ReadFile(p.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		in.Invalid = !p.valid(in.Selection)
	case err != nil || json.Unmarshal(b, &saved) != nil || !p.valid(saved):
		in.Invalid = true
	default:
		in.Selection = saved
	}
	return in
}

func (p Policy) Client() (Client, error) {
	in := p.Info()
	if in.Invalid || in.Disabled {
		return Client{}, ErrUnavailable
	}
	if p.Shared {
		in.Selection = Selection{p.targets[0], 45}
	}
	if !p.valid(in.Selection) {
		return Client{}, ErrUnavailable
	}
	return Client{Address: in.Target, Timeout: time.Duration(in.Timeout) * time.Second, Limit: MaxBytes}, nil
}

func CurrentClient() (Client, error) {
	if p := active.Load(); p != nil {
		return p.Client()
	}
	return NewPolicy("", true).Client()
}

var ErrShared = errors.New("управление общим сканером доступно в Mango ID")
var ErrSettings = errors.New("выберите разрешённый сканер и время от 5 до 180 секунд")

// Probe the same protocol as a real upload with constant, non-user data.
func (p Policy) Apply(ctx context.Context, s Selection, save bool) error {
	if p.Shared {
		if save || s != (Selection{}) {
			return ErrShared
		}
		s = Selection{p.targets[0], 45}
	}
	if !p.valid(s) {
		if p.Shared {
			return ErrUnavailable
		}
		return ErrSettings
	}
	if os.Getenv("MANGO_ANTIVIRUS_MODE") == "disabled" {
		return ErrUnavailable
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		return ErrUnavailable
	}
	const sample = "ClamAV connection test"
	c := Client{Address: s.Target, Timeout: min(time.Duration(s.Timeout)*time.Second, 5*time.Second), Limit: MaxBytes}
	if err := c.Scan(ctx, strings.NewReader(sample), int64(len(sample))); err != nil {
		return ErrUnavailable
	}
	if !save {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	dir := filepath.Dir(p.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "selection-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	err = json.NewEncoder(f).Encode(s)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(f.Name(), p.path)
}
