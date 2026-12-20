package brume

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/brume-ui/brume-go/upload"
)

// Only a failed deletion of a known object can enqueue a retry. Never infer
// unreferenced objects from age: another node may be committing a save.
func (p protectedObjects) Delete(ctx context.Context, key string) error {
	if !upload.SafePath(key) {
		return upload.ErrUnsafePath
	}
	if err := p.PrivateStorage.Delete(ctx, key); err != nil {
		return errors.Join(err, p.enqueue(key))
	}
	return nil
}
func (p protectedObjects) marker(key string) string {
	h := hmac.New(sha256.New, p.secret)
	h.Write([]byte("brume private delete\x00" + key))
	return fmt.Sprintf("%x.retry", h.Sum(nil))
}
func (p protectedObjects) enqueue(key string) error {
	f, err := os.CreateTemp(p.queue, "pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(key); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(p.queue, p.marker(key)))
}
func (p protectedObjects) retry(ctx context.Context) error {
	entries, err := os.ReadDir(p.queue)
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return errors.Join(err, errors.Join(failures...))
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".retry") {
			continue
		}
		path := filepath.Join(p.queue, entry.Name())
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil && (!upload.SafePath(string(data)) || entry.Name() != p.marker(string(data))) {
			err = errors.New("brume: invalid private deletion marker")
		}
		if err == nil {
			err = p.PrivateStorage.Delete(ctx, string(data))
		}
		if err == nil {
			err = os.Remove(path)
			if errors.Is(err, fs.ErrNotExist) {
				err = nil
			}
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
