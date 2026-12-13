package form

import (
	"fmt"

	"github.com/brume-ui/brume-go/source"
)

// node is a *Field or a *layoutNode.
type node any

// layoutNode is a section, fieldset, row, columns, column, divider or group (a when() branch).
type layoutNode struct {
	kind        string
	key         string
	title       string
	description string
	label       string
	showWhen    *Condition
	collapsed   bool
	width       int
	children    []node
	cascades    []cascade // group only: the branches it stands for, outermost first
}

// SectionOption configures a Section.
type SectionOption func(*layoutNode)

// SectionDescription adds a line under the section title.
func SectionDescription(text string) SectionOption {
	return func(n *layoutNode) { n.description = text }
}

// SectionShowWhen shows the section only while c holds. Every field in it carries the condition
// too, so the server skips them as well.
func SectionShowWhen(c Condition) SectionOption {
	return func(n *layoutNode) { n.showWhen = &c }
}

// Section groups fields under a title; with Tabs, the top-level sections are tabs.
func (f *Form) Section(title string, fn func(f *Form), opts ...SectionOption) {
	children := f.capture("section", fn)
	n := &layoutNode{kind: "section", title: title, children: children}
	for _, o := range opts {
		o(n)
	}
	if n.showWhen != nil {
		var gate func([]node)
		gate = func(nodes []node) {
			for _, c := range nodes {
				if fld, ok := c.(*Field); ok {
					fld.gate(*n.showWhen)
				} else {
					gate(c.(*layoutNode).children)
				}
			}
		}
		gate(children)
	}
	r := f.root()
	r.sectionSeq++
	n.key = fmt.Sprintf("section-%d", r.sectionSeq)
	f.nodes = append(f.nodes, n)
}

// Fieldset is a titled group of fields that can start collapsed. It is layout only.
type Fieldset struct{ n *layoutNode }

// Fieldset groups fields in a box with a title.
func (f *Form) Fieldset(title string, fn func(f *Form)) *Fieldset {
	children := f.capture("fieldset", fn)
	r := f.root()
	r.fieldsetSeq++
	n := &layoutNode{kind: "fieldset", key: fmt.Sprintf("fieldset-%d", r.fieldsetSeq), title: title, children: children}
	f.nodes = append(f.nodes, n)
	return &Fieldset{n}
}

// Collapsed starts the fieldset closed. Collapsing never skips validation.
func (fs *Fieldset) Collapsed() *Fieldset { fs.n.collapsed = true; return fs }

// Row puts fields side by side (see Field.Width). It holds fields only.
func (f *Form) Row(fn func(f *Form)) {
	f.nodes = append(f.nodes, &layoutNode{kind: "row", children: f.capture("row", fn)})
}

// Columns splits the area into columns; declare each with Column.
type Columns struct{ scope *Form }

// Columns lays out columns side by side.
func (f *Form) Columns(fn func(c *Columns)) {
	scope := &Form{top: f.root(), context: "columns"}
	if f.context == "row" || f.context == "columns" {
		panic("brume: Invalid nested form structure in " + f.context)
	}
	if fn != nil {
		fn(&Columns{scope})
	}
	f.nodes = append(f.nodes, &layoutNode{kind: "columns", children: scope.nodes})
}

// Column is one column, width 1 to 12 of 12.
func (c *Columns) Column(width int, fn func(f *Form)) {
	if width < 1 || width > 12 {
		panic("brume: column() requires columns() and a width from 1 to 12.")
	}
	c.scope.nodes = append(c.scope.nodes, &layoutNode{kind: "column", width: width, children: c.scope.capture("column", fn)})
}

// Divider draws a line, with a label when label is not empty. Not in a row.
func (f *Form) Divider(label string) {
	if f.context == "row" || f.context == "columns" {
		panic("brume: Divider cannot be used here.")
	}
	f.nodes = append(f.nodes, &layoutNode{kind: "divider", label: label})
}

// nodesSchema is the protocol's FormNode list for nodes, for rec (nil on create).
func nodesSchema(nodes []node, locale string, rec source.Record, edit bool, optionsURL string) ([]any, error) {
	out := []any{}
	for _, n := range nodes {
		if fld, ok := n.(*Field); ok {
			if fld.idField && !edit {
				continue
			}
			def, err := fld.schemaFor(locale, rec, edit, optionsURL)
			if err != nil {
				return nil, err
			}
			out = append(out, newObj().set("type", "field").set("field", def))
			continue
		}
		s, err := n.(*layoutNode).schema(locale, rec, edit, optionsURL)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func (n *layoutNode) schema(locale string, rec source.Record, edit bool, optionsURL string) (*obj, error) {
	if n.kind == "divider" {
		o := newObj().set("type", "divider")
		if n.label != "" {
			o.set("label", n.label)
		}
		return o, nil
	}
	children, err := nodesSchema(n.children, locale, rec, edit, optionsURL)
	if err != nil {
		return nil, err
	}
	switch n.kind {
	case "column":
		return newObj().set("width", n.width).set("children", children), nil
	case "columns":
		return newObj().set("type", "columns").set("columns", children), nil
	case "row":
		return newObj().set("type", "row").set("children", children), nil
	case "group":
		// Presentation only: every field in it carries the same condition.
		return newObj().set("type", "group").set("showWhen", *combined(n.cascades, nil)).set("children", children), nil
	}
	o := newObj().set("type", n.kind).set("key", n.key).set("title", n.title)
	if n.kind == "section" {
		if n.description != "" {
			o.set("description", n.description)
		}
		if n.showWhen != nil {
			o.set("showWhen", *n.showWhen)
		}
	}
	if n.collapsed {
		o.set("collapsed", true)
	}
	return o.set("children", children), nil
}
