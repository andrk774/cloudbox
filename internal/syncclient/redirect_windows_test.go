//go:build windows

package syncclient

import (
	"os"
	"syscall"
	"testing"
)

type reparseInfo struct{ os.FileInfo }

func (reparseInfo) Sys() any {
	return &syscall.Win32FileAttributeData{FileAttributes: syscall.FILE_ATTRIBUTE_DIRECTORY | syscall.FILE_ATTRIBUTE_REPARSE_POINT}
}
func TestReparseFlag(t *testing.T) {
	fi, e := os.Lstat(t.TempDir())
	if e != nil || !redirected(reparseInfo{fi}) {
		t.Fatal("reparse flag was missed", e)
	}
}
