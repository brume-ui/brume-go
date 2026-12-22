package brume

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/internal/phpval"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

const draftLifetime = 30 * 24 * time.Hour
const draftSuffix = ".draft.json"

// Coordinate atomic file replacement and expiry in a single process.
var draftFiles sync.Mutex

// CleanDrafts removes only expired files matching Brume's draft naming scheme.
func (a *Admin) CleanDrafts(ctx context.Context) error {
	if store := a.cfg.DraftStore; store != nil {
		return store.Prune(ctx, time.Now())
	}
	dir := a.cfg.DraftDir
	if dir == "" {
		return nil
	}
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-draftLifetime)
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		key, ok := strings.CutSuffix(file.Name(), draftSuffix)
		if !ok || len(key) != 64 {
			continue
		}
		if _, err := hex.DecodeString(key); err != nil {
			continue
		}
		if err := expireDraft(filepath.Join(dir, file.Name()), cutoff); err != nil {
			return err
		}
	}
	return nil
}

func expireDraft(path string, cutoff time.Time) error {
	draftFiles.Lock()
	defer draftFiles.Unlock()
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode().IsRegular() && info.ModTime().Before(cutoff) {
		return removeDraft(path)
	}
	return nil
}

type savedDraft struct {
	Step    string         `json:"step"`
	Values  map[string]any `json:"values"`
	SavedAt time.Time      `json:"savedAt"`
	Version string         `json:"version"`
}

func digest(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

// storesDrafts reports whether a draft of r's user has somewhere to go: a DraftDir or
// DraftStore, and a user ID to scope it to. Where it has not, a form declared with f.Steps()
// is served as f.Steps(false): its steps work, and its draft endpoints are a 404. The missing
// configuration is logged once.
func (a *Admin) storesDrafts(r *http.Request) bool {
	if a.cfg.DraftDir == "" && a.cfg.DraftStore == nil {
		a.draftsOff.Do(func() {
			a.logger.Warn("brume: f.Steps() saves no drafts: set Config.DraftDir or Config.DraftStore, or declare f.Steps(false)")
		})
		return false
	}
	u := a.state(r).user
	return u != nil && auth.Subject(u) != ""
}

func (a *Admin) draftPath(r *http.Request, rt *route, id string) (string, error) {
	if !a.storesDrafts(r) {
		return "", errors.New("brume: drafts need a private DraftDir and a user ID")
	}
	key, err := digest([]string{a.prefix, rt.uri, id, auth.Subject(a.state(r).user)})
	if a.cfg.DraftStore != nil {
		return key, err
	}
	return filepath.Join(a.cfg.DraftDir, key+draftSuffix), err
}
func (a *Admin) deleteDraft(ctx context.Context, path string) error {
	if store := a.cfg.DraftStore; store != nil {
		return store.Delete(ctx, path)
	}
	return removeDraft(path)
}
func (a *Admin) putDraft(ctx context.Context, path string, draft savedDraft) error {
	if store := a.cfg.DraftStore; store != nil {
		data, err := json.Marshal(draft)
		if err != nil {
			return err
		}
		if len(data) > 1<<20 {
			return bpage.Invalid("values", "Draft exceeds 1 MiB.")
		}
		return store.Put(ctx, path, data, draft.SavedAt.Add(draftLifetime))
	}
	return saveDraft(path, draft)
}
func removeDraft(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (a *Admin) loadDraft(r *http.Request, rt *route, id string, f *form.Form) (any, error) {
	path, err := a.draftPath(r, rt, id)
	if err != nil {
		return nil, err
	}
	var data []byte
	if store := a.cfg.DraftStore; store != nil {
		data, err = store.Read(r.Context(), path)
		if data == nil && err == nil {
			return nil, nil
		}
	} else {
		data, err = os.ReadFile(path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var draft savedDraft
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&draft); err != nil {
		return nil, err
	}
	if time.Since(draft.SavedAt) > draftLifetime {
		return nil, nil
	}
	values, uploads, err := f.DraftWithUploads(draft.Step, draft.Values, a.formEnv(r, rt, nil, id), time.Time{}, func(token string) string { return a.url(previewPath + token) })
	if err != nil {
		return nil, nil
	}
	version, err := digest(f.Record())
	if err != nil {
		return nil, err
	}
	return map[string]any{"step": draft.Step, "savedAt": draft.SavedAt, "values": values, "uploads": uploads, "recordChangedSince": id != "" && version != draft.Version}, nil
}
func saveDraft(path string, draft savedDraft) error {
	b, err := json.Marshal(draft)
	if err != nil {
		return err
	}
	if len(b) > 1<<20 {
		return bpage.Invalid("values", "Draft exceeds 1 MiB.")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".draft-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(b)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	draftFiles.Lock()
	defer draftFiles.Unlock()
	return os.Rename(file.Name(), path)
}

func (a *Admin) serveStep(w http.ResponseWriter, r *http.Request, rt *route, src source.DataSource, id string, rec source.Record, draft bool) {
	f, err := a.buildForm(r, rt, rec)
	if err != nil {
		a.answerSaveError(w, r, err)
		return
	}
	var path string
	if draft {
		if !f.HasDrafts() {
			a.resourceNotFound(w, r)
			return
		}
		path, err = a.draftPath(r, rt, id)
		if err != nil {
			a.answerSaveError(w, r, err)
			return
		}
		if r.Method == http.MethodDelete {
			if err := a.deleteDraft(r.Context(), path); err != nil {
				a.answerSaveError(w, r, err)
				return
			}
			w.WriteHeader(204)
			return
		}
	}
	body, large := phpval.ReadJSONBody(r)
	if large {
		writeJSONError(w, http.StatusRequestEntityTooLarge, http.StatusText(http.StatusRequestEntityTooLarge))
		return
	}
	step, _ := body["step"].(string)
	values, ok := body["values"].(map[string]any)
	if !ok {
		bpage.Invalid("values", "Values must be an object.").Write(w)
		return
	}
	if !draft {
		if err := f.ValidateStep(r.Context(), a.formEnv(r, rt, src, id), step, values); err != nil {
			a.answerSaveError(w, r, err)
			return
		}
		w.WriteHeader(204)
		return
	}
	now := time.Now().UTC()
	filtered, _, err := f.DraftWithUploads(step, values, a.formEnv(r, rt, src, id), now.Add(draftLifetime), nil)
	if err != nil {
		a.answerSaveError(w, r, err)
		return
	}
	version, err := digest(rec)
	if err != nil {
		a.answerSaveError(w, r, err)
		return
	}
	if err := a.putDraft(r.Context(), path, savedDraft{step, filtered, now, version}); err != nil {
		a.answerSaveError(w, r, err)
		return
	}
	writeJSONValue(w, 200, map[string]any{"savedAt": now})
}
