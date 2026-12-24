package studio

import (
	"strings"
	"syscall"
	"unsafe"
)

// Some Windows network providers return an empty GetAdaptersAddresses
// result while exposing IPv4 bindings via the older GetAdaptersInfo API.
func legacyIPv4() []string {
	var size uint32
	if syscall.GetAdaptersInfo(nil, &size) != syscall.ERROR_BUFFER_OVERFLOW || size == 0 || size > 8<<20 {
		return nil
	}
	stride := uint32(unsafe.Sizeof(syscall.IpAdapterInfo{}))
	rows := make([]syscall.IpAdapterInfo, (size+stride-1)/stride)
	if syscall.GetAdaptersInfo(&rows[0], &size) != nil {
		return nil
	}
	var out []string
	for a := &rows[0]; a != nil; a = a.Next {
		for p := &a.IpAddressList; p != nil; p = p.Next {
			out = append(out, strings.TrimRight(string(p.IpAddress.String[:]), "\x00"))
		}
	}
	return out
}
