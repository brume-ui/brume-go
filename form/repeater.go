package form

import (
	"math"
	"slices"
	"strings"
)

// Repeater is a list of rows stored as one JSON column (brume-laravel's JSON-mode repeater):
// rows declares each row's fields on a fresh row form, whose paths are relative to the row
// ("sku", not "lines.0.sku"). The label is required. Rows can be reordered; each row carries an
// identity, _brume: {key}, which the server matches rows by when it saves, never by position.
//
// A row may hold every field type and layout node, nested repeaters included, except a captcha.
// A field's When inside a row is judged against the row (Row paths). A field named _brume is
// refused. Default on the repeater itself does nothing: a new record starts with no rows.
//
// The column may be stored as a JSON string, []byte, or already decoded ([]any of objects).
func (f *Form) Repeater(name, label string, rows func(r *Form)) *Field {
	if label == "" {
		panic("brume: a repeater field needs a label (" + name + ")")
	}
	if rows == nil {
		panic("brume: Repeater needs a func that declares the row fields.")
	}
	row := New("")
	row.parent = f.root()
	rows(row)
	row.assertReservedFields()
	fld := newField("repeater", name, label)
	fld.schema.set("mode", "json").set("sortable", true)
	fld.rows = row
	return f.add(fld)
}

// Array is Repeater (Laravel's array()).
func (f *Form) Array(name, label string, rows func(r *Form)) *Field {
	return f.Repeater(name, label, rows)
}

// Table is a Repeater shown as a table (stacked cards on narrow screens): Repeater(...).Table().
func (f *Form) Table(name, label string, rows func(r *Form)) *Field {
	return f.Repeater(name, label, rows).Table()
}

// Table shows a repeater's rows as a table. Its rows hold plain fields only, one per column:
// no layout node, upload, editor, map, keyValue, list, nested repeater or listbox (when()
// branches are allowed; their group nodes are dropped).
func (fld *Field) Table() *Field {
	fld.only("Table", "repeater")
	fld.schema.set("layout", "table")
	fld.assertTableColumns()
	return fld
}

// Distinct refuses two rows with the same value at path, a row field's path (dotted for a field
// in an embeds block). It may be called for several paths.
func (fld *Field) Distinct(path string) *Field {
	fld.only("Distinct", "repeater")
	assertPath(path)
	v, _ := fld.schema.get("distinct")
	list, _ := v.([]string)
	fld.schema.set("distinct", append(slices.Clone(list), path))
	return fld
}

// rowCount sets a repeater's min or max (Repeater::min, Repeater::max).
func (fld *Field) rowCount(key string, n float64, negative string) {
	if n < 0 {
		panic("brume: " + negative)
	}
	if n != math.Trunc(n) {
		panic("brume: A repeater's row count must be a whole number.")
	}
	if n > math.MaxInt32 {
		panic("brume: A repeater's row count must be at most 2147483647.")
	}
	fld.schema.set(key, int(n))
}

// rowForm is the form each row of the repeater is declared on.
func (fld *Field) rowForm() *Form { return fld.rows }

// tableRefused are the field types a table column cannot be (Repeater::assertTableColumns).
var tableRefused = []string{"repeater", "relation", "upload", "richText", "markdown", "map", "keyValue", "list", "tree", "custom"}

// assertTableColumns panics unless a table repeater's row holds only direct plain fields, once
// its when() groups are dropped (Repeater::assertTableColumns). It runs at Table() and again
// when the form is checked and rendered.
func (fld *Field) assertTableColumns() {
	if l, _ := fld.schema.get("layout"); l != "table" {
		return
	}
	fld.rows.nodes = withoutGroups(fld.rows.nodes)
	for _, n := range fld.rows.nodes {
		c, ok := n.(*Field)
		if !ok || slices.Contains(tableRefused, c.typ) || c.isListbox() {
			panic("brume: A table repeater accepts only plain fields as columns.")
		}
	}
}

// withoutGroups is nodes with every when() group replaced by its children (FormNode::withoutGroups).
func withoutGroups(nodes []node) []node {
	var out []node
	for _, n := range nodes {
		if l, ok := n.(*layoutNode); ok && l.kind == "group" {
			out = append(out, withoutGroups(l.children)...)
			continue
		}
		out = append(out, n)
	}
	return out
}

// checkRepeater is the registry's repeater check: table columns, min not above max, and every
// distinct path a row field (DeclarationRegistry).
func (fld *Field) checkRepeater() {
	fld.assertTableColumns()
	lo, hasMin := fld.schema.get("min")
	hi, hasMax := fld.schema.get("max")
	if hasMin && hasMax && lo.(int) > hi.(int) {
		panic("brume: Repeater minimum exceeds maximum.")
	}
	v, _ := fld.schema.get("distinct")
	list, _ := v.([]string)
	for _, p := range list {
		if !slices.ContainsFunc(fld.rowForm().fields, func(c *Field) bool { return c.path() == p }) {
			panic("brume: Unknown distinct declaration: " + p)
		}
	}
}

// assertReservedFields panics on a row field whose path starts with _brume, the row identity
// (Form::assertReservedFields). Field paths already refuse _brume, so this is a second guard.
func (f *Form) assertReservedFields() {
	for _, fld := range f.root().fields {
		if p := fld.path(); strings.Split(p, ".")[0] == "_brume" {
			panic("brume: Reserved row field: " + p)
		}
	}
}

// rowNodesSchema is the repeater's nodes: the row form's nodes judged against the page record,
// then each row field's defaultValue re-derived from an empty row and moved last; a nested
// repeater gets none (Repeater::schemaFor).
func (fld *Field) rowNodesSchema(r render) ([]any, error) {
	fld.assertTableColumns()
	nodes, err := nodesSchema(fld.rows.nodes, r)
	if err != nil {
		return nil, err
	}
	if err := fld.rowDefaults(nodes, ""); err != nil {
		return nil, err
	}
	return nodes, nil
}

func (fld *Field) rowDefaults(nodes []any, prefix string) error {
	for _, n := range nodes {
		o, ok := n.(*obj)
		if !ok {
			continue
		}
		typ, _ := o.get("type")
		if typ == "field" {
			v, _ := o.get("field")
			def := v.(*obj)
			name, _ := def.get("name")
			child := fld.rows.fieldAt(prefix + name.(string))
			if child == nil || child.rows != nil {
				continue
			}
			value, err := child.valueFromJSON(map[string]any{})
			if err != nil {
				return err
			}
			if child.typ == "password" {
				value = nil // valueFromJson([]) of a password is null; its row value is still ""
			}
			def.del("defaultValue")
			if bounds, ok := value.(map[string]any); ok && child.isPair() {
				value = newObj().set("start", bounds["start"]).set("end", bounds["end"])
			}
			if value != nil {
				def.set("defaultValue", value)
			}
			continue
		}
		if children, ok := o.get("children"); ok {
			p := prefix
			if typ == "embeds" {
				name, _ := o.get("name")
				p += name.(string) + "."
			}
			if err := fld.rowDefaults(children.([]any), p); err != nil {
				return err
			}
			continue
		}
		if columns, ok := o.get("columns"); ok {
			for _, c := range columns.([]any) {
				children, _ := c.(*obj).get("children")
				if err := fld.rowDefaults(children.([]any), prefix); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// fieldAt is the field declared at path on this form, or nil.
func (f *Form) fieldAt(path string) *Field {
	for _, fld := range f.root().fields {
		if fld.path() == path {
			return fld
		}
	}
	return nil
}

// valueFromJSON is the field's value in a stored JSON row (Field::valueFromJson): the row's
// attribute, the declared default when the row lacks it, normalized for the type. A Value
// reader is ignored in rows. A two-bound field reads its two columns, a map its lat and lng; a
// password is always "" (never the stored hash).
func (fld *Field) valueFromJSON(row map[string]any) (any, error) {
	switch {
	case fld.typ == "password":
		return "", nil
	case fld.typ == "map":
		return mapPoint(dataGet(row, fld.startColumn), dataGet(row, fld.endColumn)), nil
	case fld.isPair():
		start, err := fld.normalize(dataGet(row, fld.startColumn))
		if err != nil {
			return nil, err
		}
		end, err := fld.normalize(dataGet(row, fld.endColumn))
		if err != nil {
			return nil, err
		}
		return map[string]any{"start": start, "end": end}, nil
	}
	v, ok := dataLookup(row, fld.columnName())
	if !ok {
		v = fld.def
	}
	return fld.normalize(v)
}

// dataLookup reads a dotted path through nested maps, ok false when a segment is missing.
func dataLookup(m map[string]any, path string) (any, bool) {
	var cur any = m
	for _, seg := range strings.Split(path, ".") {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = mm[seg]; !ok {
			return nil, false
		}
	}
	return cur, true
}
