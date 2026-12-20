package brume

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/upload"
)

// PrivateUploads uses a shared, trusted POSIX directory outside the web root.
// Every replica must use the same directory, prefix, secret, TTL and policies.
type PrivateUploads struct {
	Dir string
	// Objects is an optional independent backend for committed files.
	// The default stores them under Dir/files.
	Objects upload.PrivateStorage
	// CanDownload receives an authenticated user and a relative object key.
	// Check current record ownership and permissions on every call.
	CanDownload func(context.Context, auth.User, string) bool
	// Validate optionally scans the sniffed MIME type and bytes before acceptance.
	// Any error rejects the file without exposing scanner diagnostics to clients.
	Validate func(context.Context, string, io.Reader) error
}

type protectedObjects struct {
	upload.PrivateStorage
	base, queue string
	secret      []byte
}

func (p protectedObjects) URL(path string) string { return upload.Local{BaseURL: p.base}.URL(path) }

const privateFiles = "/_brume/files/"

func (p PrivateUploads) configure(cfg *Config, prefix string) error {
	if !filepath.IsAbs(p.Dir) || p.CanDownload == nil || cfg.Storage != nil || cfg.UploadTemp != "" {
		return errors.New("brume: PrivateUploads needs an absolute directory, download policy and no Storage or UploadTemp override")
	}
	files := filepath.Join(p.Dir, "files")
	cfg.UploadTemp = filepath.Join(p.Dir, "upload-temp")
	queue := filepath.Join(p.Dir, "delete-retry")
	dirs := []string{p.Dir, cfg.UploadTemp, queue}
	if p.Objects == nil {
		p.Objects = upload.Local{Dir: files}
		dirs = append(dirs, files)
	}
	cfg.Storage = protectedObjects{PrivateStorage: p.Objects, base: prefix + strings.TrimSuffix(privateFiles, "/"), queue: queue, secret: cfg.Secret}
	for _, path := range dirs {
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode().Perm()&0007 != 0 {
			return errors.New("brume: private upload directories cannot be symlinks or world-accessible")
		}
	}
	cfg.PrivateUploads = &p
	return nil
}

func (a *Admin) privateHandler() http.Handler {
	p := a.cfg.PrivateUploads
	return a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		path := strings.TrimPrefix(r.URL.Path, a.prefix+privateFiles)
		if !upload.SafePath(path) {
			http.NotFound(w, r)
			return
		}
		if !p.CanDownload(r.Context(), u, path) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		f, err := p.Objects.Open(r.Context(), path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if seekable, ok := f.(io.ReadSeeker); ok {
			http.ServeContent(w, r, filepath.Base(path), time.Time{}, seekable)
			return
		}
		if _, err := io.Copy(w, f); err != nil {
			panic(http.ErrAbortHandler)
		}
	}))
}
