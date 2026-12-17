package grid

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/source"
)

// editableColumns are the columns edited inline, in declaration order.
func (g *Grid) editableColumns() []*Column {
	var out []*Column
	for _, c := range g.columns {
		if c.editor != nil {
			out = append(out, c)
		}
	}
	return out
}

// editsInline reports whether any column is edited inline.
func (g *Grid) editsInline() bool { return len(g.editableColumns()) > 0 }

// checkEditors panics on an editor over the Source's key field, which identifies the row every
// edit, action and selection sends back.
func (g *Grid) checkEditors() {
	if g.src == nil {
		return
	}
	key := g.src.Key().Field
	for _, c := range g.editableColumns() {
		for _, k := range c.editor.keys {
			if k.Key == key {
				panic("brume: switch group cannot write the source key")
			}
		}
		if c.key == key {
			panic(fmt.Sprintf("brume: column %q is the Source's key, which finds the row every inline edit, action and selection sends back, so it cannot be edited inline", c.key))
		}
	}
}

// fieldValue is the row's field for the column, as its editor works on it (see Editor.cellValue).
func (c *Column) fieldValue(row source.Record) any {
	v := row[c.key]
	if c.editor != nil {
		if c.editor.typ == "switchGroup" {
			group := map[string]any{}
			for _, k := range c.editor.keys {
				group[k.Key] = phpTruthy(row[k.Key])
			}
			return group
		}
		v = c.editor.cellValue(v)
	}
	return v
}

// nullable reports whether the column's rules include Nullable.
func (c *Column) nullable() bool {
	return slices.ContainsFunc(c.editRules, func(r Rule) bool { return isRule(r, Nullable) })
}

// nullBlank is a value Nullable lets through: nil or a string of spaces.
func nullBlank(v any) bool {
	s, ok := v.(string)
	return v == nil || ok && strings.TrimSpace(s) == ""
}

// checkValue is every message the editor's rules, then the column's own, give the prepared value
// v, each once, in order. With Nullable a blank value meets Required only.
func (c *Column) checkValue(locale string, v any) []string {
	var msgs []string
	if c.nullable() && nullBlank(v) {
		for _, rule := range c.editRules {
			if isRule(rule, Required) {
				if m := rule(locale, c.label, v); m != "" {
					msgs = append(msgs, m)
				}
			}
		}
		return msgs
	}
	msgs = c.editor.check(locale, c.label, v)
	for _, rule := range c.editRules {
		if m := rule(locale, c.label, v); m != "" {
			msgs = append(msgs, m)
		}
	}
	var unique []string
	for _, m := range msgs {
		if !slices.Contains(unique, m) {
			unique = append(unique, m)
		}
	}
	return unique
}

// serveCell answers PATCH <page>/_brume/cells/{id}, a CellUpdateRequest {column, value}, as
// brume-laravel's GridEndpointController::cell and CellUpdater, in their order: no column the
// user may edit 403, before the body is read; an invalid body 422; a column not edited inline 422;
// a column the user may not edit 403; an id that cannot be a key 422; a refused value 422, every
// message under the column key; an id outside the Source's base scope 404. The value is then
// saved with the Source's Update and the row answered as the list builds it, re-read by its key
// (as saved when the edit moved it out of the scope). No feedback is sent.
func (g *Grid) serveCell(ctx context.Context, env Env, w http.ResponseWriter, r *http.Request, id string) {
	g.checkEditors()
	if !slices.ContainsFunc(g.editableColumns(), env.mayEdit) {
		forbidden(env, w)
		return
	}
	if g.src == nil {
		serverError(env, w, r, "grid cell", errors.New("brume: the grid has no Source"))
		return
	}

	column, value, errs, tooLarge := readCellRequest(r)
	if tooLarge {
		bodyTooLarge(w)
		return
	}
	if errs != nil {
		errs.write(w)
		return
	}
	i := slices.IndexFunc(g.columns, func(c *Column) bool { return c.key == column && c.editor != nil })
	if i < 0 {
		errs = &validationErrors{}
		errs.add("column", i18n.T(env.Locale, "grid.cell.not_editable", nil))
		errs.write(w)
		return
	}
	c := g.columns[i]
	if !env.mayEdit(c) {
		forbidden(env, w)
		return
	}
	key, ok := source.NormalizeKey(g.src.Key(), id)
	if !ok {
		errs = &validationErrors{}
		errs.add("id", i18n.T(env.Locale, "grid.invalid_id", nil))
		errs.write(w)
		return
	}
	value = c.editor.prepare(value)
	if c.nullable() && nullBlank(value) {
		value = nil
	}
	if msgs := c.checkValue(env.Locale, value); len(msgs) > 0 {
		errs = &validationErrors{}
		for _, m := range msgs {
			errs.add(c.key, m)
		}
		errs.write(w)
		return
	}

	rows, err := g.lookupRows(ctx, []string{key})
	if err != nil {
		serverError(env, w, r, "grid cell lookup", err)
		return
	}
	if rows == nil {
		WriteError(w, http.StatusNotFound, i18n.T(env.Locale, "grid.cell.not_found", nil), nil)
		return
	}
	changes := c.cellChanges(value)
	if err := g.src.Update(ctx, key, changes); err != nil {
		if errors.Is(err, source.ErrNotFound) {
			WriteError(w, http.StatusNotFound, i18n.T(env.Locale, "grid.cell.not_found", nil), nil)
			return
		}
		serverError(env, w, r, "grid cell update", err)
		return
	}

	after, err := g.lookupRows(ctx, []string{key})
	if err != nil {
		serverError(env, w, r, "grid cell re-read", err)
		return
	}
	rec := maps.Clone(rows[0])
	maps.Copy(rec, changes)
	if after != nil {
		rec = after[0]
	}
	row, err := g.row(rec, g.allowedActions(ctx, env, targetRow), env.EditURL)
	if err != nil {
		serverError(env, w, r, "grid cell row", err)
		return
	}
	writeJSON(w, map[string]any{"row": row})
}

// readCellRequest reads and validates the CellUpdateRequest body as CellUpdater: column a
// non-blank string, value present (null too). The value is decoded as PHP's json_decode would
// (see decodeJSONValue). A body that is not a JSON object reads as an empty one; the messages are
// Laravel's stock English, as the action endpoint's. tooLarge reports a body over the server's
// limit.
func readCellRequest(r *http.Request) (column string, value any, _ *validationErrors, tooLarge bool) {
	body, tooLarge := readJSONBody(r)
	if tooLarge {
		return "", nil, nil, true
	}
	errs := &validationErrors{}
	column, isString := body["column"].(string)
	switch {
	case blank(body["column"]):
		errs.add("column", "The column field is required.")
	case !isString:
		errs.add("column", "The column field must be a string.")
	}
	value, present := body["value"]
	if !present {
		errs.add("value", "The value field must be present.")
	}
	if len(errs.Errors) > 0 {
		return "", nil, errs, false
	}
	return column, decodeJSONValue(value), nil, false
}
