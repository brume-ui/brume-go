package form

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/source"
)

// relationKind is how a relation container stores its rows.
type relationKind int

const (
	relJSON      relationKind = iota // the field's own JSON column: a picker without a store, a JSON repeater
	relBelongsTo                     // a picker writing the selected id to a root column (BelongsTo)
	relPivot                         // a picker over a link table (Pivot)
	relDirect                        // a picker moving the selected rows to the parent (Direct)
	relRepeater                      // a repeater whose rows are child rows (HasMany)
)

// relation is how the field's rows or selections are stored.
func (fld *Field) relation() relationKind { return fld.relKind }

// childStore is the store of a Pivot or Direct picker (or a HasMany repeater); nil otherwise.
func (fld *Field) childStore() source.ChildStore { return fld.store }

// orderColumn is the column OrderColumn names; "" without one.
func (fld *Field) orderColumn() string { return fld.order }

// pickerMultiple reports whether a relation picker takes several selections (Multiple).
func (fld *Field) pickerMultiple() bool {
	m, _ := fld.schema.get("multiple")
	return m == true
}

// The declaration panics of relation pickers (brume-laravel's texts, and rulings G5b-R2 and R4).
const (
	panicPickerJSONOrder      = "brume: associateBy, orderColumn and restoreRemoved require a picker relation; JSON selections keep their submitted order."
	panicPickerOrdering       = "brume: Picker ordering requires multiple owned intermediary or pivot selections."
	panicPickerOrderIdentity  = "brume: Picker ordering cannot replace relation identity."
	panicPickerOrderExtra     = "brume: Picker ordering is metadata, not an editable extra."
	panicPivotIdentity        = "brume: Pivot identity and timestamps cannot be editable extras."
	panicBelongsToMultiple    = "brume: BelongsTo picker requires multiple(false)."
	panicRelationInJSONRow    = "brume: An Eloquent relation requires a model owner, not a JSON row."
	panicNestedRelations      = "brume: nested relations are not supported yet"
	panicExtrasOnSourceRows   = "brume: BelongsTo extras require an explicit writable source"
	panicRelationAttributes   = "brume: Relation identity and ordering attributes cannot be editable row fields."
	panicRelationRowFieldType = "brume: %s fields inside relation rows are not supported yet"
)

// RelationPicker chooses rows of options, searched page by page through the form's options
// endpoint, as brume-laravel's relationPicker. The value is a list of selections, each
// {"id": "<the row's key>"} plus its Extra fields; Multiple(false) makes it one selection or null.
// options may show Column values beside each choice.
//
// Where the selections are stored:
//   - by default (JSON mode), in the field's own column as a JSON list of {id, ...extras}
//     (one object or null with Multiple(false));
//   - BelongsTo(column): the selected id in a column of the record (Multiple(false) only);
//   - Pivot(store): one link row per selection, its extras on the link row, ordered by
//     OrderColumn when one is declared;
//   - Direct(store): the selected rows themselves point at the record.
//
// Extra declares fields edited per selection (BelongsTo needs a scoped writable source); they may not be
// named id or _brume, nor hold uploads, editor images, remote options or another picker. A
// relation picker is declared on the page form, not inside repeater rows, and cannot be in an
// action form or quick create.
func (f *Form) RelationPicker(name, label string, options *source.OptionSource) *Field {
	if options == nil {
		panic("brume: A relation picker needs an option source (" + name + ").")
	}
	fld := newField("relation", name, label)
	fld.schema.set("multiple", true)
	fld.remote = options
	row := New("")
	row.parent = f.root()
	row.owner = fld
	fld.selection = row
	return f.add(fld)
}

// Multiple sets whether a relation picker takes several selections (true by default).
func (fld *Field) Multiple(on bool) *Field {
	fld.only("Multiple", "relation")
	fld.schema.set("multiple", on)
	return fld
}

// relationColumn matches a column name a relation builder takes (OptionSource::assertAttribute).
var relationColumn = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func assertRelationColumn(column string) {
	if !relationColumn.MatchString(column) {
		panic(`brume: Option attributes must be column identifiers ("` + column + `").`)
	}
}

// BelongsTo stores a relation picker's selection in column, a column of the record holding the
// selected row's key (a belongsTo relation). It needs Multiple(false). For Extra pass a scoped writable source sharing the save transaction.
func (fld *Field) BelongsTo(column string, writable ...source.DataSource) *Field {
	if len(writable) > 1 {
		panic("brume: expected one writable source")
	}
	if len(writable) == 1 {
		fld.relatedSource = writable[0]
	}
	fld.only("BelongsTo", "relation")
	assertRelationColumn(column)
	fld.setRelation(relBelongsTo, nil, "BelongsTo")
	fld.belongsTo = column
	return fld
}

// Pivot stores a relation picker's selections as link rows in store (sqlsource.Pivot for a SQL
// table), one per selected id, each with the picker's Extra fields. OrderColumn writes each
// selection's position there.
func (fld *Field) Pivot(store source.ChildStore) *Field {
	fld.only("Pivot", "relation")
	fld.setRelation(relPivot, store, "Pivot")
	return fld
}

// Direct stores a relation picker's selections in the selected rows themselves (sqlsource.Direct:
// a foreign key to the record), moving a selected row from any other parent. Extras cannot write identity columns.
func (fld *Field) Direct(store source.ChildStore) *Field {
	fld.only("Direct", "relation")
	fld.setRelation(relDirect, store, "Direct")
	return fld
}

func (fld *Field) setRelation(kind relationKind, store source.ChildStore, method string) {
	if fld.relKind != relJSON {
		panic("brume: A relation picker takes one of BelongsTo, Pivot or Direct (" + fld.name + ").")
	}
	if kind != relBelongsTo && store == nil {
		panic("brume: " + method + " needs a child store (" + fld.name + ").")
	}
	fld.relKind, fld.store = kind, store
}

// OrderColumn writes each selection's 0-based position to column on its link row and reads the
// selections in that order: a relation picker with Multiple(true) and Pivot, or a HasMany
// repeater, whose rows then are sortable and get their 0-based position there. The column may be
// neither the store's identity nor an Extra field's column. Any other use panics when the form
// is checked, whatever the order of the builder calls.
func (fld *Field) OrderColumn(column string) *Field {
	fld.only("OrderColumn", "relation", "repeater")
	assertRelationColumn(column)
	fld.order = column
	if fld.typ == "repeater" {
		fld.schema.set("sortable", true)
	}
	return fld
}

// pickerExtra declares a relation picker's per-selection fields (RelationPicker::extra).
func (fld *Field) pickerExtra(fields func(f *Form)) *Field {
	fields(fld.selection)
	fld.selection.assertReserved("id", "_brume")
	return fld
}

// identityColumns are the columns of the field's store that identify a row, when it says.
func (fld *Field) identityColumns() []string {
	if id, ok := fld.store.(source.ChildIdentity); ok {
		return id.IdentityColumns()
	}
	return nil
}

// extraColumns are the first segments of every column the picker's Extra fields write.
func (fld *Field) extraColumns() []string {
	var out []string
	for _, c := range fld.rowForm().root().fields {
		for _, col := range c.columns() {
			first, _, _ := strings.Cut(col, ".")
			out = append(out, first)
		}
	}
	return out
}

// checkPicker is the registry's relation picker check (DeclarationRegistry, RelationPicker::
// relationship and rulings G5b-R2 and R4): a picker in a JSON row or picker extras is refused,
// a BelongsTo, Pivot or Direct picker in an Embeds block too (a JSON picker may sit there, its
// selections a list in the block's object), and so is a repeater in picker extras (ruling T2-c).
func (fld *Field) checkPicker() {
	if owner := fld.form.owner; owner != nil {
		if owner.typ == "repeater" && owner.relation() == relJSON && fld.relKind != relJSON {
			panic(panicRelationInJSONRow)
		}
		_, hasIDs := owner.childStore().(source.ChildIDStore)
		modelOwner := (owner.relation() == relBelongsTo && owner.relatedSource != nil) || (hasIDs && owner.relation() != relJSON)
		embedded := owner.typ == "repeater" && owner.relation() == relJSON && fld.relKind == relJSON
		if !embedded && !(modelOwner && (fld.relKind == relPivot || fld.relKind == relDirect)) {
			panic(panicNestedRelations)
		}
	}
	if fld.relKind != relJSON && strings.Contains(fld.path(), ".") {
		// In an Embeds block (or under a dotted name) the picker's value sits in a JSON object.
		panic(panicRelationInJSONRow)
	}
	if fld.relKind == relBelongsTo && fld.pickerMultiple() {
		panic(panicBelongsToMultiple)
	}
	extras := fld.selection.root().fields
	if fld.relKind == relBelongsTo && len(extras) > 0 {
		if fld.relatedSource == nil {
			panic(panicExtrasOnSourceRows)
		}
		for _, col := range fld.extraColumns() {
			if col == fld.relatedSource.Key().Field || col == "id" {
				panic(panicRelationAttributes)
			}
		}
	}
	if fld.relKind == relPivot || fld.relKind == relDirect {
		identity := fld.identityColumns()
		for _, col := range fld.extraColumns() {
			if fld.relKind == relDirect && (len(identity) == 0 || col == "id" || slices.Contains(identity, col)) {
				panic(panicRelationAttributes)
			}
			if slices.Contains(identity, col) {
				panic(panicPivotIdentity)
			}
		}
	}
	for _, c := range extras {
		if c.rows != nil && fld.relKind == relJSON {
			// A JSON repeater in picker extras (ruling T2-c); a relation repeater panics the same.
			panic(panicNestedRelations)
		}
	}
	checkRelationRowTypes(fld.selection)
}

// checkRelationRowTypes refuses what relation rows (a repeater's or a picker's extras) cannot
// hold. Upload and remote support depend on the owning relation type. A relation
// container inside is refused by its own check.
func checkRelationRowTypes(form *Form) {
	for _, c := range form.root().fields {
		switch {
		case c.typ == "relation" || c.relation() == relRepeater:
			continue
		case c.typ == "upload" && (form.owner == nil || form.owner.relation() == relJSON):
			panic(fmt.Sprintf(panicRelationRowFieldType, "upload"))
		case c.isEditor() && c.images.on && (form.owner == nil || form.owner.relation() == relJSON):
			panic(fmt.Sprintf(panicRelationRowFieldType, c.typ))
		case c.remote != nil && (form.owner == nil || form.owner.relation() == relJSON):
			panic(fmt.Sprintf(panicRelationRowFieldType, "remote"))
		case c.unique && c.uniqueSource == nil:
			// Unique looks in the page's source, not the relation's table (fix round 1).
			panic("brume: unique fields inside relation rows are not supported yet")
		}
		if rf := c.rowForm(); rf != nil {
			checkRelationRowTypes(rf)
		}
	}
}

// checkOrderColumn is the OrderColumn check (ruling P1): a relation picker needs Multiple(true)
// and Pivot, and its order column must be neither identity nor an Extra field's column; a
// repeater needs HasMany.
func (fld *Field) checkOrderColumn() {
	if fld.order == "" {
		return
	}
	if fld.typ == "repeater" {
		if fld.relation() != relRepeater {
			panic("brume: OrderColumn requires a HasMany repeater or a multiple Pivot picker (" + fld.name + ").")
		}
		return // its row fields are checked with the repeater (checkRelationRepeater)
	}
	if fld.relKind == relJSON {
		panic(panicPickerJSONOrder)
	}
	if fld.relKind != relPivot || !fld.pickerMultiple() {
		panic(panicPickerOrdering)
	}
	if slices.Contains(fld.identityColumns(), fld.order) {
		panic(panicPickerOrderIdentity)
	}
	if slices.Contains(fld.extraColumns(), fld.order) {
		panic(panicPickerOrderExtra)
	}
}

// storedPickerError is a stored JSON picker value Go cannot read, a 500, with brume-laravel's
// text: the stored text is never in the error.
type storedPickerError string

func (e storedPickerError) Error() string { return string(e) }

var (
	errStoredPickerJSON     = errors.New("brume: stored picker selections are not valid JSON")
	errStoredPickerRows     = storedPickerError("brume: Stored picker selections must be a list of objects.")
	errStoredPickerIdentity = storedPickerError("brume: Invalid stored picker selection identity.")
)

// pickerSelections is a JSON picker's stored selections (RelationPicker::jsonRows): stored may be
// nil or "" (none), a JSON string or []byte, or a decoded value; with multiple a list of objects,
// else one object. Each selection is returned with its id a non-empty string (an integer id is
// stringified); a selection without one, or a repeated id, is errStoredPickerIdentity.
func pickerSelections(stored any, multiple bool) ([]map[string]any, error) {
	if b, ok := stored.([]byte); ok {
		stored = string(b)
	}
	if s, ok := stored.(string); ok {
		if s == "" {
			stored = nil
		} else {
			decoded, err := decodeOrdered(s)
			if err != nil {
				return nil, errStoredPickerJSON
			}
			stored = decoded
		}
	}
	stored = plain(stored)
	if stored == nil {
		return []map[string]any{}, nil
	}
	var items []any
	switch x := stored.(type) {
	case []any:
		items = x
	case []map[string]any:
		for _, m := range x {
			items = append(items, m)
		}
	default:
		if multiple {
			return nil, errStoredPickerRows
		}
	}
	if !multiple {
		items = []any{stored}
	}
	out := make([]map[string]any, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		row, _ := item.(map[string]any)
		id, ok := selectionID(row["id"])
		if !ok || seen[id] {
			return nil, errStoredPickerIdentity
		}
		seen[id] = true
		r := maps.Clone(row)
		r["id"] = id
		out = append(out, r)
	}
	return out, nil
}

// selectionID is a stored selection id as a string: a non-empty string, or an integer.
func selectionID(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, x != ""
	case json.Number:
		s := string(x)
		if strings.ContainsAny(s, ".eE") {
			return "", false
		}
		if _, err := strconv.ParseInt(s, 10, 64); err != nil {
			return "", false
		}
		return s, true
	case float64:
		// A host's encoding/json decoding of an integer id.
		if x != math.Trunc(x) || math.Abs(x) >= 1<<53 {
			return "", false
		}
		return strconv.FormatInt(int64(x), 10), true
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return phpval.String(x), true
	}
	return "", false
}

// pickerSelection is one selection a picker reads: its id and its stored row, a JSON selection's
// object (JSON mode) or the store's row (Pivot, Direct); both nil for a selection not stored.
type pickerSelection struct {
	id   string
	json map[string]any
	rec  source.Record
}

// storedSelections are a relation picker's stored selections for the snapshot's record, in
// order; none on create. A Pivot or Direct picker reads its store for the record's key.
func (s *snapshot) storedSelections(fld *Field) ([]pickerSelection, error) {
	if s.rec == nil {
		return nil, nil
	}
	switch fld.relKind {
	case relBelongsTo:
		v := recordGet(s.rec, fld.belongsTo)
		if b, ok := v.([]byte); ok {
			v = string(b)
		}
		if v == nil || v == "" {
			return nil, nil
		}
		sel := pickerSelection{id: phpval.String(v)}
		if fld.relatedSource != nil && len(fld.extraColumns()) > 0 {
			ctx := s.env.Context
			if ctx == nil {
				ctx = context.Background()
			}
			rec, err := fld.relatedSource.Find(ctx, sel.id)
			if err != nil {
				return nil, err
			}
			sel.rec = rec
		}
		return []pickerSelection{sel}, nil
	case relPivot, relDirect:
		ctx := s.env.Context
		if ctx == nil {
			ctx = context.Background()
		}
		children, err := fld.childStore().Children(ctx, *s.recordKey, fld.orderColumn())
		if err != nil {
			return nil, err
		}
		out := make([]pickerSelection, len(children))
		seen := map[string]bool{}
		for i, c := range children {
			// A store answering an empty or repeated id is a 500, never a client error.
			if c.ID == "" || seen[c.ID] {
				return nil, errStoredPickerIdentity
			}
			seen[c.ID] = true
			rec := c.Values
			if rec == nil {
				rec = source.Record{}
			}
			out[i] = pickerSelection{id: c.ID, rec: rec}
		}
		return out, nil
	}
	var stored any
	if fld.value != nil {
		stored = fld.value(s.rec)
	} else {
		stored = recordGet(s.rec, fld.columnName())
	}
	rows, err := pickerSelections(stored, fld.pickerMultiple())
	if err != nil {
		return nil, err
	}
	out := make([]pickerSelection, len(rows))
	for i, row := range rows {
		out[i] = pickerSelection{id: row["id"].(string), json: row}
	}
	return out, nil
}

// picker is a relation picker's value (FormSnapshot::value): each stored selection as {id, its
// Extra fields}, in a list, or with Multiple(false) the first selection or nil.
func (s *snapshot) picker(fld *Field) (any, error) {
	sels, err := s.storedSelections(fld)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, sel := range sels {
		values, err := s.selection(fld, sel)
		if err != nil {
			return nil, err
		}
		v := newObj().set("id", sel.id)
		for _, k := range values.keys {
			v.set(k, values.vals[k])
		}
		out = append(out, v)
	}
	if !fld.pickerMultiple() {
		if len(out) == 0 {
			return nil, nil
		}
		return out[0], nil
	}
	return out, nil
}

// selection is one selection's Extra values, and its rowFields entry (the row {path, key: id,
// id}): a JSON selection's fields read from its object (their defaults when it is not stored),
// judged against the page record; a Pivot selection's from its link row (their defaults when it
// is not stored), judged against that row.
func (s *snapshot) selection(fld *Field, sel pickerSelection) (*obj, error) {
	template := fld.path()
	if s.pickerPath != "" {
		template = s.pickerPath
	}
	chain := append(slices.Clone(s.pickerParents), rowRef{Path: template, Key: sel.id, ID: sel.id})
	childTemplate := template + "."
	if fld.pickerMultiple() {
		childTemplate = template + ".*."
	}
	inJSON := fld.relKind == relJSON
	callback := sel.rec
	if inJSON {
		callback = s.rec
	}
	values, caps := newObj(), newObj()
	for _, child := range fld.selection.root().fields {
		rules := []any{}
		if child.isEditable(callback) {
			rules = append(rules, child.clientRules(s.locale)...)
		}
		caps.set(child.path(), newObj().set("readOnly", child.isReadOnly(callback)).set("rules", rules))
		var v any
		var err error
		switch {
		case child.typ == "relation":
			sub := *s
			sub.rec, sub.recordKey = sel.rec, &sel.id
			sub.pickerPath, sub.pickerParents = childTemplate+child.path(), chain
			v, err = sub.picker(child)
			s.rowFields = sub.rowFields
		case child.typ == "upload":
			v, err = child.uploadValue(sel.rec, s.env)
		case child.relation() == relRepeater:
			v, err = s.childRows(child, &sel.id, childTemplate+child.path(), chain)
		case child.rows != nil:
			var stored any
			if inJSON {
				stored = dataGet(sel.json, child.columnName())
			} else if sel.rec != nil {
				stored = recordGet(sel.rec, child.columnName())
			}
			v, err = s.rows(child, stored, childTemplate+child.path(), chain, callback)
		case inJSON:
			row := sel.json
			if row == nil {
				row = map[string]any{}
			}
			v, err = child.valueFromJSON(row)
		default:
			v, err = child.valueFor(sel.rec)
		}
		if err != nil {
			return nil, wrapFieldErr(err, template+"."+child.path())
		}
		objSet(values, child.path(), v)
	}
	b, err := json.Marshal(chain)
	if err != nil {
		return nil, err
	}
	if s.contexts[string(b)] {
		return nil, duplicateRowContext{}
	}
	s.contexts[string(b)] = true
	s.rowFields = append(s.rowFields, newObj().set("row", chain).set("fields", caps))
	return values, nil
}

// pickerResponse is the options answer of a relation picker (OptionSource::response with
// $picker): each item with its Column values and the top-level columns, when the source declares
// any; a lookup of a picker with Extra fields gives each item its authority.
func (f *Form) pickerResponse(ctx context.Context, env Env, fld *Field, items []source.OptionItem, pg, perPage int, more bool, owner *snapshot) (map[string]any, error) {
	out := optionsResponse(items, pg, perPage, more)
	data := out["data"].([]map[string]any)
	if sections := fld.remote.Sections(); len(sections) > 0 {
		list := make([]map[string]string, len(sections))
		for i, s := range sections {
			list[i] = map[string]string{"key": s.Field, "label": s.Label}
		}
		out["sections"] = list
	}
	if columns := fld.remote.Columns(); len(columns) > 0 {
		list := make([]map[string]any, len(columns))
		for i, c := range columns {
			list[i] = map[string]any{"key": c.Field, "label": c.Label}
		}
		out["columns"] = list
		for i, it := range items {
			data[i]["columns"] = it.Columns
		}
	}
	if owner == nil || len(fld.selection.root().fields) == 0 {
		return out, nil
	}
	authority, err := f.pickerAuthority(ctx, owner, fld, items)
	if err != nil {
		return nil, err
	}
	for i := range data {
		data[i]["authority"] = authority[i]
	}
	return out, nil
}

// pickerAuthority is each looked-up item's authority (FormOptionContext::pickerAuthority):
// {values, rowFields} of the selection it would be, the stored one when the item is a current
// selection of the form's record, else a new one (the Extra fields' defaults).
func (f *Form) pickerAuthority(ctx context.Context, owner *snapshot, fld *Field, items []source.OptionItem) ([]*obj, error) {
	owner.env.Context = ctx
	stored, err := owner.storedSelections(fld)
	if err != nil {
		return nil, wrapFieldErr(err, fld.path())
	}
	byID := map[string]pickerSelection{}
	for _, sel := range stored {
		if _, dup := byID[sel.id]; !dup {
			byID[sel.id] = sel
		}
	}
	out := make([]*obj, len(items))
	for i, it := range items {
		sel, ok := byID[it.Value]
		if !ok {
			sel = pickerSelection{id: it.Value}
			if fld.relatedSource != nil {
				sel.rec, err = fld.relatedSource.Find(ctx, it.Value)
				if err != nil {
					return nil, err
				}
			}
		}
		snap := *owner
		values, err := snap.selection(fld, sel)
		if err != nil {
			return nil, err
		}
		a := newObj().set("values", values)
		if len(snap.rowFields) > 0 {
			a.set("rowFields", snap.rowFields)
		}
		out[i] = a
	}
	return out, nil
}
