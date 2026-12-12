package form

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/txhook"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/upload"
)

// archived is an upload field's value once Archive has stored its files: what Fill writes (a
// path or nil for a single field, a JSON array string of paths for a multiple one). Fill writes
// no other upload value, so nothing the client sent reaches a column unchecked.
type archived struct{ value any }

// errNoStorage is a form with upload fields on an Admin without Config.Storage.
var errNoStorage = errors.New("brume: upload fields need Config.Storage")

// UploadSlot is a declared upload field as the upload endpoint judges a file for it.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
type UploadSlot struct {
	Path     string   // the field's path, also its template (no repeaters in this version)
	Accept   []string // accepted sniffed types; empty = any safe type
	MaxSize  int64    // bytes
	Editable bool     // not read-only, disabled or locked for the form's record
}

// UploadSlot is the upload field declared at path, if any. Editable says whether it takes a
// file for the form's record; showWhen is not judged here, as in brume-laravel.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) UploadSlot(path string) (UploadSlot, bool) {
	r := f.root()
	for _, fld := range r.fields {
		if fld.typ == "upload" && fld.path() == path {
			accept, _ := fld.schema.get("accept")
			return UploadSlot{Path: path, Accept: slices.Clone(accept.([]string)), MaxSize: fld.maxSize(), Editable: fld.isEditable(r.record)}, true
		}
	}
	return UploadSlot{}, false
}

// MaxUploadSize is the largest maxSize of the form's upload fields in bytes, 0 without any.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) MaxUploadSize() int64 {
	var n int64
	for _, fld := range f.root().fields {
		if fld.typ == "upload" {
			n = max(n, fld.maxSize())
		}
	}
	return n
}

func (fld *Field) maxSize() int64 {
	n, _ := fld.schema.get("maxSize")
	return int64(n.(int))
}

// StoredFiles is every stored file path of rec in the form's upload fields, editable or not:
// what deleting rec leaves behind. Paths that are not safe relative paths are skipped.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) StoredFiles(rec source.Record) []string {
	var out []string
	for _, fld := range f.root().fields {
		if fld.typ == "upload" {
			out = append(out, fld.storedPaths(rec)...)
		}
	}
	return out
}

// storedPaths are the safe paths stored in rec for the field: a path string (single), or a list
// (multiple) as a JSON array string, []any or []string; an item is a path or an object with a
// "path" (Upload::archivedValue).
func (fld *Field) storedPaths(rec source.Record) []string {
	if rec == nil {
		return nil
	}
	v := dataGet(rec, fld.columnName())
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	var items []any
	switch {
	case !fld.multiple():
		items = []any{v}
	default:
		switch x := v.(type) {
		case string:
			_ = json.Unmarshal([]byte(x), &items)
		case []any:
			items = x
		case []string:
			for _, s := range x {
				items = append(items, s)
			}
		}
	}
	var out []string
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			item = m["path"]
		}
		if p, ok := item.(string); ok && upload.SafePath(p) {
			out = append(out, p)
		}
	}
	return out
}

// uploadValue is the field's value on the edit form: {path, url} for each stored file, single
// or a list (Upload::archivedValue). A file whose URL is not a safe link (a scheme other than
// http, https, mailto or tel) is left out. name and size are never sent: they are not stored.
func (fld *Field) uploadValue(rec source.Record, env Env) (any, error) {
	paths := fld.storedPaths(rec)
	if len(paths) > 0 && (env.Uploads == nil || env.Uploads.Storage == nil) {
		return nil, errNoStorage
	}
	items := []any{}
	for _, p := range paths {
		if u := env.Uploads.Storage.URL(p); safeHref(u) {
			items = append(items, map[string]any{"path": p, "url": u})
		}
	}
	if fld.multiple() {
		return items, nil
	}
	if len(items) == 0 {
		return nil, nil
	}
	return items[0], nil
}

// safeHref reports a link the client may load: relative, or http, https, mailto or tel (Href::safe).
func safeHref(s string) bool {
	u, err := url.Parse(s)
	if err != nil || strings.ContainsAny(s, "\x00\r\n\t") {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "", "http", "https", "mailto", "tel":
		return true
	}
	return false
}

// archivePlan is what Archive does for one field: the new value's items and the stored files
// the value no longer keeps.
type archivePlan struct {
	fld     *Field
	items   []archiveItem
	deleted []string
}

// archiveItem is one file of the new value: a kept stored path, or a claimed token's temp file
// and the path it is stored at.
type archiveItem struct {
	key   string // the value path errors are reported at
	final string
	temp  string // "" for a kept path
}

// Archive stores the files of the upload values in clean (Validate's result) and replaces each
// value with what Fill writes (brume-laravel's UploadArchiver). It runs inside the save's
// transaction, after the last Validate, and registers its clean-up with the transaction
// (internal/txhook): after the commit the claimed temp files and the stored files the record no
// longer keeps are deleted; after a rollback the newly stored files are deleted and the temp
// files are released, so the same tokens work again.
//
// Each value is checked before any file moves. A new file is {"token"}: the token must open
// (Tokens), be unused elsewhere in this submit, and name this user, env.FormID, the field's path
// and the record (env.RecordKey; a create token only on create), and its temp file must exist.
// A kept file is {"path", ...} with a path byte-equal to one stored in the record; url, name
// and size are ignored. A multiple value must be a list of at most MaxFiles items. Any refusal
// is a 422 with brume's form.foreign_upload text at the value's key ("cover", "files.2"). A
// token whose temp file another save claims first is refused the same way.
//
// Fields that are absent from clean, not editable, or inactive (Validate dropped them) keep
// their stored files. An error that is not a *page.ValidationError (no Storage, an unsafe
// Directory, a storage failure) is a 500.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) Archive(ctx context.Context, env Env, clean map[string]any) error {
	r := f.root()
	var plans []archivePlan
	used := map[string]bool{}
	for _, fld := range r.fields {
		if fld.typ != "upload" || !fld.isEditable(r.record) {
			continue
		}
		input, ok := lookup(clean, fld.path())
		if !ok {
			continue
		}
		plan, err := fld.archivePlan(env, r.record, input, used)
		if err != nil {
			return err
		}
		plans = append(plans, plan)
	}
	if len(plans) == 0 {
		return nil
	}
	u := env.Uploads

	// Claim every token's temp file; a claim lost to another save refuses this one.
	var claimed []string
	release := func() {
		for _, name := range claimed {
			if err := u.Temp.Release(name); err != nil && u.Logger != nil {
				u.Logger.Error("brume: release temp upload", "err", err)
			}
		}
	}
	for _, p := range plans {
		for _, it := range p.items {
			if it.temp == "" {
				continue
			}
			if err := u.Temp.Claim(it.temp); err != nil {
				release()
				return foreignUpload(env, it.key)
			}
			claimed = append(claimed, it.temp)
		}
	}
	var written, removed []string
	txhook.OnRollback(ctx, func() {
		u.DeleteStored(context.WithoutCancel(ctx), written)
		release()
	})
	txhook.AfterCommit(ctx, func() {
		for _, name := range claimed {
			if err := u.Temp.RemoveClaimed(name); err != nil && u.Logger != nil {
				u.Logger.Error("brume: remove temp upload", "err", err)
			}
		}
		u.DeleteStored(context.WithoutCancel(ctx), removed)
	})

	for _, p := range plans {
		var paths []string
		for _, it := range p.items {
			if it.temp != "" {
				if err := store(ctx, u, it.temp, it.final); err != nil {
					return err
				}
				written = append(written, it.final)
			}
			paths = append(paths, it.final)
		}
		removed = append(removed, p.deleted...)
		dataSet(clean, p.fld.path(), archived{p.fld.archivedValue(paths)})
	}
	return nil
}

// archivePlan checks the field's submitted value and plans its items; tokens already used in
// this submit are in used.
func (fld *Field) archivePlan(env Env, rec source.Record, input any, used map[string]bool) (archivePlan, error) {
	u := env.Uploads
	if u == nil || u.Storage == nil || u.Tokens == nil {
		return archivePlan{}, errNoStorage
	}
	if env.FormID == "" {
		return archivePlan{}, errors.New("brume: configure Env.FormID with a stable identity before using uploads")
	}
	if (rec != nil) != (env.RecordKey != "") {
		return archivePlan{}, errors.New("brume: Env.RecordKey must name the edited record")
	}
	dir := fld.directory
	if dir == "" {
		dir = "brume/" + env.FormID
	}
	if !upload.SafePath(dir) {
		return archivePlan{}, fmt.Errorf("brume: upload directory %q must be a safe relative path", dir)
	}
	path := fld.path()
	var items []any
	switch list, isList := input.([]any); {
	case fld.multiple():
		if !isList || (fld.maxFiles != nil && len(list) > *fld.maxFiles) {
			return archivePlan{}, foreignUpload(env, path)
		}
		items = list
	case input != nil:
		items = []any{input}
	}
	owned := fld.storedPaths(rec)
	plan := archivePlan{fld: fld}
	var kept []string
	for i, item := range items {
		key := path
		if fld.multiple() {
			key += "." + strconv.Itoa(i)
		}
		m, isObj := item.(map[string]any)
		token, kept1 := m["token"], m["path"]
		if !isObj || (token != nil) == (kept1 != nil) {
			return archivePlan{}, foreignUpload(env, key)
		}
		if token != nil {
			c, ok := fld.claims(env, token, used)
			if !ok {
				return archivePlan{}, foreignUpload(env, key)
			}
			used[token.(string)] = true
			ext := c.Temp[strings.LastIndexByte(c.Temp, '.')+1:]
			plan.items = append(plan.items, archiveItem{key: key, final: dir + "/" + newUUID() + "." + ext, temp: c.Temp})
			continue
		}
		s, ok := kept1.(string)
		if !ok || !slices.Contains(owned, s) {
			return archivePlan{}, foreignUpload(env, key)
		}
		kept = append(kept, s)
		plan.items = append(plan.items, archiveItem{key: key, final: s})
	}
	for _, p := range owned {
		if !slices.Contains(kept, p) && !slices.Contains(plan.deleted, p) {
			plan.deleted = append(plan.deleted, p)
		}
	}
	return plan, nil
}

// claims opens token and checks it belongs to this slot: same user, form, field and record,
// not used before in this submit, and its temp file still waiting (TempUploads::claim).
func (fld *Field) claims(env Env, token any, used map[string]bool) (upload.Claims, bool) {
	s, ok := token.(string)
	if !ok || used[s] || env.User == nil {
		return upload.Claims{}, false
	}
	u := env.Uploads
	c, err := u.Tokens.Open(s, u.Clock())
	if err != nil {
		return upload.Claims{}, false
	}
	sameRecord := c.Record == nil && env.RecordKey == "" || c.Record != nil && env.RecordKey != "" && *c.Record == env.RecordKey
	if c.User != env.User.ID() || c.Form != env.FormID || c.Field != fld.path() || !sameRecord || !u.Temp.Exists(c.Temp) {
		return upload.Claims{}, false
	}
	return c, true
}

// archivedValue is what Fill writes for the field's stored paths.
func (fld *Field) archivedValue(paths []string) any {
	if !fld.multiple() {
		if len(paths) == 0 {
			return nil
		}
		return paths[0]
	}
	if paths == nil {
		paths = []string{}
	}
	b, err := json.Marshal(paths)
	if err != nil {
		panic(err) // strings: unreachable
	}
	return string(b)
}

// store copies the claimed temp file name to final on the Storage.
func store(ctx context.Context, u *upload.Uploads, name, final string) error {
	f, err := u.Temp.OpenClaimed(name)
	if err != nil {
		return fmt.Errorf("brume: unable to archive upload: %w", err)
	}
	defer f.Close()
	if err := u.Storage.Put(ctx, final, f); err != nil {
		return fmt.Errorf("brume: unable to archive upload: %w", err)
	}
	return nil
}

func foreignUpload(env Env, key string) error {
	return page.Invalid(key, i18n.T(env.Locale, "form.foreign_upload", nil))
}

// newUUID is a random (version 4) UUID, the stored file's name.
func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand does not fail
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
