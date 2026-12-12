package grid

import (
	"fmt"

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
}

// Numeric right-aligns the column for numbers.
func (c *Column) Numeric() *Column { c.numeric = true; return c }

// Width sets a CSS width, e.g. "12rem" or "20%".
func (c *Column) Width(css string) *Column { c.width = css; return c }

// Sortable lets the header sort the list by this column: ?sort=key ascending, ?sort=-key
// descending. The column key is the field the source sorts by.
func (c *Column) Sortable() *Column { c.sortable = true; return c }

// Primary makes the column the one that opens the row.
func (c *Column) Primary() *Column { c.primary = true; return c }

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

// schema is the column's ColumnDef.
func (c *Column) schema() map[string]any {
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
