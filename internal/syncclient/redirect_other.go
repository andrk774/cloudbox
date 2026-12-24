//go:build !windows

package syncclient

import "os"

func redirected(fi os.FileInfo) bool { return fi.Mode()&os.ModeSymlink != 0 }
