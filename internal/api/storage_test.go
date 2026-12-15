package api

import (
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
)

func TestDataVolume(t *testing.T) {
	stats, ok := diskUsage(100, 27, 20, 4096)
	if !ok || stats != (diskStats{409600, 73 * 4096, 20 * 4096, 7 * 4096}) {
		t.Fatal(stats)
	}
	for _, input := range [][4]uint64{{0, 0, 0, 4096}, {10, 11, 2, 1}, {10, 1, 2, 1}, {12, 2, 2, 0}, {^uint64(0), 1, 1, 4096}} {
		if _, valid := diskUsage(input[0], input[1], input[2], input[3]); valid {
			t.Fatal(input)
		}
	}
	s := new(Server)
	s.Cfg.DataDir = t.TempDir()
	for _, code := range []int{200, 503} {
		if code == 503 {
			s.Cfg.DataDir += "/missing"
		} else if runtime.GOOS != "linux" {
			continue
		}
		w := httptest.NewRecorder()
		s.storageStatus(w, httptest.NewRequest("GET", "/api/admin/storage", nil))
		if w.Code != code || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), s.Cfg.DataDir) {
			t.Fatal(w.Code, w.Body)
		}
	}
}
