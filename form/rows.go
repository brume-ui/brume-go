package form

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/source"
)

// rowRef is one link of a row chain (RowContext): the template of the repeater the row sits in
// and the row's key. A chain lists them outermost first.
type rowRef struct {
	Path string `json:"path"`
	Key  string `json:"key"`
	ID   string `json:"id,omitempty"` // a relation picker's selection: the selected id
}

// duplicateRowContext is FormSnapshot's error for two rows resolving to the same chain, with
// Laravel's text.
type duplicateRowContext struct{}

func (duplicateRowContext) Error() string { return "brume: Duplicate resolved row context." }

// errStoredJSON, errStoredRows and errStoredIdentity are the stored repeater values Go cannot read, a 500: the
// stored text itself is never put in the error.
var (
	errStoredJSON     = errors.New("brume: stored repeater value is not valid JSON")
	errStoredRows     = errors.New("brume: stored repeater rows must be objects")
	errStoredIdentity = errors.New("brume: invalid stored JSON row identity")
)

// hydrateRows is the stored rows of a JSON repeater, each with its identity (JsonRows::hydrate):
// stored may be nil (no rows), a JSON string or []byte (decoded keeping key order, ruling
// G5a-R4), a list of objects, or an object of rows. Each row is a map whose _brume is
// {"key": K}: the stored key, or for a legacy row without _brume "legacy:" and the hex SHA-256
// of the JSON of [form name, record key or null, template, ancestors, index] (ruling G5a-R2),
// form being the page form (or one of its row forms) and template the repeater's template path.
// A row that is not an object, a malformed or duplicate identity, or undecodable storage is an
// error.
func hydrateRows(stored any, form *Form, recordKey *string, template string, ancestors []rowRef) ([]map[string]any, error) {
	objs, err := hydrateOrdered(stored, form, recordKey, template, ancestors)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, len(objs))
	for i, o := range objs {
		rows[i] = plain(o).(map[string]any)
	}
	return rows, nil
}

// hydrateOrdered is hydrateRows with each row an ordered object, its stored keys in stored order
// (a Go map's sorted) and a legacy row's _brume appended: the raw row Fill merges a saved row
// into (Repeater::fillWithOriginal).
func hydrateOrdered(stored any, form *Form, recordKey *string, template string, ancestors []rowRef) ([]*obj, error) {
	type indexed struct {
		index any
		row   any
	}
	switch b := stored.(type) {
	case []byte:
		stored = string(b)
	}
	if s, ok := stored.(string); ok && s == "" {
		stored = nil // an empty column, as json_decode reads it
	} else if ok {
		decoded, err := decodeOrdered(s)
		if err != nil {
			return nil, errStoredJSON
		}
		stored = decoded
	}
	var items []indexed
	switch x := stored.(type) {
	case nil:
	case []any:
		for i, r := range x {
			items = append(items, indexed{i, r})
		}
	case []map[string]any:
		for i, r := range x {
			items = append(items, indexed{i, r})
		}
	case *obj:
		for _, k := range x.keys {
			items = append(items, indexed{phpKey(k), x.vals[k]})
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			items = append(items, indexed{phpKey(k), x[k]})
		}
	default:
		return nil, errStoredRows
	}
	if ancestors == nil {
		ancestors = []rowRef{}
	}
	name := form.pageForm().name
	rows := make([]*obj, 0, len(items))
	seen := map[string]bool{}
	for _, it := range items {
		var row *obj
		switch r := it.row.(type) {
		case *obj:
			row = cloneObj(r)
		case map[string]any:
			row = ordered(r).(*obj)
		default:
			return nil, errStoredRows
		}
		var key string
		switch id := row.vals["_brume"].(type) {
		case nil:
			var rk any
			if recordKey != nil {
				rk = *recordKey
			}
			b, err := json.Marshal([]any{name, rk, template, ancestors, it.index})
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256(b)
			key = "legacy:" + hex.EncodeToString(sum[:])
		case *obj:
			k, ok := id.vals["key"].(string)
			if !ok || k == "" || len(id.keys) != 1 {
				return nil, errStoredIdentity
			}
			key = k
		default:
			return nil, errStoredIdentity
		}
		if seen[key] {
			return nil, errStoredIdentity
		}
		seen[key] = true
		row.set("_brume", newObj().set("key", key))
		rows = append(rows, row)
	}
	return rows, nil
}

// phpKey is an object key as PHP holds it in an array: a decimal integer key is an int.
func phpKey(k string) any {
	if n, err := strconv.Atoi(k); err == nil && strconv.Itoa(n) == k {
		return n
	}
	return k
}

// templateOf is the template of a concrete path: each row index becomes "*"
// (items.2.lines.0.qty → items.*.lines.*.qty).
func templateOf(concrete string) string {
	segs := strings.Split(concrete, ".")
	for i, s := range segs {
		if isDigits(s) {
			segs[i] = "*"
		}
	}
	return strings.Join(segs, ".")
}

// snapshot reads a form's values and, for every repeater row met, its rowFields entry
// (FormSnapshot). Row fields' readOnly and rules are judged against the page record.
type snapshot struct {
	pickerPath    string
	pickerParents []rowRef
	page          *Form
	rec           source.Record // the page record, nil on create
	recordKey     *string       // its key, nil on create (the legacy row hash)
	locale        string
	env           Env
	rowFields     []any
	contexts      map[string]bool
}

// values is the form's values: every field at its path (FormSnapshot::values). An upload field
// of a record is its stored files as {path, url} (uploadValue); a repeater is its rows; a
// relation picker its selections (and a rowFields entry per selection); every
// embeds path of the page is an object, {} when it holds nothing.
func (s *snapshot) values() (map[string]any, error) {
	if err := s.page.checkStoredObjects(s.rec); err != nil {
		return nil, err
	}
	out := map[string]any{}
	for _, fld := range s.page.root().fields {
		var v any
		var err error
		switch {
		case fld.typ == "relation":
			v, err = s.picker(fld)
		case fld.relation() == relRepeater:
			v, err = s.relationRows(fld)
		case fld.rows != nil:
			var stored any
			if s.rec != nil {
				if fld.value != nil {
					stored = fld.value(s.rec)
				} else {
					stored = recordGet(s.rec, fld.columnName())
				}
			}
			v, err = s.rows(fld, stored, fld.path(), nil, s.rec)
		default:
			v, err = fld.valueFor(s.rec)
			if err == nil && fld.typ == "upload" && s.rec != nil {
				v, err = fld.uploadValue(s.rec, s.env)
			}
		}
		if err != nil {
			return nil, wrapFieldErr(err, fld.path())
		}
		dataSet(out, fld.path(), v)
	}
	s.page.castEmbeds(out)
	return out, nil
}

// rows is a repeater's value: each stored row as {_brume, every row field at its relative path}.
// template is the repeater's template path and ctx the chain of the row holding it. owner is the
// record the row fields' callbacks are judged against: the page record, or inside a relation row
// that row's child record (Laravel's row owner is the child model; validation judges the same).
func (s *snapshot) rows(fld *Field, stored any, template string, ctx []rowRef, owner source.Record) ([]any, error) {
	rows, err := hydrateRows(stored, s.page, s.recordKey, template, ctx)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, row := range rows {
		key := row["_brume"].(map[string]any)["key"].(string)
		chain := append(slices.Clone(ctx), rowRef{Path: template, Key: key})
		value := newObj().set("_brume", newObj().set("key", key))
		caps := newObj()
		for _, child := range fld.rowForm().fields {
			caps.set(child.path(), s.capability(child, owner))
			var v any
			if child.typ == "relation" {
				sub := *s
				sub.rec = source.Record(row)
				sub.pickerPath, sub.pickerParents = template+".*."+child.path(), chain
				v, err = sub.picker(child)
				s.rowFields = sub.rowFields
			} else if child.rows != nil {
				v, err = s.rows(child, dataGet(row, child.columnName()), template+".*."+child.path(), chain, owner)
			} else {
				v, err = child.valueFromJSON(row)
			}
			if err != nil {
				return nil, wrapFieldErr(err, child.path())
			}
			objSet(value, child.path(), v)
		}
		if err := s.addRowFields(chain, caps); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, nil
}

// relationRows is a HasMany repeater's value: each child of the record, in the order column's
// order, as {_brume: {key: "record:<id>", id}, every row field read from the child's columns}
// with a rowFields entry per row (FormSnapshot::value). A new record has no rows and its store
// is not read.
func (s *snapshot) relationRows(fld *Field) ([]any, error) {
	return s.childRows(fld, s.recordKey, fld.path(), nil)
}
func (s *snapshot) childRows(fld *Field, parent *string, template string, ancestors []rowRef) ([]any, error) {
	out := []any{}
	if s.rec == nil {
		return out, nil
	}
	if parent == nil {
		return nil, errors.New("brume: a relation repeater needs the record's key")
	}
	ctx := s.env.Context
	if ctx == nil {
		ctx = context.Background()
	}
	children, err := fld.childStore().Children(ctx, *parent, fld.orderColumn())
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	for _, c := range children {
		// A store answering an empty or repeated id is a 500, never rendered.
		if c.ID == "" || seen[c.ID] {
			return nil, errors.New("brume: the child store answered an empty or repeated child id (field " + template + ")")
		}
		seen[c.ID] = true
		rec := c.Values
		if rec == nil {
			rec = source.Record{}
		}
		chain := append(slices.Clone(ancestors), rowRef{Path: template, Key: "record:" + c.ID, ID: c.ID})
		value := newObj().set("_brume", newObj().set("key", "record:"+c.ID).set("id", c.ID))
		caps := newObj()
		for _, child := range fld.rowForm().fields {
			caps.set(child.path(), s.capability(child, rec))
			var v any
			if child.typ == "relation" {
				sub := *s
				sub.rec, sub.recordKey = rec, &c.ID
				sub.pickerPath, sub.pickerParents = template+".*."+child.path(), chain
				v, err = sub.picker(child)
				s.rowFields = sub.rowFields
			} else if child.relation() == relRepeater {
				v, err = s.childRows(child, &c.ID, template+".*."+child.path(), chain)
			} else if child.rows != nil {
				v, err = s.rows(child, recordGet(rec, child.columnName()), template+".*."+child.path(), chain, rec)
			} else {
				if child.typ == "upload" {
					v, err = child.uploadValue(rec, s.env)
				} else {
					v, err = child.valueFor(rec)
				}
			}
			if err != nil {
				return nil, wrapFieldErr(err, template+"."+child.path())
			}
			objSet(value, child.path(), v)
		}
		if err := s.addRowFields(chain, caps); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, nil
}

// capability is a row field's rowFields entry: whether it is readOnly and its client rules,
// both judged against rec (the page record, or the child row of a relation row).
func (s *snapshot) capability(child *Field, rec source.Record) *obj {
	rules := []any{}
	if child.isEditable(rec) {
		rules = append(rules, child.clientRules(s.locale)...)
	}
	return newObj().set("readOnly", child.isReadOnly(rec)).set("rules", rules)
}

// addRowFields records a row's rowFields entry, refusing a row context seen twice.
func (s *snapshot) addRowFields(chain []rowRef, caps *obj) error {
	b, err := json.Marshal(chain)
	if err != nil {
		return err
	}
	if s.contexts[string(b)] {
		return duplicateRowContext{}
	}
	s.contexts[string(b)] = true
	s.rowFields = append(s.rowFields, newObj().set("row", chain).set("fields", caps))
	return nil
}

// wrapFieldErr names the field a value error came from.
func wrapFieldErr(err error, path string) error {
	return fmt.Errorf("%w (field %s)", err, path)
}

// objSet writes v at a dotted path of o, making ordered objects on the way.
func objSet(o *obj, path string, v any) {
	segs := strings.Split(path, ".")
	for _, s := range segs[:len(segs)-1] {
		next, ok := o.vals[s].(*obj)
		if !ok {
			next = newObj()
			o.set(s, next)
		}
		o = next
	}
	o.set(segs[len(segs)-1], v)
}
