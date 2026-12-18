package form

import (
	"errors"
	"maps"
	"slices"
	"strconv"

	"github.com/brume-ui/brume-go/source"
)

// The rows of relation containers as a save judges them (brume-laravel's RelationPlanner::
// prepareCollection, B§3.2): a HasMany repeater's rows and a relation picker's selections, of
// every kind. Their rows are planned rows, as a JSON repeater's (validate_rows.go), and are
// judged as JSON rows are; what differs is where the stored rows come from and how a submitted
// row names one.

// relationContainer reports whether fld is a relation picker (of any kind) or a HasMany repeater.
func (fld *Field) relationContainer() bool {
	return fld.typ == "relation" || fld.relation() == relRepeater
}

// singleSelection reports whether fld is a Multiple(false) relation picker: its one selection
// is the value itself, and its row path is the field's path, with no index.
func (fld *Field) singleSelection() bool {
	return fld.typ == "relation" && !fld.pickerMultiple()
}

// rowPrefix is the template prefix of the fields of a row of fld at template: items.*., or for
// a Multiple(false) picker owner. (DeclarationRegistry).
func (fld *Field) rowPrefix(template string) string {
	if fld.singleSelection() {
		return template + "."
	}
	return template + ".*."
}

// submittedRows is a container's submitted value when its rows are the submitted ones: it is
// editable (in editable rows), taken (isTaken) and submitted. Otherwise taken is false and the
// stored rows count (a read-only or inactive container never uses request identities).
func (vd *validation) submittedRows(fld *Field) (raw any, taken bool, err error) {
	if vd.locked || !fld.isEditable(vd.rec) {
		return nil, false, nil
	}
	if taken, err = vd.isTaken(fld); err != nil || !taken {
		return nil, false, err
	}
	raw, ok := lookup(vd.values, fld.path())
	return raw, ok, nil
}

// plannedChildren plans a HasMany repeater's rows. Its stored rows are the record's children,
// read from the store with the validation's context (inside a save's transaction, so locked),
// ordered by the order column; a new record has none and its store is not read. When the rows
// are not the submitted ones they are the children, each {_brume: {key: "record:<id>", id}}.
// Otherwise each submitted row must be an object whose _brume is {key} or {key, id}, the key a
// string of 1 to 512 bytes, the id a string naming one of the children exactly ("7", never 7,
// "007" or another parent's child); no key and no id may repeat. A row breaking any of that is
// left out and its path (lines.3) is the plan's shape error, the last one kept. A row with an id
// is that child's row; one without is a new row. null is no rows (every child removed, as
// Laravel's $raw ?? []); an object, even {}, is refused at the field (the array check answers
// first, ruling T7-a).
func (vd *validation) plannedChildren(fld *Field) (*rowsPlan, error) {
	template := fld.path()
	plan := &rowsPlan{byIndex: map[string]*plannedRow{}}
	if vd.rec != nil {
		parent := vd.top.recordKey
		if vd.row != nil {
			parent = &vd.row.id
		}
		if parent == nil || *parent == "" {
			return nil, errors.New("brume: a relation repeater needs the record's key (field " + template + ")")
		}
		children, err := fld.childStore().Children(vd.ctx, *parent, fld.orderColumn())
		if err != nil {
			return nil, wrapFieldErr(err, template)
		}
		plan.existing = children
	}
	byID := map[string]source.Child{}
	for _, c := range plan.existing {
		if _, dup := byID[c.ID]; dup || c.ID == "" {
			// Stored data, not the request: a 500, never echoed.
			return nil, errors.New("brume: the child store answered an empty or repeated child id (field " + template + ")")
		}
		byID[c.ID] = c
	}
	raw, taken, err := vd.submittedRows(fld)
	if err != nil {
		return nil, err
	}
	plan.taken = taken
	if !taken {
		for i, c := range plan.existing {
			vd.addRow(plan, fld, &plannedRow{index: i, key: "record:" + c.ID, submitted: map[string]any{}}, &c)
		}
		return plan, nil
	}

	var items []any
	switch x := raw.(type) {
	case nil:
	case []any:
		items = x
	default:
		// An object, even {}, is refused: only a list or null may remove children. The validator's
		// array check (canonical) answers it first, as brume-laravel's does (ruling T7-a).
		plan.shape = template
	}
	seenKeys, seenIDs := map[string]bool{}, map[string]bool{}
	for i, item := range items {
		relative := template + "." + strconv.Itoa(i)
		row, ok := item.(map[string]any)
		if !ok {
			plan.shape = relative
			continue
		}
		identity, ok := row["_brume"].(map[string]any)
		key, isString := identity["key"].(string)
		if !ok || !isString || key == "" || len(key) > maxRowKey || seenKeys[key] {
			plan.shape = relative
			continue
		}
		var matched *source.Child
		malformed := false
		for k, v := range identity {
			switch k {
			case "key":
			case "id":
				id, isString := v.(string)
				c, known := byID[id]
				if !isString || !known || seenIDs[id] {
					malformed = true
				} else {
					matched = &c
				}
			default:
				malformed = true
			}
		}
		if malformed {
			plan.shape = relative
			continue
		}
		seenKeys[key] = true
		if matched != nil {
			seenIDs[matched.ID] = true
		}
		input := map[string]any{}
		for k, v := range row {
			if k != "_brume" {
				input[k] = cloneJSON(v)
			}
		}
		vd.addRow(plan, fld, &plannedRow{index: i, key: key, submitted: input}, matched)
	}
	return plan, nil
}

// plannedSelections plans a relation picker's selections. Its stored selections are the
// record's (storedSelections: a JSON picker's column, a BelongsTo column, or the store's links
// read with the validation's context). When the rows are not the submitted ones they are those.
// Otherwise the value must be a list (null is none) or, with Multiple(false), one selection or
// null; each selection an object whose id is a non-empty string no earlier selection has. A
// value that is not a list refuses the field's path; a selection that is not an object (or is
// empty) its index path, a Multiple(false) picker's too (owner.0, as RelationPlanner); a bad or
// repeated id the selection's path (picks.1, or owner); a wrong shape is the validator's array
// check first (canonical). Whether an id is canonical and a new selection in the option source is
// checkNewSelections' question, whether a kept one still is checkEligibility's. A selection whose
// id is a stored selection's is that selection.
func (vd *validation) plannedSelections(fld *Field) (*rowsPlan, error) {
	path := fld.path()
	plan := &rowsPlan{byIndex: map[string]*plannedRow{}}
	env := vd.env
	env.Context = vd.ctx
	if vd.row != nil {
		env.RecordKey = vd.row.id
	}
	rec := vd.rec
	if vd.row != nil && fld.relKind == relJSON {
		rec = source.Record(vd.row.stored)
	}
	stored, err := vd.top.form.newSnapshot(rec, env).storedSelections(fld)
	if err != nil {
		return nil, wrapFieldErr(err, path)
	}
	for _, sel := range stored {
		values := sel.rec
		if sel.json != nil {
			values = source.Record(sel.json)
		}
		plan.existing = append(plan.existing, source.Child{ID: sel.id, Values: values})
	}
	raw, taken, err := vd.submittedRows(fld)
	if err != nil {
		return nil, err
	}
	if taken && fld.relKind == relJSON {
		var ancestors []rowRef
		if vd.row != nil {
			ancestors = vd.row.chain
		}
		vd.top.sources[rowsKey(vd.templatePrefix+path, ancestors)] = true
	}
	plan.taken = taken
	if !taken {
		for i, c := range plan.existing {
			vd.addRow(plan, fld, &plannedRow{index: i, key: c.ID, id: c.ID, submitted: storedExtras(c)}, &c)
		}
		return plan, nil
	}

	multiple := fld.pickerMultiple()
	var items []any
	switch x := raw.(type) {
	case nil:
	case []any:
		if multiple {
			items = x
		} else {
			items = []any{x}
		}
	default:
		if multiple {
			plan.shape = path
		} else {
			items = []any{x}
		}
	}
	seen := map[string]bool{}
	for i, item := range items {
		rowPath := path
		if multiple {
			rowPath += "." + strconv.Itoa(i)
		}
		row, ok := item.(map[string]any)
		if !ok || len(row) == 0 {
			plan.shape = path + "." + strconv.Itoa(i)
			continue
		}
		id, isString := row["id"].(string)
		if !isString || id == "" || seen[id] {
			plan.shape = rowPath
			continue
		}
		// Stored ids are unique (storedSelections refuses a repeated one as a 500).
		var matched *source.Child
		for _, c := range plan.existing {
			if c.ID == id {
				matched = &c
				break
			}
		}
		seen[id] = true
		input := map[string]any{}
		for k, v := range row {
			if k != "id" {
				input[k] = cloneJSON(v)
			}
		}
		pr := &plannedRow{index: i, key: id, id: id, submitted: input}
		vd.addRow(plan, fld, pr, matched)
		if matched == nil && fld.relatedSource != nil && len(fld.extraColumns()) > 0 {
			if normalized, ok := source.NormalizeKey(fld.relatedSource.Key(), id); !ok || id != normalized {
				plan.shape = rowPath
				continue
			}
			rec, err := fld.relatedSource.Find(vd.ctx, id)
			if errors.Is(err, source.ErrNotFound) {
				plan.shape = rowPath
				continue
			}
			if err != nil {
				return nil, err
			}
			pr.rec = rec
			pr.stored = maps.Clone(map[string]any(rec))
			pr.raw = ordered(maps.Clone(map[string]any(rec))).(*obj)
		}
	}
	return plan, nil
}

// storedExtras is a stored selection's extras as a JSON picker's row holds them: its object
// without id (a record's values are read through the fields instead).
func storedExtras(c source.Child) map[string]any {
	out := map[string]any{}
	for k, v := range c.Values {
		if k != "id" {
			out[k] = cloneJSON(v)
		}
	}
	return out
}

// addRow completes pr, row index pr.index of the relation container fld, with matched, the
// stored child or selection it names (nil for a new one), and adds it to plan. A relation row's
// chain link is the stored identity ({record:<id>, id}) when it names a child, as the form page
// gives it; a selection's is {id, id}.
func (vd *validation) addRow(plan *rowsPlan, fld *Field, pr *plannedRow, matched *source.Child) {
	template := vd.templatePrefix + fld.path()
	pr.template = template
	pr.path = fld.path()
	if vd.row != nil {
		pr.path = vd.row.path + "." + pr.path
	}
	if !fld.singleSelection() {
		pr.path += "." + strconv.Itoa(pr.index)
	}
	pr.model = fld.relation() != relJSON
	pr.stored, pr.raw = map[string]any{}, newObj()
	link := rowRef{Path: template, Key: pr.key}
	if matched != nil {
		pr.exists = true
		pr.id = matched.ID
		values := matched.Values
		if values == nil {
			values = source.Record{}
		}
		pr.stored = maps.Clone(map[string]any(values))
		pr.raw = ordered(maps.Clone(map[string]any(values))).(*obj)
		if pr.model {
			pr.rec = values
		}
		link.ID = matched.ID
		if fld.typ != "relation" {
			link.Key = "record:" + matched.ID
		}
	} else if fld.typ == "relation" {
		link.ID = pr.id
	}
	pr.chain = []rowRef{link}
	if vd.row != nil {
		pr.chain = append(slices.Clone(vd.row.chain), link)
	}
	plan.rows = append(plan.rows, pr)
	plan.byIndex[strconv.Itoa(pr.index)] = pr
	vd.top.plan[pr.path] = pr
}
