package form

import (
	"errors"
	"slices"

	"github.com/brume-ui/brume-go/source"
)

// relationPlan is what the last ValidateSave that passed decided for the form's relation
// containers (brume-laravel's RelationPlan, B§3.2): one entry per relation picker (of every kind)
// and HasMany repeater of the page form, in declaration order. Every ValidateSave run builds it
// again from the children it reads (with its own context: inside a save's transaction, locked),
// and a run that refuses leaves none. Saving reads it (SaveRelations); nothing a client sent
// names a row in it that was not matched against the record's own children or the option
// source.
type relationPlan struct {
	containers []*containerPlan
}

// containerPlan is one relation container's part of the plan.
type containerPlan struct {
	fld *Field
	// touched reports that the container's rows are the submitted ones and were validated: it is
	// editable, active and taken, and its key was submitted. An untouched container (absent,
	// read-only or inactive) keeps every child as it is: it gets no write, and rows and removed
	// are empty.
	touched bool
	// existing is the stored children or selections as this run read them, in stored order: a
	// HasMany repeater's children (ID the child's key, Values its row), a Pivot picker's link
	// rows (ID the related id, Values the link row), a Direct picker's selected rows, a
	// BelongsTo picker's selection (ID the column's value, Values nil), a JSON picker's stored
	// selections (ID the id, Values the stored object, its id included). Empty on create.
	existing []source.Child
	// removed is the ids of existing that no row names, in stored order (touched only).
	removed []string
	// rows is each submitted row or selection, in submitted order (touched only).
	rows []relationRow
}

// relationRow is one submitted row or selection of a touched container.
type relationRow struct {
	nested *relationPlan
	path   string
	// id is the child's id (a repeater row naming a child), or the selected id (a selection);
	// "" for a new repeater row.
	id string
	// exists reports that id is one of the container's existing children or selections.
	exists bool
	// position is the row's 0-based index in the submitted list (the order column's value).
	position int
	// values is the row's clean values by field path, as ValidateSave returned them for the
	// row: without _brume or id, only the active fields of the row that were submitted.
	values map[string]any
}

// relationPlan is the plan of the last ValidateSave that passed: nil before one has, and after a
// run that refused. Every relation container of the page form has an entry, in declaration
// order; containerPlan.touched says whether it is to be written. It is what SaveRelations writes.
func (f *Form) relationPlan() *relationPlan { return f.root().relations }

// container is fld's entry, nil when fld is not a relation container of the form.
func (p *relationPlan) container(fld *Field) *containerPlan {
	for _, c := range p.containers {
		if c.fld == fld {
			return c
		}
	}
	return nil
}

// belongsToValue is what a touched BelongsTo picker writes to its column: the selected id, or
// nil when the selection was cleared.
func (c *containerPlan) belongsToValue() any {
	if len(c.rows) == 0 {
		return nil
	}
	return c.rows[0].id
}

// relationPlan builds the plan of this run (the top scope's) from its row plans and the clean
// values it returned. Clean rows that do not match the planned rows one for one are an error.
func (vd *validation) relationPlan(clean map[string]any) (*relationPlan, error) {
	p := &relationPlan{containers: []*containerPlan{}}
	for _, fld := range vd.form.fields {
		if !fld.relationContainer() {
			continue
		}
		plan := vd.rowPlans[fld]
		c := &containerPlan{fld: fld}
		if plan != nil {
			c.existing = plan.existing
		}
		p.containers = append(p.containers, c)
		v, ok := lookup(clean, fld.path())
		if !ok || plan == nil || !plan.taken {
			continue
		}
		c.touched = true
		var rows []any
		switch x := v.(type) {
		case nil:
		case []any:
			rows = x
		case map[string]any:
			rows = []any{x}
		default:
			return nil, errors.New("brume: clean value of " + fld.path() + " is not rows")
		}
		if len(rows) != len(plan.rows) {
			return nil, errors.New("brume: clean rows do not match the relation plan of " + fld.path())
		}
		kept := map[string]bool{}
		for i, pr := range plan.rows {
			row, ok := rows[i].(map[string]any)
			if !ok {
				return nil, errors.New("brume: clean rows do not match the relation plan of " + fld.path())
			}
			values := map[string]any{}
			for k, v := range row {
				if k != "_brume" && k != "id" {
					values[k] = v
				}
			}
			pr.writes = values
			rr := relationRow{id: pr.id, exists: pr.exists, position: pr.index, values: values, path: pr.path}
			if fld.relation() != relJSON {
				nested, err := vd.child(pr, fld).relationPlan(values)
				if err != nil {
					return nil, err
				}
				for _, sub := range nested.containers {
					if sub.fld.relation() != relJSON {
						rr.nested = nested
						break
					}
				}
			}
			c.rows = append(c.rows, rr)
			if pr.exists {
				kept[pr.id] = true
			}
		}
		for _, e := range c.existing {
			if !kept[e.ID] && !slices.Contains(c.removed, e.ID) {
				c.removed = append(c.removed, e.ID)
			}
		}
	}
	return p, nil
}
