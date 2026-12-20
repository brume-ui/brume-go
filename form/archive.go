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

	"github.com/brume-ui/brume-go/auth"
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
	Path     string          // the field's template: its path, items.*.photo inside repeater rows
	Row      []upload.RowRef // the row the file is for, outermost first; nil at the root
	Accept   []string        // accepted sniffed types; empty = any safe type
	MaxSize  int64           // bytes
	Editable bool            // not read-only, disabled or locked for the form's record, nor in a repeater that is
	Editor   bool            // a markdown or rich text field
	RichText bool            // the editor is a rich text field (its HTML needs Config.RichText.Sanitize)
	Images   bool            // an editor whose images are uploaded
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

// UploadSlot is the upload, markdown or rich text field the concrete path names (UploadContext):
// the first declaration whose template matches it, each "*" a row index without leading zeros
// (items.2.photo for items.*.photo); else ErrUnknownUploadField. chain names the row, one link per
// repeater the field sits in: each link's path the repeater's template and its key a stored row's
// key, or a new row's (a key not in storage); else ErrInvalidRowContext. Editable says whether it
// takes a file for the form's record: the field and every repeater holding it are editable;
// showWhen is not judged here, as in brume-laravel. Stored rows Go cannot read are an error (a
// 500). env.RecordKey is the key legacy rows hash, as on the form page.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) UploadSlot(env Env, path string, chain []upload.RowRef) (UploadSlot, error) {
	return f.UploadSlotWithAncestors(env, path, chain, nil)
}
func (f *Form) UploadSlotWithAncestors(env Env, path string, chain []upload.RowRef, ancestors []any) (UploadSlot, error) {
	r := f.root()
	if env.Context == nil {
		env.Context = context.Background()
	}
	for _, d := range r.declarations() {
		fld := d.fld
		if fld.typ != "upload" && !fld.isEditor() || !concreteTemplate(d.template, path) {
			continue
		}
		var rec source.Record
		var locked bool
		var err error
		if r.pickerIndex(d) >= 0 {
			rec, locked, err = r.pickerOwner(env.Context, env, d, linksOf(chain), ancestors)
		} else {
			if len(ancestors) != 0 {
				return UploadSlot{}, page.Invalid("ancestorSources", invalidOptionsContext)
			}
			_, rec, locked, err = r.rowAt(env.Context, d, linksOf(chain), r.formRecordKey(env))
		}
		if err != nil {
			return UploadSlot{}, err
		}
		slot := UploadSlot{Path: d.template, Editable: !locked && fld.isEditable(rec), fld: fld}
		if len(chain) > 0 {
			slot.Row = slices.Clone(chain)
		}
		if fld.typ == "upload" {
			accept, _ := fld.schema.get("accept")
			slot.Accept, slot.MaxSize = slices.Clone(accept.([]string)), fld.maxSize()
			return slot, nil
		}
		im := fld.images
		slot.Accept, slot.MaxSize = slices.Clone(im.accept), im.maxBytes
		slot.Editor, slot.RichText, slot.Images = true, fld.typ == "richText", im.on
		return slot, nil
	}
	return UploadSlot{}, ErrUnknownUploadField
}

// MaxUploadSize is the largest maxSize of the form's upload fields, and of its editors whose
// images are on, in repeater rows too, in bytes; 0 without any.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) MaxUploadSize() int64 {
	var n int64
	for _, d := range f.root().declarations() {
		switch fld := d.fld; {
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

// StoredFiles is every stored file path of rec in the form's upload fields, editable or not, in
// the rows of its JSON repeaters too: what deleting rec leaves behind. Paths that are not safe
// relative paths are skipped.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) StoredFiles(rec source.Record) []string {
	var out []string
	for _, u := range f.root().storedUploads(rec, nil) {
		out = append(out, u.paths...)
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

// archivePlan is what Archive does for one field value: the new value's items and the stored
// files the value no longer keeps. values and at are where the archived value goes: the clean
// values of the field's scope (the page's, or a clean row's) and the field's path in them.
type archivePlan struct {
	writes  map[string]any
	fld     *Field
	items   []archiveItem
	deleted []string
	values  map[string]any
	at      string
}

// archiveItem is one file of the new value: a kept stored path, or a claimed token's temp file
// and the path it is stored at, and the extra it is stored with (nil without Extra).
type archiveItem struct {
	claims upload.Claims
	key    string // the value path errors are reported at
	final  string
	extra  map[string]any
}

// uploadSlotAt is one upload field value Archive plans: the field, its concrete path
// (items.0.photo), its template (items.*.photo), the chain of the row holding it (nil at the
// root) and the files that row (or the record) stores for it.
type uploadSlotAt struct {
	owner    source.Record
	writes   map[string]any
	fld      *Field
	path     string
	template string
	chain    []rowRef
	stored   []storedItem
}

// Archive stores the files of the upload values in clean (ValidateSave's result) and replaces
// each value with what Fill writes (brume-laravel's UploadArchiver). It runs inside the save's
// transaction, after the last ValidateSave, and registers its clean-up with the transaction
// (internal/txhook): after the commit the claimed temp files and the stored files the record no
// longer keeps are deleted; after a rollback the newly stored files are deleted and the temp
// files are released, so the same tokens work again.
//
// Each value is checked before any file moves. A new file is {"token"}: the token must open
// (Tokens), be unused elsewhere in this submit, and name this user, env.FormID, the field's
// template, the row's exact chain (none at the root) and the record (env.RecordKey; a create
// token only on create), and its temp file must exist. A kept file is {"path", ...} with a path
// byte-equal to one stored for the same field in the same row (the record's at the root); url,
// name and size are ignored. A multiple value must be a list of at most MaxFiles items. Any
// refusal is a 422 with brume's form.foreign_upload text at the value's concrete key ("cover",
// "files.2", "items.0.photo"). A token whose temp file another save claims first is refused the
// same way.
//
// An item's "extra" must be an object, and only for a field with Extra (else the same 422 at
// "<key>.extra"; a null is no extra). Its editable children are validated as a form's fields,
// errors at "<key>.extra.<child>", and stored as their columns would be; see Field.Extra.
//
// Fields that are absent from clean, not editable, or inactive (ValidateSave dropped them) keep
// their stored files. In JSON repeater rows each row is matched with its stored row by key (the
// row plan of the last ValidateSave). The files of a stored row that a submitted, active
// repeater no longer has, nested rows' included, are deleted after the commit
// (StoredUploadCleanup::removed); an omitted, inactive or read-only repeater keeps them. An
// error that is not a *page.ValidationError (no Storage, an unsafe Directory, a storage failure,
// a row without a plan) is a 500.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) Archive(ctx context.Context, env Env, clean map[string]any) error {
	r := f.root()
	var plans []archivePlan
	used := map[string]bool{}
	err := r.eachUpload(clean, func(s uploadSlotAt, values map[string]any, at string, input any) error {
		if len(s.chain) > 0 && (r.record != nil) != (env.RecordKey != "") {
			return errors.New("brume: Env.RecordKey must name the edited record")
		}
		plan, err := s.fld.archivePlan(ctx, env, s.owner, s, input, used)
		if err != nil {
			return err
		}
		plan.values, plan.at, plan.writes = values, at, s.writes
		plans = append(plans, plan)
		return nil
	})
	if err != nil {
		return err
	}
	gone, err := r.relations.removedFiles(ctx)
	if err != nil {
		return err
	}
	gone = append(gone, r.removedRowFiles(r.formRecordKey(env))...)
	if len(plans) == 0 && len(gone) == 0 {
		return nil
	}
	u := env.Uploads
	if u == nil || u.Storage == nil || u.Tokens == nil {
		return errNoStorage
	}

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
			if it.claims.Temp == "" {
				continue
			}
			if err := u.Temp.Claim(it.claims.Temp); err != nil {
				release()
				return foreignUpload(env, it.key)
			}
			claimed = append(claimed, it.claims.Temp)
		}
	}
	var written []string
	removed := gone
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
			if it.claims.Temp != "" {
				if err := store(ctx, u, it.claims, it.final); err != nil {
					if errors.Is(err, upload.ErrInvalidToken) {
						return foreignUpload(env, it.key)
					}
					return err
				}
				written = append(written, it.final)
			}
		}
		for _, d := range p.deleted {
			if !slices.Contains(removed, d) {
				removed = append(removed, d)
			}
		}
		value := archived{p.fld.archivedValue(p.items)}
		dataSet(p.values, p.at, value)
		if p.writes != nil {
			dataSet(p.writes, p.at, value)
		}
	}
	return nil
}

// eachUpload calls fn for each editable upload field value in clean, in declaration order, a
// repeater's rows at its place: the slot, the clean values holding the value (the page's or a
// clean row's), the field's path in them, and the value. Each clean row is matched with its
// planned row (Form.rowPlan) by concrete path and key; a row without a plan is an error.
func (f *Form) eachUpload(clean map[string]any, fn func(s uploadSlotAt, values map[string]any, at string, input any) error) error {
	r := f.root()
	var walk func(form *Form, values map[string]any, pr *plannedRow, owner source.Record) error
	walk = func(form *Form, values map[string]any, pr *plannedRow, owner source.Record) error {
		if pr != nil && pr.model {
			owner = pr.rec
		}
		for _, fld := range form.root().fields {
			input, ok := lookup(values, fld.path())
			if !ok || !fld.isEditable(owner) {
				continue
			}
			switch {
			case fld.typ == "upload":
				s := uploadSlotAt{owner: owner, fld: fld, path: fld.path(), template: fld.path()}
				if pr == nil {
					s.stored = fld.storedItems(r.record)
				} else {
					s.writes = pr.writes
					s.path, s.template, s.chain = pr.path+"."+fld.path(), form.owner.rowPrefix(pr.template)+fld.path(), pr.chain
					s.stored = fld.storedItems(source.Record(pr.stored))
				}
				if err := fn(s, values, fld.path(), input); err != nil {
					return err
				}
			case fld.typ == "relation":
				rows, _ := input.([]any)
				if fld.singleSelection() && input != nil {
					rows = []any{input}
				}
				for i, item := range rows {
					row, _ := item.(map[string]any)
					path := fld.path()
					if pr != nil {
						path = pr.path + "." + path
					}
					if !fld.singleSelection() {
						path += "." + strconv.Itoa(i)
					}
					planned := r.rowPlan[path]
					if planned == nil || row["id"] != planned.id {
						return errors.New("brume: missing picker plan for " + path)
					}
					if err := walk(fld.selection, row, planned, owner); err != nil {
						return err
					}
				}
			case fld.rows != nil:
				rows, _ := input.([]any)
				for i, item := range rows {
					row, _ := item.(map[string]any)
					identity, _ := row["_brume"].(map[string]any)
					rowPath := fld.path() + "." + strconv.Itoa(i)
					if pr != nil {
						rowPath = pr.path + "." + rowPath
					}
					planned := r.rowPlan[rowPath]
					if planned == nil || identity["key"] != planned.key {
						return errors.New("brume: Archive has no row plan for " + rowPath + ": run ValidateSave on the form first")
					}
					if err := walk(fld.rows, row, planned, owner); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	return walk(r, clean, nil, r.record)
}

// archivePlan checks the field's submitted value for the slot s and plans its items; tokens
// already used in this submit are in used.
func (fld *Field) archivePlan(ctx context.Context, env Env, rec source.Record, s uploadSlotAt, input any, used map[string]bool) (archivePlan, error) {
	u := env.Uploads
	if u == nil || u.Storage == nil || u.Tokens == nil {
		return archivePlan{}, errNoStorage
	}
	if env.FormID == "" {
		return archivePlan{}, errors.New("brume: configure Env.FormID with a stable identity before using uploads")
	}
	if len(s.chain) == 0 && (rec != nil) != (env.RecordKey != "") {
		return archivePlan{}, errors.New("brume: Env.RecordKey must name the edited record")
	}
	dir := fld.directory
	if dir == "" {
		dir = "brume/" + env.FormID
	}
	if !upload.SafePath(dir) {
		return archivePlan{}, fmt.Errorf("brume: upload directory %q must be a safe relative path", dir)
	}
	path := s.path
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
	stored := s.stored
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
			c, ok := s.claims(env, token, used)
			if !ok {
				return archivePlan{}, foreignUpload(env, key)
			}
			used[token.(string)] = true
			ext := c.Temp[strings.LastIndexByte(c.Temp, '.')+1:]
			extra, err := fld.itemExtra(ctx, env, rec, key, m, nil)
			if err != nil {
				return archivePlan{}, err
			}
			plan.items = append(plan.items, archiveItem{key: key, final: dir + "/" + newUUID() + "." + ext, claims: c, extra: extra})
			continue
		}
		p, ok := kept1.(string)
		at := slices.Index(owned, p)
		if !ok || at < 0 {
			return archivePlan{}, foreignUpload(env, key)
		}
		// A stored extra is trusted only once the path matches a stored file.
		extra, err := fld.itemExtra(ctx, env, rec, key, m, stored[at].extra)
		if err != nil {
			return archivePlan{}, err
		}
		kept = append(kept, p)
		plan.items = append(plan.items, archiveItem{key: key, final: p, extra: extra})
	}
	for _, p := range owned {
		if !slices.Contains(kept, p) && !slices.Contains(plan.deleted, p) {
			plan.deleted = append(plan.deleted, p)
		}
	}
	return plan, nil
}

// claims opens token and checks it belongs to this slot: same user, form, template, row chain
// and record, not used before in this submit, and its temp file still waiting
// (TempUploads::claim).
func (s uploadSlotAt) claims(env Env, token any, used map[string]bool) (upload.Claims, bool) {
	t, ok := token.(string)
	if !ok || used[t] || env.User == nil {
		return upload.Claims{}, false
	}
	u := env.Uploads
	c, err := u.Tokens.Open(t, u.Clock())
	if err != nil {
		return upload.Claims{}, false
	}
	sameRecord := c.Record == nil && env.RecordKey == "" || c.Record != nil && env.RecordKey != "" && *c.Record == env.RecordKey
	if c.User != auth.Subject(env.User) || c.Form != env.FormID || c.Field != s.template || !sameChain(c.Row, s.chain) || !sameRecord || !u.Temp.Exists(c.Temp) {
		return upload.Claims{}, false
	}
	return c, true
}

// storedUpload is one upload field's stored files in the record or in one of its stored JSON
// repeater rows (an entry of UploadInventory's original inventory).
type storedUpload struct {
	fld   *Field
	chain []rowRef // the row's chain, nil at the root
	paths []string
}

// storedUploads is every upload field's stored files in rec, at the root and in every stored
// row of its JSON repeaters, nested ones too (StoredUploadCleanup::walk), in declaration order.
// A repeater whose stored value Go cannot read as rows holds no files here. Each row's chain
// uses its stored key, a legacy row's hashed with recordKey as the form page does.
func (f *Form) storedUploads(rec source.Record, recordKey *string) []storedUpload {
	r := f.root()
	var out []storedUpload
	var walk func(form *Form, row *obj, prefix string, chain []rowRef)
	walk = func(form *Form, row *obj, prefix string, chain []rowRef) {
		for _, fld := range form.root().fields {
			switch {
			case fld.typ == "upload":
				var paths []string
				if row == nil {
					paths = fld.storedPaths(rec)
				} else {
					paths = fld.storedPaths(source.Record(plain(row).(map[string]any)))
				}
				out = append(out, storedUpload{fld, chain, paths})
			case fld.typ == "relation" && fld.relKind == relJSON:
				record := rec
				if row != nil {
					record = source.Record(plain(row).(map[string]any))
				}
				picks, err := r.newSnapshot(record, Env{}).storedSelections(fld)
				if err != nil {
					continue
				}
				template := prefix + fld.path()
				for _, pick := range picks {
					child := ordered(map[string]any(pick.json)).(*obj)
					walk(fld.selection, child, fld.rowPrefix(template), append(slices.Clone(chain), rowRef{Path: template, Key: pick.id, ID: pick.id}))
				}
			case fld.rows != nil && fld.relation() == relJSON:
				var stored any
				switch {
				case row != nil:
					stored = objLookup(row, fld.columnName())
				case rec != nil:
					stored = storedAt(rec, fld.columnName())
				}
				template := prefix + fld.path()
				rows, err := hydrateOrdered(stored, r, recordKey, template, chain)
				if err != nil {
					continue
				}
				for _, stored := range rows {
					key := stored.vals["_brume"].(*obj).vals["key"].(string)
					walk(fld.rows, stored, template+".*.", append(slices.Clone(chain), rowRef{Path: template, Key: key}))
				}
			}
		}
	}
	walk(r, nil, "", nil)
	return out
}

// removedRowFiles are the stored files of the form's record that sit in a row the last
// ValidateSave no longer planned, under a repeater whose rows were the submitted ones
// (StoredUploadCleanup::removed for JSON rows): the files of a removed row and of its nested
// rows.
func (f *Form) removedRowFiles(recordKey *string) []string {
	r := f.root()
	if r.record == nil {
		return nil
	}
	current := map[string]bool{}
	for _, pr := range r.rowPlan {
		current[chainKey(pr.chain)] = true
	}
	var out []string
	for _, entry := range r.storedUploads(r.record, recordKey) {
		for i := range entry.chain {
			if current[chainKey(entry.chain[:i+1])] {
				continue
			}
			if r.rowSources[rowsKey(entry.chain[i].Path, entry.chain[:i])] {
				for _, p := range entry.paths {
					if !slices.Contains(out, p) {
						out = append(out, p)
					}
				}
			}
			break
		}
	}
	return out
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
func store(ctx context.Context, u *upload.Uploads, c upload.Claims, final string) error {
	f, err := u.Temp.OpenClaimed(c.Temp)
	if err != nil {
		return fmt.Errorf("brume: unable to archive upload: %w", err)
	}
	defer f.Close()
	if u.Verify && !c.Matches(f) {
		return upload.ErrInvalidToken
	}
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

// Only permanent, owned children can relinquish files. Custom stores must opt in.
func purgeFiles(fld *Field) bool {
	if fld.relation() != relRepeater {
		return false
	}
	store, ok := fld.childStore().(interface{ PurgesChildren() bool })
	if !ok || !store.PurgesChildren() {
		return false
	}
	for _, d := range fld.rows.declarations() {
		if d.fld.typ == "upload" {
			return true
		}
	}
	return false
}

// FilesForDelete collects paths before deleting the parent and cascading its children.
// The caller schedules removal after the database transaction commits.
func (f *Form) FilesForDelete(ctx context.Context, rec source.Record, id string) ([]string, error) {
	paths := f.StoredFiles(rec)
	for _, field := range f.root().fields {
		if !purgeFiles(field) {
			continue
		}
		children, err := field.childStore().Children(ctx, id, field.orderColumn())
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			nested, err := field.rows.FilesForDelete(ctx, child.Values, child.ID)
			if err != nil {
				return nil, err
			}
			paths = append(paths, nested...)
		}
	}
	return paths, nil
}

func (p *relationPlan) removedFiles(ctx context.Context) ([]string, error) {
	if p == nil {
		return nil, nil
	}
	var paths []string
	for _, container := range p.containers {
		if !container.touched || !purgeFiles(container.fld) {
			continue
		}
		removed := map[string]bool{}
		for _, id := range container.removed {
			removed[id] = true
		}
		for _, child := range container.existing {
			if !removed[child.ID] {
				continue
			}
			nested, err := container.fld.rows.FilesForDelete(ctx, child.Values, child.ID)
			if err != nil {
				return nil, err
			}
			paths = append(paths, nested...)
		}
		for _, row := range container.rows {
			nested, err := row.nested.removedFiles(ctx)
			if err != nil {
				return nil, err
			}
			paths = append(paths, nested...)
		}
	}
	return paths, nil
}
