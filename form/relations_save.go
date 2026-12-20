package form

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/source"
)

// SaveRelations writes the relation containers of the last ValidateSave that passed to their
// stores (brume-laravel's RelationSynchronizer, B§3.3, without the removal cascades, ruling
// G5b-R3): each HasMany repeater, Pivot picker and Direct picker the save touched, in declaration
// order, gets one Save for parent, the root's normalized key (on create, the new record's). Call
// it inside the save's transaction, after the root record is written.
//
// The diff of a container:
//   - Removed is its stored ids no submitted row names, in stored order;
//   - Rows is every submitted row or selection, in submitted order. A HasMany row is ID its child
//     id ("" for a new row); a selection is ID the selected id. Exists reports that the id is a
//     stored child or selection; a Direct selection is always Exists (the store moves it wherever
//     it was).
//   - A row's Values are its row fields' columns, each written as Fill writes a root field but on
//     the child record (a nested JSON repeater's column as a JSON list string merged into the
//     child's stored list). An existing row keeps only the columns whose value differs from the
//     stored one (on parsed JSON; two numbers as Eloquent compares them, by their string forms),
//     plus the order column when its position changed. A new row has every submitted column plus
//     the order column. A Direct selection can carry extras. Its store sets the foreign key.
//
// An untouched container (absent, read-only or inactive) gets no Save, and neither does a
// touched one with nothing removed, no new row and no changed column. BelongsTo and JSON pickers
// are columns of the record, which Fill writes. A store's error is returned (a 500 that rolls
// the save back), naming the field.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) SaveRelations(ctx context.Context, parent string) error {
	p := f.relationPlan()
	if p == nil {
		return errors.New("brume: SaveRelations has no relation plan: run ValidateSave on the form first")
	}
	return f.savePlan(ctx, parent, p)
}
func (f *Form) savePlan(ctx context.Context, parent string, p *relationPlan) error {
	for _, c := range p.containers {
		if !c.touched {
			continue
		}
		switch c.fld.relation() {
		case relBelongsTo:
			if c.fld.relatedSource != nil && len(c.fld.extraColumns()) > 0 {
				for _, row := range c.rows {
					before, err := c.fld.relatedSource.Find(ctx, row.id)
					if err != nil {
						return wrapFieldErr(err, row.path)
					}
					values, err := f.root().rowColumns(c.fld.rowForm(), row.values, before, row.path)
					if err != nil {
						return err
					}
					if row.nested != nil {
						if err := f.savePlan(ctx, row.id, row.nested); err != nil {
							return err
						}
					}
					if len(values) > 0 {
						if err := c.fld.relatedSource.Update(ctx, row.id, values); err != nil {
							return wrapFieldErr(err, row.path)
						}
					}
				}
			}
			continue
		case relRepeater, relPivot, relDirect:
		default:
			continue
		}
		diff, changed, err := f.root().childDiff(c)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(c.rows, func(row relationRow) bool { return row.nested != nil }) {
			store, ok := c.fld.childStore().(source.ChildIDStore)
			if !ok {
				return errors.New("brume: nested rows require a store returning child IDs")
			}
			ids := make([]string, len(c.rows))
			for i, r := range c.rows {
				ids[i] = r.id
			}
			if changed {
				ids, err = store.SaveIDs(ctx, parent, diff)
				if err != nil {
					return wrapFieldErr(err, c.fld.path())
				}
			}
			if len(ids) != len(c.rows) {
				return errors.New("brume: child store returned wrong number of IDs")
			}
			// Check the whole batch before invoking any descendant store. A new
			// picker link already has a selected ID, unlike a new HasMany row.
			seen := map[string]bool{}
			for i, row := range c.rows {
				id := ids[i]
				if id == "" || seen[id] || row.id != "" && id != row.id {
					return errors.New("brume: invalid saved child identity")
				}
				seen[id] = true
			}
			for i, row := range c.rows {
				if row.nested != nil {
					if err := f.savePlan(ctx, ids[i], row.nested); err != nil {
						return wrapFieldErr(err, row.path)
					}
				}
			}
			continue
		}
		if !changed {
			continue
		}
		if err := c.fld.childStore().Save(ctx, parent, diff); err != nil {
			return wrapFieldErr(err, c.fld.path())
		}
	}
	return nil
}

// childDiff is the ChildDiff of the touched container c (see SaveRelations), and whether it
// changes anything.
func (f *Form) childDiff(c *containerPlan) (source.ChildDiff, bool, error) {
	fld := c.fld
	stored := make(map[string]source.Record, len(c.existing))
	for _, e := range c.existing {
		stored[e.ID] = e.Values
	}
	diff := source.ChildDiff{Removed: slices.Clone(c.removed)}
	changed := len(c.removed) > 0
	for _, row := range c.rows {
		values := source.Record{}
		if fld.relation() != relDirect || len(fld.extraColumns()) > 0 {
			before := source.Record{}
			if row.exists && stored[row.id] != nil {
				before = stored[row.id]
			}
			path := row.path
			var err error
			if values, err = f.rowColumns(fld.rowForm(), row.values, before, path); err != nil {
				return source.ChildDiff{}, false, err
			}
			if row.exists {
				for col, v := range values {
					if sameStored(before[col], v) {
						delete(values, col)
					}
				}
			}
			if order := fld.orderColumn(); order != "" && (!row.exists || !sameStored(before[order], row.position)) {
				values[order] = row.position
			}
		}
		if !row.exists || len(values) > 0 {
			changed = true
		}
		diff.Rows = append(diff.Rows, source.ChildWrite{
			ID:     row.id,
			Exists: row.exists || fld.relation() == relDirect,
			Values: values,
		})
	}
	return diff, changed, nil
}

// rowColumns is the columns a relation row's clean values write on its child record, stored
// (empty for a new row): each row field present in values, in declaration order, as Fill writes
// a root field (an Embeds child merged into the child's stored object, a nested JSON repeater
// merged into its stored rows by the row plan of path, the row's concrete path).
func (f *Form) rowColumns(rows *Form, values map[string]any, stored source.Record, path string) (source.Record, error) {
	out := source.Record{}
	for _, child := range rows.root().fields {
		if child.typ == "relation" && child.relation() == relJSON && present(values, child.path()) {
			raw, _ := lookup(values, child.path())
			value, err := f.fillPickerAt(child, raw, path+"."+child.path(), stored)
			if err != nil {
				return nil, err
			}
			if value != nil && !child.embedded() {
				value = phpJSONEncode(value)
			}
			if err := writeColumn(out, child.columnName(), value); err != nil {
				return nil, err
			}
			continue
		}
		if child.relationContainer() || child.typ == "display" || !present(values, child.path()) {
			continue
		}
		v, _ := lookup(values, child.path())
		if child.typ == "upload" {
			a, ok := v.(archived)
			if !ok {
				return nil, errors.New("brume: relation upload requires Archive")
			}
			if err := writeColumn(out, child.columnName(), a.value); err != nil {
				return nil, err
			}
			continue
		}
		if child.rows != nil {
			nested, err := f.fillRows(child, v, path+"."+child.path())
			if err != nil {
				return nil, err
			}
			var w any = nested
			if !child.embedded() {
				w = phpJSONEncode(nested)
			}
			if err := writeColumn(out, child.columnName(), w); err != nil {
				return nil, wrapFieldErr(err, path+"."+child.path())
			}
			continue
		}
		if err := child.fillIn(stored, out, v, false); err != nil {
			return nil, wrapFieldErr(err, path+"."+child.path())
		}
	}
	if err := mergeEmbeddedOver(out, stored); err != nil {
		return nil, fmt.Errorf("%w (field %s)", err, path)
	}
	return out, nil
}

// sameStored reports whether writing v over stored changes nothing: the same JSON value (a JSON
// list or object text compared decoded, key order aside), or two numbers with the same string
// form (Eloquent's originalIsEquivalent: int 2 and "2" are the same, "2.0" and "2" are not).
func sameStored(stored, v any) bool {
	if b, ok := stored.([]byte); ok {
		stored = string(b)
	}
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	if s, ok := v.(string); ok {
		if t, ok := stored.(string); ok {
			if s == t {
				return true
			}
			if jsonText(s) && jsonText(t) {
				a, errA := decodeOrdered(s)
				b, errB := decodeOrdered(t)
				return errA == nil && errB == nil && jsonEqual(a, b)
			}
		}
	}
	if a, ok := numericText(stored); ok {
		if b, ok := numericText(v); ok {
			return a == b
		}
	}
	return jsonEqual(stored, v)
}

// jsonText reports whether s looks like a JSON list or object.
func jsonText(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "[") || strings.HasPrefix(s, "{")
}

// numericText is a number's string form as PHP casts it, ok false for a value that is not a
// number or a numeric string.
func numericText(v any) (string, bool) {
	switch x := v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(x), true
	case float64:
		return phpval.Float(x), true
	case json.Number:
		return string(x), true
	case string:
		return x, phpval.Numeric(x)
	}
	return "", false
}

// fillPicker is a JSON picker's clean selections as stored (RelationPicker::fillWithOriginal):
// each selection {id, ...extras} merged into the stored selection with the same id, as a JSON
// row is: id first, then the stored object's keys in stored order with the extras written over
// them, then new keys in declaration order. A list, or with Multiple(false) one object or nil.
func (f *Form) fillPicker(fld *Field, v any) (any, error) {
	return f.fillPickerAt(fld, v, fld.path(), f.record)
}
func (f *Form) fillPickerAt(fld *Field, v any, prefix string, rec source.Record) (any, error) {
	multiple := fld.pickerMultiple()
	var items []any
	if multiple {
		items, _ = v.([]any)
	} else if v != nil {
		items = []any{v}
	}
	originals, err := storedPickerObjects(fld, rec)
	if err != nil {
		return nil, wrapFieldErr(err, fld.path())
	}
	list := make([]any, 0, len(items))
	for i, item := range items {
		row, _ := item.(map[string]any)
		id, _ := row["id"].(string)
		path := prefix
		if multiple {
			path += "." + strconv.Itoa(i)
		}
		pr := f.rowPlan[path]
		if pr == nil || pr.id != id {
			return nil, errors.New("brume: Fill has no row plan for " + path + ": run ValidateSave on the form first")
		}
		carrier := newObj()
		if o := originals[id]; o != nil {
			carrier = cloneObj(o)
			carrier.del("id")
		}
		if err := f.fillRow(fld.selection, row, carrier, pr); err != nil {
			return nil, err
		}
		stored := newObj().set("id", id)
		for _, k := range carrier.keys {
			stored.set(k, carrier.vals[k])
		}
		list = append(list, stored)
	}
	if multiple {
		return list, nil
	}
	if len(list) == 0 {
		return nil, nil
	}
	return list[0], nil
}

// storedPickerObjects is a JSON picker's stored selections by id, each an ordered object as the
// record's column (or Embeds object) holds it.
func storedPickerObjects(fld *Field, rec source.Record) (map[string]*obj, error) {
	out := map[string]*obj{}
	if rec == nil {
		return out, nil
	}
	stored := storedAt(rec, fld.columnName())
	if b, ok := stored.([]byte); ok {
		stored = string(b)
	}
	if s, ok := stored.(string); ok {
		if s == "" {
			return out, nil
		}
		decoded, err := decodeOrdered(s)
		if err != nil {
			return nil, errStoredPickerJSON
		}
		stored = decoded
	}
	var items []any
	switch x := stored.(type) {
	case []any:
		items = x
	case []map[string]any:
		for _, m := range x {
			items = append(items, m)
		}
	case nil:
	default:
		items = []any{x}
	}
	for _, item := range items {
		var o *obj
		switch x := item.(type) {
		case *obj:
			o = x
		case map[string]any:
			o = ordered(x).(*obj)
		default:
			continue
		}
		if id, ok := selectionID(o.vals["id"]); ok {
			if _, dup := out[id]; !dup {
				out[id] = o
			}
		}
	}
	return out, nil
}
