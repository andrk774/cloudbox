//go:build windows

package syncclient

import (
	"os"
	"syscall"
)

// Check the native attribute too. A junction may not report ModeSymlink.
func redirected(fi os.FileInfo) bool {
	attr, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return fi.Mode()&os.ModeSymlink != 0 || ok && attr.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
