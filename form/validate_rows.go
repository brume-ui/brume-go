package form

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/source"
)

// The rows of a JSON repeater, as a save judges them (brume-laravel's RelationPlanner, ruling
// G5a-R1). Each repeater of a scope gets its rows planned once per validation (plannedRows): the
// submitted rows when the repeater is editable, taken and submitted, else the stored ones. Every
// planned row gets its own scope (child), a validation of the row form over the row's values, so
// conditions, rules and after hooks run in a row as they do at the root. Rows are judged only
// once the scope holding the repeater has passed (judgeRows).

// plannedRow is one JSON repeater row as a save judges it (RelationPlanner's prepared node).
type plannedRow struct {
	writes    map[string]any // relation columns, updated with archived file paths
	path      string         // concrete: items.0, items.0.lines.3
	template  string         // the repeater's template: items, items.*.lines
	index     int            // the row's position in its repeater
	chain     []rowRef       // outermost first, this row's own link last
	key       string         // _brume.key
	stored    map[string]any // the stored row with this key (_brume included); empty for a new row
	raw       *obj           // stored in stored key order: the row Fill merges into (empty for a new row)
	submitted map[string]any // the row judged, without _brume (the stored one's when not taken)

	// Relation containers (relation_validate.go). id is a relation row's matched child id ("" for
	// a new row) or a selection's id; exists reports that it names a stored child or selection.
	// A model row (a HasMany row, a Pivot, Direct or BelongsTo selection) is a record, not a JSON
	// row: its fields read their stored values from rec (nil for a new row) as the page reads a
	// record's (valueFor), and are judged against it; stored is rec as a map.
	id     string
	exists bool
	model  bool
	rec    source.Record
}

// rowsPlan is a repeater's planned rows. shape is where a malformed submission is reported,
// relative to the scope ("items", "items.2"); "" when there is none. Rows with a malformed or
// repeated identity are left out of rows.
type rowsPlan struct {
	rows    []*plannedRow
	byIndex map[string]*plannedRow // the rows by their index as a path segment
	shape   string
	// A relation container's stored children or selections, in stored order, and whether its
	// rows are the submitted ones (it is editable, taken and submitted).
	existing []source.Child
	taken    bool
}

// maxRowKey is the longest _brume.key a row may carry, in bytes.
const maxRowKey = 512

// invalidGraph is RelationPlanner's untranslated refusal.
const invalidGraph = "Invalid relation graph."

// plannedRows plans fld's rows (RelationPlanner::prepareCollection), once per scope: a relation
// container's with plannedChildren or plannedSelections, a JSON repeater's with plannedJSONRows,
// as follows. The stored rows are read from the record (a root repeater) or the stored row (a
// nested one) and hydrated; storage Go cannot read is an error (a 500). The rows judged are the submitted ones when the repeater is
// editable, in editable repeaters, taken and submitted; otherwise the stored ones, so a read-only
// or inactive repeater never uses request identities. Each submitted row must be an object whose
// _brume is exactly {key}, the key a string of 1 to 512 bytes not used by an earlier row. The
// stored row with the same key is the row's stored row.
func (vd *validation) plannedRows(fld *Field) (*rowsPlan, error) {
	if p, ok := vd.rowPlans[fld]; ok {
		return p, nil
	}
	var plan *rowsPlan
	var err error
	switch {
	case fld.typ == "relation":
		plan, err = vd.plannedSelections(fld)
	case fld.relation() == relRepeater:
		plan, err = vd.plannedChildren(fld)
	default:
		plan, err = vd.plannedJSONRows(fld)
	}
	if err != nil {
		return nil, err
	}
	vd.rowPlans[fld] = plan
	return plan, nil
}

// plannedJSONRows is plannedRows of a JSON repeater.
func (vd *validation) plannedJSONRows(fld *Field) (*rowsPlan, error) {
	template := vd.templatePrefix + fld.path()
	var stored any
	var ancestors []rowRef
	switch {
	case vd.row != nil:
		stored = objLookup(vd.row.raw, fld.columnName())
		ancestors = vd.row.chain
	case vd.rec != nil && fld.value != nil:
		stored = fld.value(vd.rec)
	case vd.rec != nil:
		stored = storedAt(vd.rec, fld.columnName())
	}
	storedRows, err := hydrateOrdered(stored, vd.form, vd.top.recordKey, template, ancestors)
	if err != nil {
		return nil, wrapFieldErr(err, template)
	}
	byKey := map[string]*obj{}
	var raw any
	fromStorage := make([]any, len(storedRows))
	for i, row := range storedRows {
		byKey[row.vals["_brume"].(*obj).vals["key"].(string)] = row
		fromStorage[i] = plain(row)
	}
	raw = fromStorage
	if !vd.locked && fld.isEditable(vd.rec) {
		taken, err := vd.isTaken(fld)
		if err != nil {
			return nil, err
		}
		if submitted, ok := lookup(vd.values, fld.path()); ok && taken {
			raw = submitted
			vd.top.sources[rowsKey(template, ancestors)] = true
		}
	}

	plan := &rowsPlan{byIndex: map[string]*plannedRow{}}
	var items []any
	switch x := raw.(type) {
	case nil:
	case []any:
		items = x
	case map[string]any:
		if len(x) > 0 {
			plan.shape = fld.path()
		}
	default:
		plan.shape = fld.path()
	}
	seen := map[string]bool{}
	for i, item := range items {
		relative := fld.path() + "." + strconv.Itoa(i)
		row, ok := item.(map[string]any)
		if !ok {
			plan.shape = relative
			continue
		}
		identity, ok := row["_brume"].(map[string]any)
		key, isString := identity["key"].(string)
		if !ok || len(identity) != 1 || !isString || key == "" || len(key) > maxRowKey || seen[key] {
			// RelationPlanner keeps the last malformed row's path.
			plan.shape = relative
			continue
		}
		seen[key] = true
		input := map[string]any{}
		for k, v := range row {
			if k != "_brume" {
				input[k] = cloneJSON(v)
			}
		}
		matched := byKey[key]
		if matched == nil {
			matched = newObj()
		}
		path := relative
		if vd.row != nil {
			path = vd.row.path + "." + relative
		}
		pr := &plannedRow{
			path: path, template: template, index: i, key: key, submitted: input,
			stored: plain(matched).(map[string]any), raw: matched,
			chain: append(slices.Clone(ancestors), rowRef{Path: template, Key: key}),
		}
		plan.rows = append(plan.rows, pr)
		plan.byIndex[strconv.Itoa(i)] = pr
		vd.top.plan[path] = pr
	}
	return plan, nil
}

// child is the scope of row r of the repeater or relation picker fld of this scope, made the
// first time it is needed: the row form judged over a copy of the row's values against the page
// record (a model row's: against its own record, nil for a new one).
func (vd *validation) child(r *plannedRow, fld *Field) *validation {
	if c, ok := vd.top.children[r]; ok {
		return c
	}
	rec := vd.rec
	if r.model {
		rec = r.rec
	}
	c := &validation{
		ctx: vd.ctx, env: vd.env, form: fld.rowForm(), rec: rec, planner: vd.planner,
		values:         cloneJSON(r.submitted).(map[string]any),
		controllers:    vd.controllers,
		top:            vd.top,
		row:            r,
		locked:         vd.locked || !fld.isEditable(vd.rec),
		templatePrefix: fld.rowPrefix(r.template),
	}
	c.prepare()
	vd.top.children[r] = c
	return c
}

// walk calls fn with the scope and field at path, a concrete path from this scope (meta.color,
// items.0.name, items.1.lines.0.qty); a "*" row segment visits every row. A path that names no
// field, or a row that is not there, visits nothing.
func (vd *validation) walk(path string, fn func(scope *validation, fld *Field) error) error {
	for _, fld := range vd.form.fields {
		p := fld.path()
		if path == p {
			return fn(vd, fld)
		}
		if fld.rowForm() == nil || !strings.HasPrefix(path, p+".") {
			continue
		}
		plan, err := vd.plannedRows(fld)
		if err != nil {
			return err
		}
		if fld.singleSelection() {
			// A Multiple(false) picker's selection has no index segment: owner.note.
			if len(plan.rows) > 0 {
				return vd.child(plan.rows[0], fld).walk(path[len(p)+1:], fn)
			}
			return nil
		}
		index, rest, ok := strings.Cut(path[len(p)+1:], ".")
		if !ok {
			continue
		}
		if index != "*" {
			if r := plan.byIndex[index]; r != nil {
				return vd.child(r, fld).walk(rest, fn)
			}
			return nil
		}
		for _, r := range plan.rows {
			if err := vd.child(r, fld).walk(rest, fn); err != nil {
				return err
			}
		}
		return nil
	}
	return nil
}

// judgeRows is the rows of the active, submitted repeater or relation picker fld once its scope
// has passed (RelationPlanner::validateNode's collections callback): a malformed submission
// refuses the path the plan reports; else each row is judged in turn and the first one refused
// is the answer, its messages keyed under the row (items.1.name, a Multiple(false) picker's under
// the field: owner.note); else each Distinct path refuses the first row repeating an earlier
// row's value (a missing, null or "" value is skipped). Those two refusals are the untranslated
// "Invalid relation graph.". The clean rows are each the row's identity and its clean values: a
// JSON row's {_brume: {key}}, a relation row's {_brume: {key, id}} (id when it names a child), a
// selection's {id}. A Multiple(false) picker's value is its one selection or nil.
func (vd *validation) judgeRows(fld *Field) (any, *errorList, error) {
	plan, err := vd.plannedRows(fld)
	if err != nil {
		return nil, nil, err
	}
	if plan.shape != "" {
		return nil, refusal(plan.shape, invalidGraph), nil
	}
	rows := []any{}
	for _, r := range plan.rows {
		clean, errs, err := vd.child(r, fld).judge()
		if err != nil {
			return nil, nil, err
		}
		if errs != nil {
			at := fld.path()
			if !fld.singleSelection() {
				at += "." + strconv.Itoa(r.index)
			}
			return nil, errs.under(at), nil
		}
		row := map[string]any{}
		switch {
		case fld.typ == "relation":
			row["id"] = r.id
		case r.id != "":
			row["_brume"] = map[string]any{"key": r.key, "id": r.id}
		default:
			row["_brume"] = map[string]any{"key": r.key}
		}
		for k, v := range clean {
			row[k] = v
		}
		rows = append(rows, row)
	}
	for _, d := range distinctPaths(fld) {
		child := fld.rowForm().fieldAt(d)
		seen := map[string]bool{}
		for i, row := range rows {
			v, ok := dataLookup(row.(map[string]any), d)
			if !ok || v == nil || v == "" {
				continue
			}
			_, canon := canonical(child, v)
			b, err := json.Marshal(canon)
			if err != nil {
				return nil, nil, err
			}
			if seen[string(b)] {
				return nil, refusal(fld.path()+"."+strconv.Itoa(i)+"."+d, invalidGraph), nil
			}
			seen[string(b)] = true
		}
	}
	if fld.singleSelection() {
		if len(rows) == 0 {
			return nil, nil, nil
		}
		return rows[0], nil, nil
	}
	return rows, nil, nil
}

// distinctPaths are the row paths a repeater's Distinct names, in order.
func distinctPaths(fld *Field) []string {
	v, _ := fld.schema.get("distinct")
	list, _ := v.([]string)
	return list
}

// keepStored puts back into a row's clean values the stored value of each row field that is not
// active (inactive or not editable) when the stored row has it (FormValidator, for a JSON row):
// a forged value of a hidden cell is never written, and the stored one stays. A two-bound field
// and a map always read theirs. A nested repeater, an upload, a password and a display field are
// left out: the stored row they are merged into keeps them as they are.
func (vd *validation) keepStored(clean map[string]any) error {
	if vd.row.model {
		// A record's row writes only what is submitted; its other columns are kept as stored.
		return nil
	}
	for _, fld := range vd.form.fields {
		if vd.active[fld] || fld.rows != nil || fld.typ == "upload" || fld.typ == "password" || fld.typ == "display" {
			continue
		}
		if _, ok := dataLookup(vd.row.stored, fld.columnName()); !ok && !fld.isPair() && fld.typ != "map" {
			continue
		}
		v, err := fld.valueFromJSON(vd.row.stored)
		if err != nil {
			return wrapFieldErr(err, vd.row.path+"."+fld.path())
		}
		dataSet(clean, fld.path(), v)
	}
	return nil
}

// refusal is one message at key.
func refusal(key, message string) *errorList {
	e := &errorList{msgs: map[string][]string{}}
	e.add(key, message)
	return e
}

// under is e with every key put under prefix (a row's path in its scope).
func (e *errorList) under(prefix string) *errorList {
	out := &errorList{msgs: map[string][]string{}}
	for _, k := range e.order {
		for _, m := range e.msgs[k] {
			out.add(prefix+"."+k, m)
		}
	}
	return out
}

// cloneJSON is a deep copy of a decoded JSON value's objects and lists.
func cloneJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = cloneJSON(item)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = cloneJSON(item)
		}
		return out
	}
	return v
}
