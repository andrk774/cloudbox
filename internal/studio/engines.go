package studio

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var digests = map[string]string{
	"syncthing":     "84d811382ba052f7cd124ef87a5350f3f4e245e3e862e695bc80bbb27db2e2eb",
	"syncthing.exe": "e844a794eb7698dd2b9e315117cb3bdf90f79bdd8126badb77d6dd0e1a047ce8",
	"kopia":         "e306c3d48b47756912928738241baffe68d1a8a16ab804ab3fbabd725a61df7f",
	"kopia.exe":     "96c0946314b50dcc7c5ae9d3ec7e3763e742fcebf7d5cbebdaac3ceee5fb3bd7",
}

func engine(name string) (string, error) {
	exe, e := os.Executable()
	if e != nil {
		return "", e
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(filepath.Dir(exe), name)
	f, e := os.Open(path)
	if e != nil {
		return "", fmt.Errorf("Не найден %s рядом с клиентом", name)
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil || fmt.Sprintf("%x", h.Sum(nil)) != digests[name] {
		return "", fmt.Errorf("Проверьте версию и контрольную сумму %s", name)
	}
	return path, nil
}
func localEnv() []string {
	env := []string{}
	for _, k := range []string{"HOME", "USER", "USERNAME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "SystemRoot", "WINDIR", "TMP", "TEMP", "TMPDIR", "LANG", "PATH"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}
func addresses() []string {
	addrs, _ := net.InterfaceAddrs()
	var ips []string
	for _, addr := range addrs {
		switch ip := addr.(type) {
		case *net.IPNet:
			ips = append(ips, ip.IP.String())
		case *net.IPAddr:
			ips = append(ips, ip.IP.String())
		}
	}
	out := privateList(ips)
	if len(out) == 0 {
		out = privateList(legacyIPv4())
	}
	return out
}
func privateList(ips []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, ip := range ips {
		if private(ip) && !seen[ip] {
			seen[ip] = true
			out = append(out, ip)
		}
	}
	return out
}
func private(raw string) bool {
	ip, e := netip.ParseAddr(raw)
	return e == nil && ip.Is4() && ip.IsPrivate()
}
func local(raw string) bool {
	if !private(raw) {
		return false
	}
	for _, known := range addresses() {
		if known == raw {
			return true
		}
	}
	// Only accept a manually supplied address if TCP can bind it locally.
	socket, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.ParseIP(raw)})
	if e != nil {
		return false
	}
	socket.Close()
	return true
}

type process struct {
	ID     string
	cancel context.CancelFunc
	done   chan struct{}
}

func (p *process) running() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

var devicePattern = regexp.MustCompile("^[A-Z2-7]{7}(-[A-Z2-7]{7}){7}$")

func identity(bin, dir string) (string, error) {
	if e := ensure(dir); e != nil {
		return "", e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	run := func(action string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, bin, action, "--home", dir)
		cmd.Env = localEnv()
		return cmd.Output()
	}
	if _, e := os.Stat(filepath.Join(dir, "cert.pem")); os.IsNotExist(e) {
		if _, e = run("generate"); e != nil {
			return "", errors.New("Не удалось создать профиль Syncthing")
		}
	}
	b, e := run("device-id")
	id := strings.TrimSpace(string(b))
	if e != nil || !devicePattern.MatchString(id) {
		return "", errors.New("Не удалось проверить ID устройства")
	}
	return id, nil
}
func (s *Studio) link(op string, in request) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("Клиент закрыт")
	}
	if op == "stop" {
		if s.peer != nil {
			s.peer.cancel()
		}
		return reply{}, nil
	}
	bin, e := engine("syncthing")
	if e != nil {
		return nil, e
	}
	dir := filepath.Join(s.config, "sync")
	me, e := identity(bin, dir)
	if e != nil {
		return nil, e
	}
	if op == "identity" {
		return reply{"id": me}, nil
	}
	if s.peer != nil && s.peer.running() {
		return nil, errors.New("Остановите предыдущий обмен")
	}
	if !local(in.IP) || !private(in.PeerIP) || in.PeerIP == in.IP || !devicePattern.MatchString(in.ID) || in.ID == me || !in.Accept {
		return nil, errors.New("Проверьте два разных частных IPv4, ID и подтверждение")
	}
	p, e := startPeer(bin, dir, s.direct(), me, in.ID, in.IP, in.PeerIP, 22033, 22033)
	if e != nil {
		return nil, e
	}
	s.peer = p
	return reply{}, nil
}
func startPeer(bin, dir, root, me, peer, ip, other string, port, otherPort int) (*process, error) {
	var path bytes.Buffer
	xml.EscapeText(&path, []byte(root))
	config := fmt.Sprintf(`<configuration version="52">
 <folder id="mango-direct-33" label="Mango Direct" path="%s" type="sendreceive" rescanIntervalS="60" fsWatcherEnabled="true" fsWatcherDelayS="1" ignorePerms="true">
 <device id="%s"/><device id="%s"/><versioning type="simple"><param key="keep" val="5"/></versioning>
 </folder>
 <device id="%s" name="Mango"/>
 <device id="%s" name="Partner"><address>tcp://%s:%d</address><allowedNetwork>%s/32</allowedNetwork></device>
 <gui enabled="false"/>
 <options>
 <listenAddress>tcp://%s:%d</listenAddress>
 <globalAnnounceEnabled>false</globalAnnounceEnabled><localAnnounceEnabled>false</localAnnounceEnabled>
 <relaysEnabled>false</relaysEnabled><natEnabled>false</natEnabled><urAccepted>-1</urAccepted>
 <autoUpgradeIntervalH>0</autoUpgradeIntervalH><startBrowser>false</startBrowser>
 <crashReportingEnabled>false</crashReportingEnabled>
 </options></configuration>`, path.String(), me, peer, me, peer, other, otherPort, other, ip, port)
	if e := os.WriteFile(filepath.Join(dir, "config.xml"), []byte(config), 0600); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, "serve", "--home", dir, "--no-upgrade", "--no-restart", "--no-browser", "--no-port-probing")
	cmd.Env = append(localEnv(), "STMONITORED=yes", "STNOUPGRADE=1")
	log, e := os.OpenFile(filepath.Join(dir, "last-run.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if e != nil {
		cancel()
		return nil, e
	}
	cmd.Stdout = log
	cmd.Stderr = log
	if e = cmd.Start(); e != nil {
		cancel()
		log.Close()
		return nil, e
	}
	p := &process{peer, cancel, make(chan struct{})}
	go func() { cmd.Wait(); log.Close(); cancel(); close(p.done) }()
	select {
	case <-p.done:
		return nil, errors.New("Syncthing не запустился. Проверьте ID, порт и журнал last-run.log")
	case <-time.After(time.Second):
		return p, nil
	}
}
func (s *Studio) repo() string { return filepath.Join(s.home, "Mango Backups") }

type snapshot struct {
	ID     string `json:"id"`
	Start  string `json:"startTime"`
	Source struct {
		Path string `json:"path"`
	} `json:"source"`
	Stats struct {
		Size  int64 `json:"totalSize"`
		Files int   `json:"fileCount"`
	} `json:"stats"`
}

func (s *Studio) backup(ctx context.Context, root string, in request) (any, error) {
	if len([]rune(in.Password)) < 12 || strings.ContainsRune(in.Password, 0) {
		return nil, errors.New("Пароль должен содержать минимум 12 символов")
	}
	bin, e := engine("kopia")
	if e != nil {
		return nil, e
	}
	// Store no credentials and never reuse a connected config between requests.
	tmp, e := os.MkdirTemp(s.config, "kopia-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(tmp)
	credentials := "--no-use-keyring"
	if runtime.GOOS == "windows" {
		credentials = "--no-use-credential-manager"
	}
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, bin, append([]string{"--config-file", filepath.Join(tmp, "repository.config"), "--log-dir", tmp, credentials, "--no-persist-credentials"}, args...)...)
		cmd.Env = append(localEnv(), "KOPIA_CHECK_FOR_UPDATES=false", "KOPIA_PASSWORD="+in.Password)
		return cmd.Output()
	}
	repo := s.repo()
	if e = ensure(repo); e != nil {
		return nil, e
	}
	mode := "connect"
	if _, e = os.Stat(filepath.Join(repo, "kopia.repository.f")); os.IsNotExist(e) {
		if in.Action != "save" {
			return nil, errors.New("Сначала создайте резервную копию")
		}
		mode = "create"
	}
	if _, e = run("repository", mode, "filesystem", "--path", repo, "--cache-directory", filepath.Join(tmp, "cache")); e != nil {
		return nil, errors.New("Проверьте пароль и доступ к Mango Backups")
	}
	if in.Action == "save" {
		if _, e = run("snapshot", "create", root, "--json"); e != nil {
			return nil, errors.New("Не удалось сделать снимок. Проверьте свободное место")
		}
	}
	raw, e := run("snapshot", "list", "--all", "--json")
	var all []snapshot
	if e != nil || json.Unmarshal(raw, &all) != nil {
		return nil, errors.New("Не удалось прочитать список копий")
	}
	out := []snapshot{}
	ok := false
	for _, x := range all {
		if x.Source.Path != root {
			continue
		}
		out = append(out, x)
		if in.ID != "" && x.ID == in.ID {
			ok = true
		}
	}
	if in.Action == "restore" {
		if !ok {
			return nil, errors.New("Выберите снимок этой папки")
		}
		base := filepath.Join(s.home, "Mango Restored")
		if e := ensure(base); e != nil {
			return nil, e
		}
		dst, e := os.MkdirTemp(base, "copy-")
		if e != nil {
			return nil, e
		}
		dst = filepath.Join(dst, "Files")
		if _, e = run("snapshot", "restore", in.ID, dst, "--no-overwrite-files", "--no-overwrite-symlinks", "--skip-permissions"); e != nil {
			return nil, errors.New("Не удалось восстановить копию. Проверьте диск")
		}
		return reply{"path": dst}, nil
	}
	return reply{"items": out, "repo": repo}, nil
}
