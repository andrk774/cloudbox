//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// Headless and embedded shells may not provide the Explorer notification area.
func trayAvailable() bool {
	user32 := syscall.NewLazyDLL("user32.dll")
	find := user32.NewProc("FindWindowW")
	if find.Find() != nil {
		return false
	}
	name, _ := syscall.UTF16PtrFromString("Shell_TrayWnd")
	win, _, _ := find.Call(uintptr(unsafe.Pointer(name)), 0)
	return win != 0
}
