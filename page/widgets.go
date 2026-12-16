package page

// Node is a widget in a custom page body.
type Node map[string]any

// LayoutColumn occupies Width tracks of a twelve-track row.
type LayoutColumn struct {
	Width    int    `json:"width"`
	Children []Node `json:"children"`
}

// Column stacks the supplied children vertically.
func Column(width int, children ...Node) LayoutColumn {
	if width < 1 || width > 12 {
		panic("brume: column width must be 1..12")
	}
	if children == nil {
		children = []Node{}
	}
	return LayoutColumn{width, children}
}

// Row places one to twelve columns side by side.
func Row(columns ...LayoutColumn) Node {
	if len(columns) < 1 || len(columns) > 12 {
		panic("brume: row needs 1..12 columns")
	}
	return Node{"type": "row", "columns": columns}
}

// Stat shows a number or a preformatted string. Metric keys use lowercase letters, digits and hyphens.
func Stat[T ~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~float32 | ~float64 | ~string](key, title string, value T) Node {
	return Node{"type": "metric", "kind": "stat", "key": key, "title": title, "props": map[string]any{"value": value}}
}

// Series selects a numeric column in each data point.
type Series struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// Line plots one or more series against xKey.
func Line(key, title, xKey string, series []Series, data []map[string]any) Node {
	if len(series) == 0 {
		panic("brume: line needs a series")
	}
	if data == nil {
		data = []map[string]any{}
	}
	return Node{"type": "metric", "kind": "line", "key": key, "title": title, "props": map[string]any{"xKey": xKey, "series": series, "data": data}}
}

// MetricError renders the metric's failure state without exposing a backend error.
func MetricError(kind, key, title string) Node {
	return Node{"type": "metric", "kind": kind, "key": key, "title": title, "error": true}
}

// Header describes a read-only table column.
type Header struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Align string `json:"align,omitempty"`
}

// Table renders rows keyed by header key. Cells may contain strings, links or badge objects.
func Table(columns []Header, rows []map[string]any) Node {
	if columns == nil {
		columns = []Header{}
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	return Node{"type": "table", "columns": columns, "rows": rows}
}

// Link builds a table cell linking to a detail page.
func Link(text, href string) map[string]string {
	return map[string]string{"type": "link", "text": text, "href": href}
}

// Button navigates to href.
func Button(label, href string) Node { return Node{"type": "button", "label": label, "href": href} }

// Component references a React component registered in the application's frontend.
func Component(name string, props map[string]any) Node {
	n := Node{"type": "component", "name": name}
	if props != nil {
		n["props"] = props
	}
	return n
}
