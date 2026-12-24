package syncclient

import (
	"context"
	"github.com/fsnotify/fsnotify"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Watch supplements the full periodic pass. It never follows symlinks.
// Collapse bursts and watch new subtrees after moves or directory creation.
func Watch(ctx context.Context, root string, changed func(), warn func(error)) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		warn(err)
		return
	}
	defer w.Close()
	add := func(path string) {
		_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, e error) error {
			if ctx.Err() != nil {
				return fs.SkipAll
			}
			if e != nil || !d.IsDir() {
				return nil
			}
			if p != root && skipName(d.Name()) {
				return fs.SkipDir
			}
			if e = w.Add(p); e != nil {
				warn(e)
				return fs.SkipDir
			}
			return nil
		})
	}
	add(root)
	var after <-chan time.Time
	var pulse *time.Timer
	defer func() {
		if pulse != nil {
			pulse.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-after:
			after = nil
			changed()
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			warn(err)
			add(root)
			changed()
		case evt, ok := <-w.Events:
			if !ok {
				return
			}
			if skipName(filepath.Base(evt.Name)) || evt.Op == fsnotify.Chmod {
				continue
			}
			if evt.Has(fsnotify.Create) {
				if f, e := os.Lstat(evt.Name); e == nil && f.IsDir() {
					add(evt.Name)
				}
			}
			if after == nil {
				pulse = time.NewTimer(600 * time.Millisecond)
				after = pulse.C
			}
		}
	}
}
