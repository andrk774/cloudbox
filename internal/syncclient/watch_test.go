package syncclient

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchTree(t *testing.T) {
	d := t.TempDir()
	events := make(chan bool, 8)
	go Watch(t.Context(), d, func() { events <- true }, func(e error) { t.Error(e) })
	time.Sleep(150 * time.Millisecond)
	os.WriteFile(filepath.Join(d, tmpPrefix+"a"), nil, 0600)
	select {
	case <-events:
		t.Fatal("ignored event")
	case <-time.After(750 * time.Millisecond):
	}
	sub := filepath.Join(d, "data")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-events:
		case <-time.After(3 * time.Second):
			t.Fatal("missing event", i)
		}
		if i == 0 {
			if err := os.WriteFile(filepath.Join(sub, "a"), []byte("a"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
