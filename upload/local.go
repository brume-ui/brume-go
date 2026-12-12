package upload

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"strings"
)

// Local stores files under the directory Dir and answers their URLs under BaseURL ("/storage",
// "https://cdn.example/storage"). The host serves Dir at BaseURL; Brume never serves it.
//
// Every path is checked with SafePath and opened through os.Root, so neither a crafted path nor
// a symlink inside Dir can reach a file outside it. Dir is created on the first Put.
type Local struct {
	Dir     string
	BaseURL string
}

var _ Storage = Local{}

// Put writes r to path, creating the directories on the way; it fails when the file exists.
func (l Local) Put(ctx context.Context, path string, r io.Reader) (err error) {
	if !SafePath(path) {
		return ErrUnsafePath
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(l.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	segs := strings.Split(path, "/")
	for i := 1; i < len(segs); i++ {
		if err := root.Mkdir(strings.Join(segs[:i], "/"), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = root.Remove(path)
		}
	}()
	_, err = io.Copy(f, r)
	return err
}

// Delete removes path; a missing file is not an error.
func (l Local) Delete(_ context.Context, path string) error {
	if !SafePath(path) {
		return ErrUnsafePath
	}
	root, err := os.OpenRoot(l.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// URL is BaseURL and path, each path segment escaped.
func (l Local) URL(path string) string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.TrimRight(l.BaseURL, "/") + "/" + strings.Join(segs, "/")
}
