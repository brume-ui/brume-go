package form

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/source"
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
	row.owner = fld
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

// HasMany makes a repeater's rows the child rows of the record in store (sqlsource.HasMany for
// a SQL table), as brume-laravel's relation(): each row is saved as a child, found again by its
// _brume.id, and a row removed from the list is removed from the store. The rows are sortable
// only with OrderColumn. The repeater must be declared on the page form with a plain name, its
// rows may not hold another relation, an upload, an editor with images or a remote field, and
// no row field may be the order column or one the store identifies rows by. A repeater without
// HasMany keeps its rows in its own JSON column.
func (fld *Field) HasMany(store source.ChildStore) *Field {
	fld.only("HasMany", "repeater")
	if strings.Contains(fld.name, ".") {
		panic("brume: Declare nested relations at their own row.")
	}
	if store == nil {
		panic("brume: HasMany needs a child store (" + fld.name + ").")
	}
	if fld.relKind != relJSON {
		panic("brume: A repeater takes one HasMany store (" + fld.name + ").")
	}
	fld.relKind, fld.store = relRepeater, store
	fld.schema.set("mode", "relation").set("sortable", fld.order != "")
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

// rowForm is the form each row of the repeater, or each selection of a relation picker, is
// declared on.
func (fld *Field) rowForm() *Form {
	if fld.selection != nil {
		return fld.selection
	}
	return fld.rows
}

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
	fld.checkRelationRepeater()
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

// checkRelationRepeater is the check of a HasMany repeater (G5b-R2 and Repeater::relation): it
// sits outside Embeds blocks, a nested parent must return saved child IDs, and
// none of its row fields is the order column or an identity column of its store.
func (fld *Field) checkRelationRepeater() {
	if fld.relation() != relRepeater {
		return
	}
	if owner := fld.form.owner; owner != nil {
		if owner.typ == "repeater" && owner.relation() == relJSON {
			panic(panicRelationInJSONRow)
		}
		if _, ok := owner.childStore().(source.ChildIDStore); !ok && !(owner.relation() == relBelongsTo && owner.relatedSource != nil) {
			panic(panicNestedRelations)
		}
	}
	if strings.Contains(fld.path(), ".") {
		// In an Embeds block the rows would sit in a JSON object.
		panic(panicRelationInJSONRow)
	}
	identity := fld.identityColumns()
	for _, col := range fld.extraColumns() {
		if col == fld.order || slices.Contains(identity, col) {
			panic(panicRelationAttributes)
		}
	}
	checkRelationRowTypes(fld.rows)
}

// assertReservedFields panics on a row field whose path starts with _brume, the row identity
// (Form::assertReservedFields). Field paths already refuse _brume, so this is a second guard.
func (f *Form) assertReservedFields() { f.assertReserved("_brume") }

// assertReserved panics on a row field whose path's first segment is one of names.
func (f *Form) assertReserved(names ...string) {
	for _, fld := range f.root().fields {
		if p := fld.path(); slices.Contains(names, strings.Split(p, ".")[0]) {
			panic("brume: Reserved row field: " + p)
		}
	}
}

// rowNodesSchema is the repeater's nodes: the row form's nodes judged against the page record,
// then each row field's defaultValue re-derived from an empty row and moved last; a nested
// repeater gets none (Repeater::schemaFor).
func (fld *Field) rowNodesSchema(r render) ([]any, error) {
	fld.assertTableColumns()
	if fld.relation() == relRepeater {
		// New relation rows get no defaults from the stored record (Repeater::schemaFor).
		r.rec, r.edit = nil, false
	}
	r.prefix += fld.path() + ".*."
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

// fillRows is a JSON repeater's rows as stored (Repeater::fillWithOriginal): value is the clean
// rows (each {_brume: {key}} and its clean values) of the repeater at path, a concrete path
// (items, items.0.lines). Each row is merged into the stored row with its key, which the row
// plan of the last ValidateSave read from the form's record: _brume first, then the stored
// row's keys in stored order with the values written over them, then new keys in declaration
// order. A row field absent from the clean row (not submitted, inactive, a nested repeater left
// out), a display field and an upload Archive did not store keep their stored values, and keys
// no field declares are kept. An upload Archive stored is written as Archive left it. Rows are
// in the submitted order; a legacy row gets its key stored.
func (f *Form) fillRows(fld *Field, value any, path string) ([]any, error) {
	rows, _ := value.([]any)
	out := make([]any, 0, len(rows))
	for i, item := range rows {
		row, _ := item.(map[string]any)
		identity, _ := row["_brume"].(map[string]any)
		key, _ := identity["key"].(string)
		rowPath := path + "." + strconv.Itoa(i)
		pr := f.rowPlan[rowPath]
		if pr == nil || pr.key != key {
			return nil, errors.New("brume: Fill has no row plan for " + rowPath + ": run ValidateSave on the form first")
		}
		carrier := cloneObj(pr.raw)
		if err := f.fillRow(fld.rows, row, carrier, pr); err != nil {
			return nil, err
		}
		stored := newObj().set("_brume", newObj().set("key", key))
		for _, k := range carrier.keys {
			if k != "_brume" {
				stored.set(k, carrier.vals[k])
			}
		}
		out = append(out, stored)
	}
	return out, nil
}

// fillRow writes the clean row's values over carrier, a copy of the planned row pr's stored row
// (WritesJsonRows::convertJsonRow): each row field present in row, in declaration order, as Fill
// writes it at the root but with lists and objects as JSON values; a nested repeater recurses.
func (f *Form) fillRow(rows *Form, row map[string]any, carrier *obj, pr *plannedRow) error {
	stored := source.Record(pr.stored)
	for _, child := range rows.root().fields {
		if child.typ == "display" || !present(row, child.path()) {
			continue
		}
		v, _ := lookup(row, child.path())
		if child.typ == "upload" {
			// Only what Archive stored is written: a list, or an item with its extra, as a JSON value.
			a, ok := v.(archived)
			if !ok {
				continue
			}
			v := a.value
			if s, ok := v.(string); ok && (child.multiple() || child.extra != nil) {
				if decoded, err := decodeOrdered(s); err == nil {
					v = decoded
				}
			}
			objSet(carrier, child.columnName(), v)
			continue
		}
		if child.typ == "relation" {
			picked, err := f.fillPickerAt(child, v, pr.path+"."+child.path(), stored)
			if err != nil {
				return err
			}
			objSet(carrier, child.columnName(), picked)
			continue
		}
		if child.rows != nil {
			nested, err := f.fillRows(child, v, pr.path+"."+child.path())
			if err != nil {
				return err
			}
			objSet(carrier, child.columnName(), nested)
			continue
		}
		columns := source.Record{}
		if err := child.fillIn(stored, columns, v, true); err != nil {
			return wrapFieldErr(err, pr.path+"."+child.path())
		}
		// In the field's column order, so new keys are added as Laravel's fill sets them.
		for _, c := range child.columns() {
			column, _, _ := strings.Cut(c, ".")
			cv, ok := columns[column]
			if !ok {
				continue
			}
			delete(columns, column)
			if e, ok := cv.(*embedded); ok {
				for i, p := range e.paths {
					objSet(carrier, column+"."+p, e.values[i])
				}
				continue
			}
			carrier.set(column, cv)
		}
	}
	return nil
}

// decodedColumn is a record column holding JSON as a decoded value: a JSON string or []byte
// decoded, an already decoded value as is; nil for none, "" and text that is not JSON.
func decodedColumn(rec source.Record, column string) any {
	v := rec[column]
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	if s, ok := v.(string); ok {
		decoded, err := decodeOrdered(s)
		if err != nil {
			return nil
		}
		return decoded
	}
	return v
}
