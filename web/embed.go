// Package web встраивает статический веб-интерфейс в бинарник.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static compat
var content embed.FS

func FS() fs.FS {
	sub, err := fs.Sub(content, "static")
	if err != nil {
		panic(err)
	}
	return sub
}

// SharingFS provides the combined UI for the existing production shell only.
// The standalone editor keeps using FS without these host-specific dependencies.
func SharingFS() fs.FS {
	sub, err := fs.Sub(content, "compat")
	if err != nil {
		panic(err)
	}
	return sub
}
