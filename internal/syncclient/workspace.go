package syncclient

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Never mix files from two authorities or accounts. Only these export spaces
// are synchronised. Working trees, credentials, models and system folders stay outside.
func ProjectRoot(parent, server, user string) (string, error) {
	if err := validateOrigin(server); err != nil {
		return "", err
	}
	if parent == "" || user == "" {
		return "", fmt.Errorf("укажите папку и профиль Mango ID")
	}
	id := sha256.Sum256([]byte(strings.TrimRight(server, "/") + "\x00" + user))
	abs, err := filepath.Abs(ExpandHome(parent))
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(abs, 0700); err != nil {
		return "", err
	}
	if fi, e := os.Lstat(abs); e != nil || !fi.IsDir() || redirected(fi) {
		return "", fmt.Errorf("требуется обычная папка: %s", abs)
	}
	root := filepath.Join(abs, fmt.Sprintf("Mango-%x", id[:10]))
	for _, sub := range []string{"", "Shared", "Web-Agent", "Forma", "Robotics-Lab", "Mobile-Bridge", "Control-Deck", "Artex", "Mango-IDE", "Mango-Code", "Steel-Warden", "SocialNet", "Messenger", "Docs", "Memory", "Devices", "Browser", "Live", "Skills", "PC", "Desktop"} {
		dir := filepath.Join(root, sub)
		if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() || redirected(fi) {
			return "", fmt.Errorf("требуется обычная папка: %s", dir)
		}
	}
	return root, nil
}
