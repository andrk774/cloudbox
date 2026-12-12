// Package mangodocs integrates a third-party office engine with CloudBox's
// existing identity, permissions and immutable file versions.
package mangodocs

import (
	"context"
	"github.com/andrk774/cloudbox/internal/files"
	"github.com/andrk774/cloudbox/internal/storage"
	"io"
	"net/http"
	"time"
)

type DocumentEngineAdapter interface {
	Sign(map[string]any) (string, error)
	VerifyCallback(*http.Request, []byte) (map[string]any, error)
	VerifyDownload(*http.Request, string) error
	Command(context.Context, string, string, string) error
	FetchResult(context.Context, string, string) (io.ReadCloser, error)
	Healthy(context.Context) bool
}
type StorageAdapter interface {
	Access(context.Context, int64, string) (*files.Perm, *files.Node, error)
	Open(context.Context, int64, string, string) (storage.Blob, *files.Node, error)
	WriteByID(context.Context, int64, string, io.Reader, files.WriteOpts) (*files.Node, error)
	WriteOpt(context.Context, int64, *string, string, io.Reader, files.WriteOpts) (*files.Node, error)
	Lookup(context.Context, int64, *string, string) (*files.Node, error)
	Versions(context.Context, int64, string) ([]files.Version, error)
	LockFor(context.Context, string, string, string, time.Duration) (string, error)
	Unlock(context.Context, string, string) (string, error)
}
type Identity struct {
	ID   int64
	Name string
	// Hash of the authenticated login session, never a reusable login token.
	SessionHash string
}
type IdentityAdapter func(*http.Request) (Identity, bool)
