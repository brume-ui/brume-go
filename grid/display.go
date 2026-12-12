package grid

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/brume-ui/brume-go/source"
)

// tones are the Display tones the schema allows.
var tones = []string{"neutral", "accent", "success", "warning", "danger", "info"}

// LabelOption shows the value Value as Label in Tone ("" takes the column's tone).
type LabelOption struct {
	Value, Label, Tone string
}

// TableColumn is a column of a Table display or a TableContent: the row key and its heading.
type TableColumn struct {
	Key, Label string
}

// Content is what an Expand or Modal cell opens: TextContent, TableContent or
// ComponentContent. The zero Content means none: the cell shows its value.
type Content struct {
	node map[string]any
	err  error
}

// TextContent is plain text.
func TextContent(s string) Content {
	return Content{node: map[string]any{"type": "text", "text": s}}
}

// TableContent is a small table of rows showing only the declared columns, so nothing else on
// a row reaches the page. Each cell must be a scalar or nil.
func TableContent(cols []TableColumn, rows []source.Record) Content {
	if len(cols) == 0 {
		panic("brume: TableContent needs at least one column")
	}
	table, err := tableRows(cols, rows)
	return Content{node: map[string]any{"type": "table", "columns": tableColumnsSchema(cols), "rows": table}, err: err}
}

// ComponentContent is a frontend component from the page's registry.
func ComponentContent(name string, props map[string]any) Content {
	return Content{node: componentRef(name, props)}
}

// Label shows the value (or each value of a list) as a label. Each option maps a value to its
// label and tone; a value outside them shows as it is in neutral. Without options every value
// shows in tone ("" is neutral). A bool value is sent as 1 or 0, so options "1" and "0" match.
func (c *Column) Label(tone string, opts ...LabelOption) *Column {
	tone = c.checkTone(tone)
	if len(opts) == 0 {
		return c.useDisplay(map[string]any{"type": "label", "tone": tone})
	}
	options := map[string]any{}
	for _, o := range opts {
		t := tone
		if o.Tone != "" {
			t = c.checkTone(o.Tone)
		}
		options[o.Value] = map[string]any{"label": o.Label, "tone": t}
	}
	return c.useDisplay(map[string]any{"type": "label", "options": options})
}

// Badge shows the value as a count-style badge in tone ("" is neutral).
func (c *Column) Badge(tone string) *Column {
	return c.useDisplay(map[string]any{"type": "badge", "tone": c.checkTone(tone)})
}

// Link shows the value as a link to href(row); "" or an unsafe scheme (javascript:, data:, ...)
// shows plain text.
func (c *Column) Link(href func(row source.Record) string, external bool) *Column {
	node := map[string]any{"type": "link"}
	if external {
		node["external"] = true
	}
	c.useDisplay(node)
	c.href = href
	return c
}

// Button shows the value as a button-styled link to href(row).
func (c *Column) Button(href func(row source.Record) string) *Column {
	c.useDisplay(map[string]any{"type": "link", "style": "button"})
	c.href = href
	return c
}

// Image shows the value, a URL or a list of URLs, as images; 0 leaves a size to the page.
// URLs with an unsafe scheme are dropped.
func (c *Column) Image(width, height int) *Column {
	node := map[string]any{"type": "image"}
	if c.bound(width, "Image width") {
		node["width"] = width
	}
	if c.bound(height, "Image height") {
		node["height"] = height
	}
	return c.useDisplay(node)
}

// Limit shows the first n characters; the whole text opens from 「…」.
func (c *Column) Limit(n int) *Column {
	if n < 1 {
		panic(fmt.Sprintf("brume: column %q: Limit needs a length of at least 1", c.key))
	}
	return c.useDisplay(map[string]any{"type": "limit", "length": n})
}

// Progress shows the value as a progress bar out of max.
func (c *Column) Progress(max float64) *Column {
	if max < 1 {
		panic(fmt.Sprintf("brume: column %q: Progress needs a max of at least 1", c.key))
	}
	return c.useDisplay(map[string]any{"type": "progress", "max": max})
}

// QRCode shows a button that opens the value as a QR code; 0 leaves the size to the page.
func (c *Column) QRCode(size int) *Column {
	node := map[string]any{"type": "qrcode"}
	if c.bound(size, "QRCode size") {
		node["size"] = size
	}
	return c.useDisplay(node)
}

// Copyable shows the value with a copy button.
func (c *Column) Copyable() *Column { return c.useDisplay(map[string]any{"type": "copyable"}) }

// Downloadable shows download links: the value is a URL, a map {"url": ..., "name": ...}, or a
// list of them. URLs with an unsafe scheme are dropped.
func (c *Column) Downloadable() *Column { return c.useDisplay(map[string]any{"type": "downloadable"}) }

// Expand adds a toggle that opens a full-width row with fn(row) under this one. The content is
// built for every row of the page; a zero Content shows the value.
func (c *Column) Expand(label string, fn func(row source.Record) Content) *Column {
	node := map[string]any{"type": "expand"}
	if label != "" {
		node["label"] = label
	}
	c.useDisplay(node)
	c.content = fn
	return c
}

// Modal adds a button that opens fn(row) in a dialog. The content is built for every row of the
// page; a zero Content shows the value.
func (c *Column) Modal(title, label string, fn func(row source.Record) Content) *Column {
	node := map[string]any{"type": "modal"}
	if label != "" {
		node["label"] = label
	}
	if title != "" {
		node["title"] = title
	}
	c.useDisplay(node)
	c.content = fn
	return c
}

// Table shows the value, a list of rows, as a small table of the declared columns only.
func (c *Column) Table(cols ...TableColumn) *Column {
	if len(cols) == 0 {
		panic(fmt.Sprintf("brume: column %q: Table needs at least one column", c.key))
	}
	c.useDisplay(map[string]any{"type": "table", "columns": tableColumnsSchema(cols)})
	c.tableColumns = cols
	return c
}

// Component renders the cell with a frontend component; the raw value stays in the row.
func (c *Column) Component(name string, props map[string]any) *Column {
	return c.useDisplay(componentRef(name, props))
}

// useDisplay sets the column's one display.
func (c *Column) useDisplay(node map[string]any) *Column {
	switch t := node["type"].(string); t {
	case "label", "image", "downloadable", "table":
		c.keepsRowID(strings.ToUpper(t[:1]) + t[1:])
	}
	if c.display != nil {
		panic(fmt.Sprintf("brume: column %q already has the %q display; a column has only one", c.key, c.display["type"]))
	}
	c.display = node
	return c
}

func (c *Column) displayType() string {
	if c.display == nil {
		return ""
	}
	return c.display["type"].(string)
}

// displaysList reports a display whose value may be a list (so Display may return one).
func (c *Column) displaysList() bool {
	switch c.displayType() {
	case "label", "image", "downloadable", "table":
		return true
	}
	return false
}

func (c *Column) checkTone(tone string) string {
	if tone == "" {
		return "neutral"
	}
	if !slices.Contains(tones, tone) {
		panic(fmt.Sprintf("brume: column %q: unknown tone %q; use one of %s", c.key, tone, strings.Join(tones, ", ")))
	}
	return tone
}

// bound reports whether a size is set (> 0); a negative one panics.
func (c *Column) bound(n int, what string) bool {
	if n < 0 {
		panic(fmt.Sprintf("brume: column %q: %s must be at least 1 (0 for none)", c.key, what))
	}
	return n > 0
}

func componentRef(name string, props map[string]any) map[string]any {
	node := map[string]any{"type": "component", "name": name}
	if len(props) > 0 {
		node["props"] = props
	}
	return node
}

func tableColumnsSchema(cols []TableColumn) []map[string]any {
	out := make([]map[string]any, len(cols))
	for i, col := range cols {
		out[i] = map[string]any{"key": col.Key, "label": col.Label}
	}
	return out
}

// cellValue is the row's value for the column: the field (as its editor works on it), then the
// Display closure, made JSON-safe and checked against what the display takes.
func (c *Column) cellValue(row source.Record) (any, error) {
	v := c.fieldValue(row)
	if c.value != nil {
		v = c.value(v, row)
	} else if !c.displaysList() {
		return normalize(v), nil
	}
	if c.displaysList() {
		return c.listValue(v)
	}
	v = normalize(v)
	if !isScalar(v) {
		return nil, fmt.Errorf("brume: column %q: Display must return a scalar or nil (a list only for the label, image, downloadable and table displays), not %T", c.key, v)
	}
	return v, nil
}

// listValue checks the value of a label, image, downloadable or table cell, so a nested object
// never reaches the page whole: a label takes scalars, an image URLs, a downloadable URLs or
// {url, name} maps, each alone or in a list; a table takes rows, cut to its columns.
func (c *Column) listValue(v any) (any, error) {
	typ := c.displayType()
	if typ == "table" {
		if v == nil {
			return nil, nil
		}
		rows, err := recordList(v)
		if err != nil {
			return nil, fmt.Errorf("brume: column %q: the table display takes a list of rows: %w", c.key, err)
		}
		return tableRows(c.tableColumns, rows)
	}
	v = normalize(v)
	if item, ok := listItem(typ, v); ok {
		return safeItem(typ, item), nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, fmt.Errorf("brume: column %q: the %s display cannot show a %T", c.key, typ, v)
	}
	items := []any{}
	for i := 0; i < rv.Len(); i++ {
		item, ok := listItem(typ, normalize(rv.Index(i).Interface()))
		if !ok {
			return nil, fmt.Errorf("brume: column %q: the %s display cannot show a %T in a list", c.key, typ, rv.Index(i).Interface())
		}
		// An item with an unsafe URL is left out.
		if item == nil {
			items = append(items, nil)
		} else if safe := safeItem(typ, item); safe != nil {
			items = append(items, safe)
		}
	}
	return items, nil
}

// listItem reports whether v is one item a list display takes (a file map made map[string]any).
func listItem(typ string, v any) (any, bool) {
	if isScalar(v) {
		return v, true
	}
	if typ == "downloadable" {
		if m, ok := fileItem(v); ok {
			return m, true
		}
	}
	return nil, false
}

// safeItem is the item as sent: a label's bool as 1/0, an image or download whose URL has an
// unsafe scheme as nil.
func safeItem(typ string, item any) any {
	switch typ {
	case "label":
		if b, ok := item.(bool); ok {
			if b {
				return 1
			}
			return 0
		}
	case "image", "downloadable":
		switch x := item.(type) {
		case string:
			if !safeHref(x) {
				return nil
			}
		case map[string]any:
			if !safeHref(x["url"].(string)) {
				return nil
			}
		}
	}
	return item
}

// fileItem reads {"url": string, "name"?: string} and nothing else.
func fileItem(v any) (map[string]any, bool) {
	m := map[string]any{}
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			m[k] = val
		}
	case map[string]string:
		for k, val := range x {
			m[k] = val
		}
	default:
		return nil, false
	}
	if _, ok := m["url"].(string); !ok {
		return nil, false
	}
	if name, ok := m["name"]; ok {
		if _, isString := name.(string); !isString {
			return nil, false
		}
	}
	for k := range m {
		if k != "url" && k != "name" {
			return nil, false
		}
	}
	return m, true
}

// recordList reads a list of rows: []source.Record, or any slice of map[string]any.
func recordList(v any) ([]source.Record, error) {
	if rows, ok := v.([]source.Record); ok {
		return rows, nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, fmt.Errorf("got %T", v)
	}
	rows := make([]source.Record, rv.Len())
	for i := range rows {
		r, ok := rv.Index(i).Interface().(map[string]any)
		if !ok {
			return nil, fmt.Errorf("item %d is a %T", i, rv.Index(i).Interface())
		}
		rows[i] = r
	}
	return rows, nil
}

// tableRows cuts each row down to the declared keys; each cell must be a scalar or nil.
func tableRows(cols []TableColumn, rows []source.Record) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		cells := make(map[string]any, len(cols))
		for _, col := range cols {
			cell := normalize(row[col.Key])
			if !isScalar(cell) {
				return nil, fmt.Errorf("brume: table column %q must hold a scalar or nil, not %T", col.Key, cell)
			}
			cells[col.Key] = cell
		}
		out = append(out, cells)
	}
	return out, nil
}

// atom is PHP's DateTimeInterface::ATOM: always a numeric offset, never "Z".
const atom = "2006-01-02T15:04:05-07:00"

// normalize makes a value JSON-safe the way Laravel does: a time as ATOM in its own location,
// bytes as a string, a fmt.Stringer as its string.
func normalize(v any) any {
	switch x := v.(type) {
	case time.Time:
		return x.Format(atom)
	case []byte:
		return string(x)
	case json.Number:
		return x
	case fmt.Stringer:
		return x.String()
	}
	return v
}

func isScalar(v any) bool {
	if v == nil {
		return true
	}
	if _, ok := v.(json.Number); ok {
		return true
	}
	switch reflect.TypeOf(v).Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

var (
	hrefNoise  = regexp.MustCompile(`[\x00-\x20\x7F]+`)
	hrefScheme = regexp.MustCompile(`^([a-z][a-z0-9+.\-]*):`)
)

// safeHref reports a URL the page may follow: http, https, mailto, tel or relative, never
// javascript: or data:, nor protocol-relative (//host, which leaves the site; browsers read a
// backslash there as a slash, so \\host and /\host too). Browsers ignore whitespace and control
// characters around and inside a scheme, so they are dropped before it is read.
func safeHref(href string) bool {
	compact := strings.ToLower(hrefNoise.ReplaceAllString(href, ""))
	if strings.HasPrefix(strings.ReplaceAll(compact, `\`, "/"), "//") {
		return false
	}
	m := hrefScheme.FindStringSubmatch(compact)
	return m == nil || slices.Contains([]string{"http", "https", "mailto", "tel"}, m[1])
}
