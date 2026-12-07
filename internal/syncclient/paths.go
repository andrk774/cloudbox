package syncclient

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
)

// Remote names are untrusted, including when connected to a self-hosted server.
// Check the whole response before reconciliation can write or delete anything.
// Use portable rules because a tree can move between Windows, Linux and macOS.
func validateRemotePath(p string) error {
	if p == "" || path.IsAbs(p) || path.Clean(p) != p || strings.ContainsAny(p, `\:`) {
		return errors.New("небезопасный путь")
	}
	for _, part := range strings.Split(p, "/") {
		if part == "." || part == ".." || skipName(part) || skipName(strings.ToLower(part)) || strings.TrimRight(part, " .") != part {
			return errors.New("служебное или недопустимое имя")
		}
		for _, r := range part {
			if unicode.IsControl(r) || strings.ContainsRune(`<>"|?*`, r) {
				return errors.New("недопустимый символ имени")
			}
		}
		base := strings.ToUpper(strings.SplitN(part, ".", 2)[0])
		if base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" || base == "CLOCK$" || base == "CONIN$" || base == "CONOUT$" || (len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '1' && base[3] <= '9') {
			return errors.New("зарезервированное имя устройства")
		}
	}
	return nil
}

func rejectSymlinkPath(root, p string) error {
	current := root
	for _, part := range strings.Split(p, "/") {
		current = filepath.Join(current, part)
		st, err := os.Lstat(current)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("символическая ссылка в пути синхронизации: %s", p)
		}
	}
	return nil
}
