package form

import (
	"fmt"
	"github.com/brume-ui/brume-go/page"
	"log/slog"
	"maps"
	"slices"

	"github.com/brume-ui/brume-go/source"
)

// node is a *Field or a *layoutNode.
type node any

// layoutNode is a section, fieldset, row, columns, column, divider, block, html, button, embeds or
// group (a when() branch).
type layoutNode struct {
	kind        string
	widget      *obj
	key         string
	title       string
	description string
	name        string // embeds only: its path relative to the block it sits in
	label       string // a divider's, an html node's, a button's or an embeds block's
	showWhen    *Condition
	collapsed   bool
	width       int
	children    []node
	cascades    []cascade // group only: the branches it stands for, outermost first

	html      func(source.Record) string // html only
	href      func(source.Record) string // button only; a literal URL was checked when declared
	newTab    bool
	secondary bool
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
	scope := &Form{top: f.root(), context: "columns", prefix: f.prefix}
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

// Block groups nodes with no box around them, under title when it is not empty. It is layout
// only, like Fieldset, but has no key. Not in a row or columns.
func (f *Form) Block(title string, fn func(f *Form)) *Form {
	f.nodes = append(f.nodes, &layoutNode{kind: "block", title: title, children: f.capture("block", fn)})
	return f
}

// HTML shows html as declared, under label when it is not empty. Nothing is sanitised here: the
// renderer's whitelist is authoritative, as in brume-laravel. Not in a row or columns.
func (f *Form) HTML(html string, label string) *Form {
	return f.HTMLFunc(func(source.Record) string { return html }, label)
}

// HTMLFunc is HTML with the markup made from the record being edited (nil on create).
func (f *Form) HTMLFunc(fn func(rec source.Record) string, label string) *Form {
	if f.context == "row" || f.context == "columns" {
		panic("brume: Html block cannot be used here.")
	}
	if fn == nil {
		panic("brume: HTMLFunc needs a function.")
	}
	f.nodes = append(f.nodes, &layoutNode{kind: "html", html: fn, label: label})
	return f
}

// ButtonNode is a link styled as a button. It has no value and is not a field.
type ButtonNode struct{ n *layoutNode }

// Button adds a link styled as a button to href: an absolute http(s) URL or a path starting with
// a single "/" (no mailto:, tel:, javascript: or //host). Any other href panics. Not in a row or
// columns.
func (f *Form) Button(label, href string) *ButtonNode {
	f.buttonContext()
	if !isButtonHref(href) {
		panic("brume: " + buttonHrefMessage(label))
	}
	return f.button(label, func(source.Record) string { return href })
}

// ButtonFunc is Button with the URL made from the record being edited (nil on create). A URL that
// Button would refuse is logged and the button is left out of the page, so data cannot break it.
func (f *Form) ButtonFunc(label string, fn func(rec source.Record) string) *ButtonNode {
	f.buttonContext()
	if fn == nil {
		panic("brume: ButtonFunc needs a function.")
	}
	return f.button(label, fn)
}

func (f *Form) buttonContext() {
	if f.context == "row" || f.context == "columns" {
		panic("brume: Button cannot be used here.")
	}
}

func (f *Form) button(label string, href func(source.Record) string) *ButtonNode {
	n := &layoutNode{kind: "button", label: label, href: href}
	f.nodes = append(f.nodes, n)
	return &ButtonNode{n}
}

func buttonHrefMessage(label string) string {
	return `Form button "` + label + `" needs an absolute http(s) URL or a path starting with a single "/".`
}

// NewTab opens the link in a new tab.
func (b *ButtonNode) NewTab() *ButtonNode { b.n.newTab = true; return b }

// Secondary styles the button as a secondary one.
func (b *ButtonNode) Secondary() *ButtonNode { b.n.secondary = true; return b }

// render is what the nodes of a page are rendered for.
type render struct {
	locale     string
	rec        source.Record // nil on create
	edit       bool
	optionsURL string
	logger     *slog.Logger // nil: slog's default

	mapSettings MapSettings // the map defaults (Env.Map)
	geocodeURL  string      // the address search endpoint of Leaflet maps; "" for none (Env.GeocodeURL)
	captchaURL  string      // the captcha image route (Env.CaptchaURL)

	// prefix is the template prefix of the fields rendered: "" at the root, "items.*." in the
	// rows of items (a remote field's endpoint names its template).
	prefix string
}

// nodesSchema is the protocol's FormNode list for nodes. A node whose schema is nil (a button
// whose URL func gave a bad URL) is left out.
func nodesSchema(nodes []node, r render) ([]any, error) {
	out := []any{}
	for _, n := range nodes {
		if fld, ok := n.(*Field); ok {
			if fld.idField && !r.edit {
				continue
			}
			def, err := fld.schemaFor(r)
			if err != nil {
				return nil, err
			}
			out = append(out, newObj().set("type", "field").set("field", def))
			continue
		}
		s, err := n.(*layoutNode).schema(r)
		if err != nil {
			return nil, err
		}
		if s != nil {
			out = append(out, s)
		}
	}
	return out, nil
}

func (n *layoutNode) schema(r render) (*obj, error) {
	switch n.kind {
	case "widget":
		return n.widget, nil
	case "divider":
		o := newObj().set("type", "divider")
		if n.label != "" {
			o.set("label", n.label)
		}
		return o, nil
	case "html":
		o := newObj().set("type", "html").set("html", n.html(r.rec))
		if n.label != "" {
			o.set("label", n.label)
		}
		return o, nil
	case "button":
		href := n.href(r.rec)
		if !isButtonHref(href) {
			logger := r.logger
			if logger == nil {
				logger = slog.Default()
			}
			logger.Error("brume: form button left out", "err", buttonHrefMessage(n.label))
			return nil, nil
		}
		o := newObj().set("type", "button").set("label", n.label).set("href", href)
		if n.newTab {
			o.set("newTab", true)
		}
		if n.secondary {
			o.set("variant", "secondary")
		}
		return o, nil
	}
	children, err := nodesSchema(n.children, r)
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
	case "embeds":
		return newObj().set("type", "embeds").set("name", n.name).set("label", n.label).set("children", children), nil
	case "group":
		// Presentation only: every field in it carries the same condition.
		return newObj().set("type", "group").set("showWhen", *combined(n.cascades, nil)).set("children", children), nil
	case "block":
		o := newObj().set("type", "block")
		if n.title != "" {
			o.set("title", n.title)
		}
		return o.set("children", children), nil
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

// Widget adds a display-only node. It never participates in validation or persistence.
func (f *Form) Widget(w page.Node) *Form {
	if f.context == "row" || f.context == "columns" {
		panic("brume: Widget cannot be used here.")
	}
	switch w["type"] {
	case "alert", "callout", "markdown", "code", "table":
	default:
		panic("brume: expected an alert, callout, markdown, code or table widget")
	}
	o := newObj().set("type", w["type"])
	for _, k := range slices.Sorted(maps.Keys(w)) {
		if k != "type" {
			o.set(k, w[k])
		}
	}
	f.nodes = append(f.nodes, &layoutNode{kind: "widget", widget: o})
	return f
}
