package grid

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/source"
)

// Column is one column of a grid, declared with Grid.Column and configured by chaining.
type Column struct {
	key, label string
	numeric    bool
	width      string
	sortable   bool
	hideable   bool
	hidden     bool
	primary    bool
	fixed      string

	value func(v any, row source.Record) any // Display: transforms the value first

	display      map[string]any                  // the Display node; nil for plain text
	href         func(row source.Record) string  // link, button
	content      func(row source.Record) Content // expand, modal
	tableColumns []TableColumn                   // table

	editor      *Editor // inline editing; nil when the cell is read-only
	editRules   []Rule
	editAbility string // EditPermission's; "" is "update"

	noExport    bool                               // Exportable(false)
	exportUsing func(v any, row source.Record) any // ExportUsing

	treeDepth string // Tree's depth field; "" for a plain column
}

// Numeric right-aligns the column for numbers.
func (c *Column) Numeric() *Column { c.numeric = true; return c }

// Width sets a CSS width, e.g. "12rem" or "20%".
func (c *Column) Width(css string) *Column { c.width = css; return c }

// Sortable lets the header sort the list by this column: ?sort=key ascending, ?sort=-key
// descending. The column key is the field the source sorts by.
func (c *Column) Sortable() *Column { c.sortable = true; return c }

// Primary makes the column the one that opens the row. It cannot also be edited inline.
func (c *Column) Primary() *Column {
	if c.editor != nil {
		panic(primaryEditableMessage(c.key))
	}
	c.primary = true
	return c
}

func primaryEditableMessage(key string) string {
	return fmt.Sprintf("brume: column %q: clicking the primary column opens the row, so it cannot also be edited inline. Make another column Primary, or drop the inline editing", key)
}

// Editable edits the cell in place with e (the zero Editor is a text editor), saved through the
// grid's cell endpoint with the Source's Update. The value must pass the editor's own rules (an
// option of a select or radio, a number's bounds, a text's length, a date's format...), then
// rules, in order; every failure is answered in a 422 under the column key. A user needs the
// "update" ability, or EditPermission's, to edit the column; without it the column shows read-only.
// With a Display closure the row also sends the stored value under _meta.raw for the editor.
//
// Only the row's own fields can be edited: not the primary column, a dotted key, the column
// keyed "id" or the Source's key field.
func (c *Column) Editable(e Editor, rules ...Rule) *Column {
	c.keepsRowID("Editable")
	if c.primary {
		panic(primaryEditableMessage(c.key))
	}
	if strings.Contains(c.key, ".") {
		panic(fmt.Sprintf("brume: column %q is a relation field: inline editing (Editable, Switch) only changes the row's own fields", c.key))
	}
	if e.typ == "" {
		e = TextEditor(0)
	}
	c.editor = &e
	c.editRules = slices.Clone(rules)
	return c
}

// Switch edits the cell with a switch that saves on click; the value is saved and sent as a
// bool. onLabel and offLabel ("" for 開啟 and 關閉) name the states where the column shows
// read-only.
func (c *Column) Switch(onLabel, offLabel string) *Column {
	return c.Editable(switchEditor(onLabel, offLabel))
}

// EditPermission sets the ability the user needs to edit the column inline, relative to the
// page's permission key as Action.Permission; without it the column needs "update".
func (c *Column) EditPermission(ability string) *Column {
	if !abilityName.MatchString(ability) {
		panic(fmt.Sprintf("brume: EditPermission takes an ability such as \"publish\" (the page's key is added), not %q", ability))
	}
	c.editAbility = ability
	return c
}

// requiredEditAbility is the ability editing the column needs.
func (c *Column) requiredEditAbility() string {
	if c.editAbility != "" {
		return c.editAbility
	}
	return "update"
}

// mayEdit reports whether the user may edit the editable column c.
func (env Env) mayEdit(c *Column) bool { return env.Can == nil || env.Can(c.requiredEditAbility()) }

// Hideable sets whether people can hide the column from the column menu (they can by default).
func (c *Column) Hideable(on bool) *Column { c.hideable = on; return c }

// Hidden starts the column hidden; people can show it from the column menu.
func (c *Column) Hidden() *Column { c.hidden = true; return c }

// Fixed pins the column to the "left" or "right" edge while the table scrolls.
func (c *Column) Fixed(side string) *Column {
	if side != "left" && side != "right" {
		panic(fmt.Sprintf("brume: column %q: Fixed takes \"left\" or \"right\", not %q", c.key, side))
	}
	c.fixed = side
	return c
}

// Display transforms the value on the server: fn(value, row) returns a scalar or nil, or a
// list for the Label, Image, Downloadable and Table displays. A time.Time, []byte or
// fmt.Stringer result is made JSON-safe like a raw value.
//
// The column keyed "id" cannot take one: see keepsRowID.
func (c *Column) Display(fn func(v any, row source.Record) any) *Column {
	c.keepsRowID("Display")
	c.value = fn
	return c
}

// Tree shows the column as a tree: each row is indented by its depth, read from the row's
// depthField (0 is a root; NULL counts as 0), and joined to its parent by a quiet elbow, the
// cell keeping its own display. The grid does not reorder rows: the Source must return them in
// tree order, each parent right before its children. A depth that is not a whole number from 0
// (an integer or a string of digits) makes the list fail. For a tree the grid lays out and
// reorders itself, see Grid.TreeView.
func (c *Column) Tree(depthField string) *Column { c.treeDepth = depthField; return c }

// treeDepthOf is the row's tree level for Tree: a whole number from 0, given as an integer or a
// string of digits (a database may return either); NULL counts as a root.
func (c *Column) treeDepthOf(row source.Record) (int, error) {
	v := row[c.treeDepth]
	if v == nil {
		return 0, nil
	}
	if s, ok := v.(string); ok && s != "" && strings.Trim(s, "0123456789") == "" {
		if n, err := strconv.Atoi(s); err == nil {
			return n, nil
		}
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if n := rv.Int(); n >= 0 && n <= math.MaxInt {
			return int(n), nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if n := rv.Uint(); n <= math.MaxInt {
			return int(n), nil
		}
	}
	return 0, fmt.Errorf("brume: 欄位「%s」的 Tree() 層級必須是 0 以上的整數（0 = 頂層），目前是 %T。請確認層級欄位的值。", c.key, v)
}

// Exportable sets whether the column goes into the grid's Excel export; every column does by
// default, those Hidden by default included.
func (c *Column) Exportable(on bool) *Column { c.noExport = !on; return c }

// ExportUsing sets the column's Excel cell: fn(value, row) gets the row's field as stored and
// returns a string, number, bool or nil, a time.Time (written 2006-01-02 15:04:05) or a list of
// those (joined with grid.separator). Without it the cell is the value the list shows.
func (c *Column) ExportUsing(fn func(v any, row source.Record) any) *Column {
	c.exportUsing = fn
	return c
}

// schema is the column's ColumnDef. An editable column the user may not edit (locked) is sent
// without its editor, with a label display in its place when it has no display of its own.
func (c *Column) schema(locale string, locked bool) map[string]any {
	s := map[string]any{"key": c.key, "label": c.label}
	if c.numeric {
		s["numeric"] = true
	}
	if c.width != "" {
		s["width"] = c.width
	}
	if c.display != nil {
		s["display"] = c.display
	}
	if c.editor != nil {
		if !locked {
			s["editor"] = c.editor.schema()
		} else if c.display == nil && c.value == nil {
			if d := c.editor.readOnlyDisplay(locale); d != nil {
				s["display"] = d
			}
		}
	}
	if c.sortable {
		s["sortable"] = true
	}
	// The schema's default is true, so only the exception is written out.
	if !c.hideable {
		s["hideable"] = false
	}
	if c.hidden {
		s["hiddenByDefault"] = true
	}
	if c.primary {
		s["primary"] = true
	}
	if c.fixed != "" {
		s["fixed"] = c.fixed
	}
	if c.treeDepth != "" {
		s["tree"] = true
	}
	return s
}

// keepsRowID panics on the column keyed "id", whose cell is row.id: the id every action, inline
// edit, selection and export sends back, so Display, Label, Image, Downloadable and Table may
// not change it (Laravel's Column::assertKeepsRowId).
func (c *Column) keepsRowID(method string) {
	if c.key == "id" {
		panic(fmt.Sprintf("brume: the column \"id\" shows row.id, which actions, inline edits, selection and export send back to find the row, so %s cannot change it. To show a formatted number, declare another column, e.g. g.Column(\"no\", \"No.\").Display(func(_ any, row source.Record) any { return fmt.Sprintf(\"#%%05d\", row[\"id\"]) })", method))
	}
}
