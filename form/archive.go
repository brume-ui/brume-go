package form

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
// path or nil for a single field, a JSON array string of paths for a multiple one; with Extra, a
// JSON object string {path, extra} or a JSON array string of them). Fill writes no other upload
// value, so nothing the client sent reaches a column unchecked.
type archived struct{ value any }

// errNoStorage is a form with upload fields on an Admin without Config.Storage.
var errNoStorage = errors.New("brume: upload fields need Config.Storage")

// UploadSlot is a declared upload field as the upload endpoint judges a file for it: an upload
// field, or a markdown or rich text field (Editor) whose images are stored at once.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
type UploadSlot struct {
	Path     string   // the field's path, also its template (no repeaters in this version)
	Accept   []string // accepted sniffed types; empty = any safe type
	MaxSize  int64    // bytes
	Editable bool     // not read-only, disabled or locked for the form's record
	Editor   bool     // a markdown or rich text field
	RichText bool     // the editor is a rich text field (its HTML needs Config.RichText.Sanitize)
	Images   bool     // an editor whose images are uploaded
	fld      *Field
}

// ImageDir is where an editor slot's images are stored for the form id: the declared
// ImageDirectory, else brume/<form id>/editor or brume/<form id>/markdown. It is "" for an
// upload slot.
func (s UploadSlot) ImageDir(formID string) string {
	if !s.Editor {
		return ""
	}
	return s.fld.imageDirFor(formID)
}

// UploadSlot is the upload, markdown or rich text field declared at path, if any. Editable says
// whether it takes a file for the form's record; showWhen is not judged here, as in
// brume-laravel.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) UploadSlot(path string) (UploadSlot, bool) {
	r := f.root()
	for _, fld := range r.fields {
		if fld.path() != path {
			continue
		}
		switch {
		case fld.typ == "upload":
			accept, _ := fld.schema.get("accept")
			return UploadSlot{Path: path, Accept: slices.Clone(accept.([]string)), MaxSize: fld.maxSize(), Editable: fld.isEditable(r.record)}, true
		case fld.isEditor():
			im := fld.images
			return UploadSlot{Path: path, Accept: slices.Clone(im.accept), MaxSize: im.maxBytes, Editable: fld.isEditable(r.record),
				Editor: true, RichText: fld.typ == "richText", Images: im.on, fld: fld}, true
		}
	}
	return UploadSlot{}, false
}

// MaxUploadSize is the largest maxSize of the form's upload fields, and of its editors whose
// images are on, in bytes; 0 without any.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) MaxUploadSize() int64 {
	var n int64
	for _, fld := range f.root().fields {
		switch {
		case fld.typ == "upload":
			n = max(n, fld.maxSize())
		case fld.isEditor() && fld.images.on:
			n = max(n, fld.images.maxBytes)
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

// storedPaths are the safe paths stored in rec for the field (storedItems).
func (fld *Field) storedPaths(rec source.Record) []string {
	var out []string
	for _, it := range fld.storedItems(rec) {
		out = append(out, it.path)
	}
	return out
}

// storedItem is one stored file: its path and the extra stored with it (empty when none is).
type storedItem struct {
	path  string
	extra map[string]any
}

// storedItems are the files stored in rec for the field whose path is safe: a path string or a
// {path, extra} object (a JSON object string too for a field with Extra) when single, or a list
// of them (a JSON array string, []any or []string) when multiple (Upload::archivedValue). An
// extra that is not an object reads as empty.
func (fld *Field) storedItems(rec source.Record) []storedItem {
	if rec == nil {
		return nil
	}
	v := recordGet(rec, fld.columnName())
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	var items []any
	switch {
	case !fld.multiple():
		if s, ok := v.(string); ok && fld.extra != nil {
			var m map[string]any
			if json.Unmarshal([]byte(s), &m) == nil && m != nil {
				v = m
			}
		}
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
	var out []storedItem
	for _, item := range items {
		extra := map[string]any{}
		if m, ok := item.(map[string]any); ok {
			item = m["path"]
			if e, ok := m["extra"].(map[string]any); ok {
				extra = e
			}
		}
		if p, ok := item.(string); ok && upload.SafePath(p) {
			out = append(out, storedItem{p, extra})
		}
	}
	return out
}

// uploadValue is the field's value on the edit form: {path, url} for each stored file, single
// or a list (Upload::archivedValue), and with Extra its extra: every child's value read from the
// stored extra as from a column of its own (extraValue). A file whose URL is not a safe link
// (page.SafeHref: a scheme other than http, https, mailto or tel, or protocol-relative) is left
// out. name and size are never sent: they are not stored.
func (fld *Field) uploadValue(rec source.Record, env Env) (any, error) {
	stored := fld.storedItems(rec)
	if len(stored) > 0 && (env.Uploads == nil || env.Uploads.Storage == nil) {
		return nil, errNoStorage
	}
	items := []any{}
	for _, it := range stored {
		u := env.Uploads.Storage.URL(it.path)
		if !page.SafeHref(u) {
			continue
		}
		item := map[string]any{"path": it.path, "url": u}
		if fld.extra != nil {
			extra := map[string]any{}
			for _, c := range fld.extra.root().fields {
				v, err := c.valueFor(c.extraRecord(it.extra[c.name]))
				if err != nil {
					return nil, err
				}
				extra[c.name] = v
			}
			item["extra"] = extra
		}
		items = append(items, item)
	}
	if fld.multiple() {
		return items, nil
	}
	if len(items) == 0 {
		return nil, nil
	}
	return items[0], nil
}

// archivePlan is what Archive does for one field: the new value's items and the stored files
// the value no longer keeps.
type archivePlan struct {
	fld     *Field
	items   []archiveItem
	deleted []string
}

// archiveItem is one file of the new value: a kept stored path, or a claimed token's temp file
// and the path it is stored at, and the extra it is stored with (nil without Extra).
type archiveItem struct {
	key   string // the value path errors are reported at
	final string
	temp  string // "" for a kept path
	extra map[string]any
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
// An item's "extra" must be an object, and only for a field with Extra (else the same 422 at
// "<key>.extra"; a null is no extra). Its editable children are validated as a form's fields,
// errors at "<key>.extra.<child>", and stored as their columns would be; see Field.Extra.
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
		plan, err := fld.archivePlan(ctx, env, r.record, input, used)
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
		for _, it := range p.items {
			if it.temp != "" {
				if err := store(ctx, u, it.temp, it.final); err != nil {
					return err
				}
				written = append(written, it.final)
			}
		}
		removed = append(removed, p.deleted...)
		dataSet(clean, p.fld.path(), archived{p.fld.archivedValue(p.items)})
	}
	return nil
}

// archivePlan checks the field's submitted value and plans its items; tokens already used in
// this submit are in used.
func (fld *Field) archivePlan(ctx context.Context, env Env, rec source.Record, input any, used map[string]bool) (archivePlan, error) {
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
	stored := fld.storedItems(rec)
	owned := make([]string, len(stored))
	for i, it := range stored {
		owned[i] = it.path
	}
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
			extra, err := fld.itemExtra(ctx, env, rec, key, m, nil)
			if err != nil {
				return archivePlan{}, err
			}
			plan.items = append(plan.items, archiveItem{key: key, final: dir + "/" + newUUID() + "." + ext, temp: c.Temp, extra: extra})
			continue
		}
		s, ok := kept1.(string)
		at := slices.Index(owned, s)
		if !ok || at < 0 {
			return archivePlan{}, foreignUpload(env, key)
		}
		// A stored extra is trusted only once the path matches a stored file.
		extra, err := fld.itemExtra(ctx, env, rec, key, m, stored[at].extra)
		if err != nil {
			return archivePlan{}, err
		}
		kept = append(kept, s)
		plan.items = append(plan.items, archiveItem{key: key, final: s, extra: extra})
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

// itemExtra is the extra item is stored with (UploadArchiver): nil for a field without Extra,
// else the declared children of stored (a kept file's, nil for a new one) with each editable
// child item's extra sends replaced by its validated value as stored (Field::storeExtraValue).
// Children not sent keep their stored value; keys no child declares are dropped, stored or sent
// (Review Focus 5: a child removed from the declaration leaves no key behind).
func (fld *Field) itemExtra(ctx context.Context, env Env, rec source.Record, key string, item map[string]any, stored map[string]any) (map[string]any, error) {
	raw := item["extra"]
	if fld.extra == nil {
		if raw != nil {
			return nil, foreignUpload(env, key+".extra")
		}
		return nil, nil
	}
	input := map[string]any{}
	if raw != nil {
		m, ok := raw.(map[string]any)
		if !ok {
			return nil, foreignUpload(env, key+".extra")
		}
		input = m
	}
	ef := fld.extra.ForRecord(rec)
	clean, err := ef.Validate(ctx, env, input)
	if err != nil {
		var verr *page.ValidationError
		if !errors.As(err, &verr) {
			return nil, err
		}
		out := &page.ValidationError{}
		for _, k := range verr.Order() {
			for _, msg := range verr.Errors[k] {
				out.Add(key+".extra."+k, msg)
			}
		}
		return nil, out
	}
	extra := map[string]any{}
	for _, c := range ef.root().fields {
		if v, ok := stored[c.name]; ok {
			extra[c.name] = v
		}
	}
	for _, c := range ef.root().fields {
		v, ok := clean[c.name]
		if !ok {
			continue
		}
		if extra[c.name], err = c.storeExtra(v, stored[c.name]); err != nil {
			return nil, fmt.Errorf("%w (field %s)", err, key+".extra."+c.name)
		}
	}
	return extra, nil
}

// extraRecord is a record holding stored, a child's value in an upload item's extra, in the
// child's own columns (Field::extraRecord): a two-bound child's bounds in its two columns.
func (c *Field) extraRecord(stored any) source.Record {
	if c.isPair() {
		bounds, _ := stored.(map[string]any)
		return source.Record{c.startColumn: bounds["start"], c.endColumn: bounds["end"]}
	}
	return source.Record{c.columnName(): stored}
}

// storeExtra is a child's validated value v as an upload item's extra holds it
// (Field::storeExtraValue): written over stored as fill writes its column, then read back; a
// two-bound child as {start, end}. A list (multiple select, checkbox, tags) stays a list.
func (c *Field) storeExtra(v, stored any) (any, error) {
	if slices.Contains([]string{"multipleSelect", "checkbox", "tags"}, c.typ) {
		return v, nil
	}
	rec := c.extraRecord(stored)
	if err := c.fill(rec, v); err != nil {
		return nil, err
	}
	if c.isPair() {
		return map[string]any{"start": rec[c.startColumn], "end": rec[c.endColumn]}, nil
	}
	return rec[c.columnName()], nil
}

// archivedValue is what Fill writes for the field's new items: their paths, or with Extra their
// {path, extra} objects; a single one as is (a JSON object string with Extra), a list as a JSON
// array string.
func (fld *Field) archivedValue(items []archiveItem) any {
	values := []any{}
	for _, it := range items {
		if fld.extra == nil {
			values = append(values, it.final)
			continue
		}
		values = append(values, newObj().set("path", it.final).set("extra", it.extra))
	}
	if !fld.multiple() {
		if len(values) == 0 {
			return nil
		}
		if fld.extra == nil {
			return values[0]
		}
		return jsonString(values[0])
	}
	return jsonString(values)
}

func jsonString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // strings and validated values: unreachable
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
