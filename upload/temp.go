package upload

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Temp is the private directory uploaded files wait in until a save claims them (ruling G3-R9).
// Every name in it is made here, "<32 hex>.<ext>" (random, never the client's name): a file
// being received is "<hex>.part", a file claimed by a save in progress "<hex>.<ext>.claim". A
// method given any other name refuses it without touching the disk, and Clean deletes nothing
// else.
type Temp struct{ Dir string }

var (
	partName  = regexp.MustCompile(`^[0-9a-f]{32}\.part$`)
	tempName  = regexp.MustCompile(`^[0-9a-f]{32}\.[a-z0-9]{1,8}$`)
	claimName = regexp.MustCompile(`^[0-9a-f]{32}\.[a-z0-9]{1,8}\.claim$`)
)

// errBadName refuses a name Temp did not make.
var errBadName = errors.New("upload: not a temp file name")

const claimSuffix = ".claim"

// DefaultTempDir is the default Temp directory: brume-uploads-<16 hex derived from secret>
// under os.TempDir, so two apps with different secrets never share one.
func DefaultTempDir(secret []byte) string {
	id, err := hkdf.Key(sha256.New, secret, nil, "brume upload temp dir", 8)
	if err != nil {
		panic(err) // 8 bytes of HKDF-SHA256 cannot fail
	}
	return filepath.Join(os.TempDir(), "brume-uploads-"+hex.EncodeToString(id))
}

func (t Temp) path(name string) string { return filepath.Join(t.Dir, name) }

// Receive writes r to a new "<hex>.part" file (the directory is created 0700, the file 0600)
// and returns its name and size. On error nothing is left behind.
func (t Temp) Receive(r io.Reader) (part string, size int64, err error) {
	if err := os.MkdirAll(t.Dir, 0o700); err != nil {
		return "", 0, err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", 0, err
	}
	part = hex.EncodeToString(b) + ".part"
	f, err := os.OpenFile(t.path(part), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", 0, err
	}
	size, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(t.path(part))
		return "", 0, err
	}
	return part, size, nil
}

// OpenPart opens a received file to sniff it.
func (t Temp) OpenPart(part string) (*os.File, error) {
	if !partName.MatchString(part) {
		return nil, errBadName
	}
	return os.Open(t.path(part))
}

// Commit renames a received file to "<hex>.<ext>" and returns that name.
func (t Temp) Commit(part, ext string) (string, error) {
	if !partName.MatchString(part) {
		return "", errBadName
	}
	name := part[:32] + "." + ext
	if !tempName.MatchString(name) {
		return "", errBadName
	}
	if err := os.Rename(t.path(part), t.path(name)); err != nil {
		return "", err
	}
	return name, nil
}

// Discard removes a received file (by its part or committed name); a missing file is fine.
func (t Temp) Discard(name string) error {
	if !partName.MatchString(name) && !tempName.MatchString(name) {
		return errBadName
	}
	if err := os.Remove(t.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Exists reports a committed, unclaimed temp file name.
func (t Temp) Exists(name string) bool {
	if !tempName.MatchString(name) {
		return false
	}
	fi, err := os.Lstat(t.path(name))
	return err == nil && fi.Mode().IsRegular()
}

// Open opens a committed, unclaimed temp file (the preview).
func (t Temp) Open(name string) (*os.File, error) {
	if !tempName.MatchString(name) {
		return nil, errBadName
	}
	return os.Open(t.path(name))
}

// Claim takes the temp file name for one save: an atomic rename to "<name>.claim". Of several
// concurrent claims exactly one succeeds; the others (and any claim of a file already claimed
// or gone) get an error.
func (t Temp) Claim(name string) error {
	if !tempName.MatchString(name) {
		return errBadName
	}
	return os.Rename(t.path(name), t.path(name+claimSuffix))
}

// Release undoes Claim (the save rolled back), so the same token works again.
func (t Temp) Release(name string) error {
	if !tempName.MatchString(name) {
		return errBadName
	}
	return os.Rename(t.path(name+claimSuffix), t.path(name))
}

// OpenClaimed opens a claimed file to copy it to the Storage.
func (t Temp) OpenClaimed(name string) (*os.File, error) {
	if !tempName.MatchString(name) {
		return nil, errBadName
	}
	return os.Open(t.path(name + claimSuffix))
}

// RemoveClaimed deletes a claimed file (the save committed); a missing file is fine.
func (t Temp) RemoveClaimed(name string) error {
	if !tempName.MatchString(name) {
		return errBadName
	}
	if err := os.Remove(t.path(name + claimSuffix)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Clean deletes the files of Dir whose names Temp makes (received, committed or claimed) and
// that were last modified ttl or more before now: their tokens, which expire ttl after the
// upload, can no longer be used. Other files are never touched. A missing Dir is not an error.
func (t Temp) Clean(now time.Time, ttl time.Duration) error {
	entries, err := os.ReadDir(t.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !(partName.MatchString(name) || tempName.MatchString(name) || claimName.MatchString(name)) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		if now.Sub(info.ModTime()) < ttl {
			continue
		}
		if err := os.Remove(t.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Retain keeps an unclaimed draft attachment until expires under the ordinary TTL sweeper.
func (t Temp) Retain(name string, expires time.Time, ttl time.Duration) error {
	if !t.Exists(name) {
		return fs.ErrNotExist
	}
	stamp := expires.Add(-ttl)
	info, err := os.Lstat(t.path(name))
	if err != nil {
		return err
	}
	if stamp.After(info.ModTime()) {
		return os.Chtimes(t.path(name), stamp, stamp)
	}
	return nil
}
