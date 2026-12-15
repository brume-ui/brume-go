package form

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/source"
)

// Embeds declares a block of fields stored together as one JSON object at name (Form::embeds):
// fields declares them on a scope whose paths start with name, so a child "color" of
// Embeds("meta", …) has the value, error and condition path "meta.color" (Root("meta.color"))
// while the page shows it under the block's label. The column (the first segment of name) may be
// stored as a JSON string, []byte or an already decoded object; saving merges the submitted
// children into the stored object, keeping its other keys and their order.
//
// It returns the form, not a node. Embeds may nest (their names are relative to the block they
// sit in) and may sit in a repeater row, where the paths are relative to the row. A field at the
// block's path or above it, a second block at the same path, a block in a Row, and a captcha in
// a block panic.
func (f *Form) Embeds(name, label string, fields func(e *Form)) *Form {
	assertPath(name)
	path := f.prefix + name
	r := f.root()
	for _, fld := range r.fields {
		if q := fld.path(); q == path || hasPathPrefix(path, q) {
			panic("brume: Conflicting embeds path: " + path)
		}
	}
	if r.captcha != nil && (path == CaptchaName || hasPathPrefix(path, CaptchaName)) {
		panic("brume: Conflicting embeds path: " + path)
	}
	if slices.Contains(r.embeds, path) {
		panic("brume: Duplicate embeds path: " + path)
	}
	children := f.captureIn("embeds", path+".", fields)
	// Registered after its children, as Laravel: an inner block comes first.
	r.embeds = append(r.embeds, path)
	f.nodes = append(f.nodes, &layoutNode{kind: "embeds", name: name, label: label, children: children})
	return f
}

// castEmbeds makes the value at every embeds path of the form an object, {} when there is none
// (Form::toSchema). Rows are not cast.
func (f *Form) castEmbeds(values map[string]any) {
	for _, p := range f.root().embeds {
		if v, _ := lookup(values, p); v == nil {
			dataSet(values, p, map[string]any{})
		}
	}
}

// errStoredObject is a stored embedded JSON column Go cannot read, a 500: the stored text itself
// is never put in the error.
var errStoredObject = errors.New("brume: stored embedded value is not valid JSON")

// storedObject is a stored JSON object column as an ordered object (ruling G5a-R4): nil and ""
// are empty, a JSON string or []byte is decoded keeping key order, a map is taken (its keys
// sorted, a Go map having no order). A list gives its indexes as keys and a scalar is empty, as
// data_set writes over them. Undecodable text is errStoredObject.
func storedObject(v any) (*obj, error) {
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	if s, ok := v.(string); ok {
		if s == "" {
			return newObj(), nil
		}
		decoded, err := decodeOrdered(s)
		if err != nil {
			return nil, errStoredObject
		}
		v = decoded
	}
	switch x := v.(type) {
	case *obj:
		return x, nil
	case map[string]any:
		return ordered(x).(*obj), nil
	case []any:
		o := newObj()
		for i, item := range x {
			o.set(strconv.Itoa(i), item)
		}
		return o, nil
	}
	return newObj(), nil
}

// recordGet reads a record column at a dotted path, decoding a JSON object column on the way:
// "meta.color" is the color key of the column meta. An undecodable column reads as nil
// (checkStoredObjects reports it).
func recordGet(rec source.Record, path string) any {
	column, rest, dotted := strings.Cut(path, ".")
	if !dotted {
		return dataGet(rec, path)
	}
	stored, ok := rec[column]
	if !ok || stored == nil {
		return nil
	}
	o, err := storedObject(stored)
	if err != nil {
		return nil
	}
	return dataGet(plain(o).(map[string]any), rest)
}

// storedAt is recordGet keeping key order: a plain column as stored, a dotted path read from
// its column's ordered object (an object inside it an *obj). An undecodable column reads as nil
// (checkStoredObjects reports it).
func storedAt(rec source.Record, path string) any {
	column, rest, dotted := strings.Cut(path, ".")
	if !dotted {
		return rec[path]
	}
	stored, ok := rec[column]
	if !ok || stored == nil {
		return nil
	}
	o, err := storedObject(stored)
	if err != nil {
		return nil
	}
	return objLookup(o, rest)
}

// objLookup reads a dotted path through ordered objects (and maps), nil when a segment is
// missing.
func objLookup(v any, path string) any {
	for _, seg := range strings.Split(path, ".") {
		switch x := v.(type) {
		case *obj:
			if x == nil {
				return nil
			}
			v = x.vals[seg]
		case map[string]any:
			v = x[seg]
		default:
			return nil
		}
	}
	return v
}

// checkStoredObjects reports a column of rec holding a dotted field's value (an embeds child)
// that is not valid JSON.
func (f *Form) checkStoredObjects(rec source.Record) error {
	if rec == nil {
		return nil
	}
	for _, fld := range f.root().fields {
		for _, c := range fld.columns() {
			column, _, dotted := strings.Cut(c, ".")
			if !dotted {
				continue
			}
			if _, err := storedObject(rec[column]); err != nil {
				return wrapFieldErr(err, fld.path())
			}
		}
	}
	return nil
}

// columns are the record columns the field reads and writes.
func (fld *Field) columns() []string {
	if fld.typ == "map" || fld.isPair() {
		return []string{fld.startColumn, fld.endColumn}
	}
	return []string{fld.columnName()}
}

// embedded is the writes Fill collects for one JSON object column, each at a path inside it.
type embedded struct {
	paths  []string
	values []any
}

// writeEmbedded records the write of v at a dotted column ("meta.color") in out.
func writeEmbedded(out source.Record, column string, v any) error {
	root, rest, _ := strings.Cut(column, ".")
	e, ok := out[root].(*embedded)
	if !ok {
		if _, taken := out[root]; taken {
			return errors.New("brume: the column " + strconv.Quote(root) + " is written both whole and through dotted paths")
		}
		e = &embedded{}
		out[root] = e
	}
	e.paths = append(e.paths, rest)
	e.values = append(e.values, v)
	return nil
}

// mergeEmbedded replaces each embedded write set in out by the stored object of its column with
// the writes set in it (Field::fill's data_set on the column's object), as a JSON string. Stored
// keys keep their place, new ones follow in declaration order. A column whose merged object
// decodes the same as the stored one is not written.
func (f *Form) mergeEmbedded(out source.Record) error { return mergeEmbeddedOver(out, f.root().record) }

// mergeEmbeddedOver is mergeEmbedded over rec, the record (or a relation row's child) out is
// written to.
func mergeEmbeddedOver(out, rec source.Record) error {
	for column, v := range out {
		e, ok := v.(*embedded)
		if !ok {
			continue
		}
		var stored any
		if rec != nil {
			stored = rec[column]
		}
		before, err := storedObject(stored)
		if err != nil {
			return fmt.Errorf("%w (column %s)", err, column)
		}
		merged := cloneObj(before)
		for i, p := range e.paths {
			objSet(merged, p, e.values[i])
		}
		if stored != nil && jsonEqual(before, merged) {
			delete(out, column)
			continue
		}
		out[column] = phpJSONEncode(merged)
	}
	return nil
}

// ordered is v with every Go map turned into an object, its keys sorted (a Go map has no order).
func ordered(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	o := newObj()
	for _, k := range keys {
		o.set(k, ordered(m[k]))
	}
	return o
}

// cloneObj is a deep copy of o's objects (lists and scalars are shared, never written).
func cloneObj(o *obj) *obj {
	c := newObj()
	for _, k := range o.keys {
		v := o.vals[k]
		if inner, ok := v.(*obj); ok {
			v = cloneObj(inner)
		}
		c.set(k, v)
	}
	return c
}

// jsonEqual reports whether a and b are the same JSON value, object key order aside. Numbers are
// equal when their decimal values are (2 and 2.0, never 9007199254740993 and
// 9007199254740992): both sides are decoded with json.Number and compared exactly.
func jsonEqual(a, b any) bool {
	decode := func(v any) (any, bool) {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, false
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		var out any
		if d.Decode(&out) != nil {
			return nil, false
		}
		return out, true
	}
	x, ok := decode(a)
	if !ok {
		return false
	}
	y, ok := decode(b)
	return ok && sameJSON(x, y)
}

// sameJSON compares two values decoded with json.Number.
func sameJSON(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !sameJSON(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !sameJSON(x[i], y[i]) {
				return false
			}
		}
		return true
	case json.Number:
		y, ok := b.(json.Number)
		return ok && sameNumber(string(x), string(y))
	default:
		return a == b
	}
}

// sameNumber reports whether two JSON number texts have the same decimal value. An exponent
// beyond ±400 is compared as text (no stored row needs one; it would cost a huge big.Rat).
func sameNumber(a, b string) bool {
	if a == b {
		return true
	}
	rat := func(s string) (*big.Rat, bool) {
		if i := strings.IndexAny(s, "eE"); i >= 0 {
			if e, err := strconv.Atoi(strings.TrimPrefix(s[i+1:], "+")); err != nil || e > 400 || e < -400 {
				return nil, false
			}
		}
		return new(big.Rat).SetString(s)
	}
	x, ok := rat(a)
	if !ok {
		return false
	}
	y, ok := rat(b)
	return ok && x.Cmp(y) == 0
}
