package upload

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
)

// Digest reads from the start without moving the file offset.
func Digest(f *os.File, size int64) (string, error) {
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return "", ErrInvalidToken
	}
	h := sha256.New()
	if _, err := io.CopyN(h, io.NewSectionReader(f, 0, size), size); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (c Claims) Matches(f *os.File) bool {
	d, err := Digest(f, c.Size)
	return err == nil && c.Digest != "" && d == c.Digest
}
