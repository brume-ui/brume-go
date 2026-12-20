// Package upload holds what Brume's image and file fields need around a file: where finished
// files are stored (Storage, Local), the private temp directory a file waits in between its
// upload and the form's save (Temp), the encrypted single-use token that names it (Tokens), and
// content sniffing (Sniff).
//
// The upload protocol itself (the endpoint, the claim on save, cleanup) is served by
// brume.Admin; hosts only choose a Storage.
package upload

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"
)

// Storage keeps the files of saved records. Paths are relative, slash-separated and made by
// Brume: "<directory>/<uuid>.<ext>". Put must not overwrite an existing file. Delete of a missing
// file is not an error. URL is the address the browser loads the file from (Brume puts it in
// the edit form's values); the host serves it.
type Storage interface {
	Put(ctx context.Context, path string, r io.Reader) error
	Delete(ctx context.Context, path string) error
	URL(path string) string
}

// PrivateStorage supports authenticated reads. Brume uses its own protected
// route instead of the backend URL. Open returns a stream the caller must close.
type PrivateStorage interface {
	Storage
	Open(context.Context, string) (io.ReadCloser, error)
}

// ErrUnsafePath is the error for a path SafePath refuses.
var ErrUnsafePath = errors.New("upload: unsafe path")

// SafePath reports a relative storage path: non-empty, no leading slash, no backslash, no
// control character, and no empty, "." or ".." segment (UploadArchiver::isSafePath).
func SafePath(p string) bool {
	if p == "" || strings.ContainsRune(p, '\\') {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// rasterTypes are the image types a temp file may be previewed as.
var rasterTypes = []string{"image/jpeg", "image/png", "image/webp", "image/gif"}

// Raster reports a raster image type: JPEG, PNG, WebP or GIF. Only these get a preview.
func Raster(mime string) bool {
	for _, t := range rasterTypes {
		if mime == t {
			return true
		}
	}
	return false
}

// Uploads is everything the upload flow needs, as brume.Admin wires it from its Config.
//
// Plumbing used by brume.Admin and package form; hosts configure uploads through brume.Config.
// These may change before v0.2.
type Uploads struct {
	Verify  bool    // require token-bound contents before using a private temp file
	Storage Storage // nil: upload fields cannot be used
	Temp    Temp
	Tokens  *Tokens
	TTL     time.Duration // how long an uploaded file waits for its form's save
	Logger  *slog.Logger
	Now     func() time.Time // nil: time.Now
}

// Clock is u's current time.
func (u *Uploads) Clock() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now()
}

// DeleteStored deletes stored files, logging (never returning) the errors: it runs after a
// commit, when the request can no longer fail (StoredUploadCleanup::deleteFiles).
func (u *Uploads) DeleteStored(ctx context.Context, paths []string) {
	for _, p := range paths {
		if err := u.Storage.Delete(ctx, p); err != nil && u.Logger != nil {
			u.Logger.Error("brume: delete stored upload", "err", err, "path", p)
		}
	}
}
