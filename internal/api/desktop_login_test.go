package api

import (
	"strings"
	"testing"
)

func TestDesktopReturn(t *testing.T) {
	s := strings.Repeat("v", 43)
	got, state := deviceReturn("desktop.49152." + s)
	if got != "http://127.0.0.1:49152/mango/callback" || state != s {
		t.Fatal(got)
	}
	for _, invalid := range []string{"desktop.80.", "desktop.99999.", "desktop.48000@server.", "desktop.01.", "desktop.8000/other.", "other.44000."} {
		if u, _ := deviceReturn(invalid + s); u != "" {
			t.Fatal(u)
		}
	}
}
