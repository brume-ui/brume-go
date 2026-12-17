package grid

import (
	"slices"

	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// RowTool omits the link on rows where URL returns "". Authorize the target route separately.
type RowTool struct {
	Key     string                     `json:"key"`
	Kind    string                     `json:"kind"`
	Label   string                     `json:"label"`
	Icon    string                     `json:"icon,omitempty"`
	Title   string                     `json:"title,omitempty"`
	Exposed bool                       `json:"exposed,omitempty"`
	NewTab  bool                       `json:"newTab,omitempty"`
	URL     func(source.Record) string `json:"-"`
}
type columnGroup struct {
	Label string   `json:"label"`
	Keys  []string `json:"keys"`
}

func (g *Grid) RowTool(t RowTool) *Grid {
	if t.Key == "" || t.URL == nil || t.Label == "" || !slices.Contains([]string{"link", "modal", "dialogForm", "dialogTable"}, t.Kind) || (t.Kind == "modal" || t.Kind == "dialogTable") && t.Title == "" {
		panic("brume: invalid row tool")
	}
	for _, other := range g.rowTools {
		if other.Key == t.Key {
			panic("brume: duplicate row tool")
		}
	}
	g.rowTools = append(g.rowTools, t)
	return g
}

// Toolbar places widgets before the current user's authorized tool actions.
func (g *Grid) Toolbar(nodes ...page.Node) *Grid {
	for _, node := range nodes {
		kind, _ := node["type"].(string)
		if !slices.Contains([]string{"button", "dropdown", "modal", "dialogForm", "dialogTable"}, kind) {
			panic("brume: invalid toolbar widget")
		}
	}
	g.toolbar = append(g.toolbar, nodes...)
	return g
}
func (g *Grid) ColumnGroup(label string, keys ...string) *Grid {
	if len(keys) == 0 {
		panic("brume: empty column group")
	}
	g.groups = append(g.groups, columnGroup{label, slices.Clone(keys)})
	return g
}
func (g *Grid) addTools(doc map[string]any, locale string) {
	actions := doc["actions"].(map[string]any)
	if len(g.toolbar) > 0 {
		nodes := slices.Clone(g.toolbar)
		for _, def := range actions["tools"].([]actionDef) {
			nodes = append(nodes, page.Node{"type": "action", "key": def.Key})
		}
		doc["toolbar"] = nodes
	}
	if len(g.rowTools) > 0 {
		for _, def := range actions["row"].([]actionDef) {
			for _, t := range g.rowTools {
				if def.Key == t.Key {
					panic("brume: row action conflicts with tool")
				}
			}
		}
		doc["rowTools"] = g.rowTools
	}
	seen := map[string]bool{}
	for _, group := range g.groups {
		first := slices.IndexFunc(g.columns, func(c *Column) bool { return c.key == group.Keys[0] })
		for i, key := range group.Keys {
			if first < 0 || first+i >= len(g.columns) || seen[key] || g.columns[first+i].key != key || g.columns[first].fixed != g.columns[first+i].fixed {
				panic("brume: group columns must be adjacent, disjoint and fixed to the same side")
			}
			seen[key] = true
		}
	}
	if len(g.groups) > 0 {
		doc["columnGroups"] = g.groups
	}
	var filters []map[string]any
	columns := doc["columns"].([]map[string]any)
	for _, fl := range g.filters.all {
		if fl.header == "" {
			continue
		}
		i := slices.IndexFunc(g.columns, func(c *Column) bool { return c.key == fl.header })
		if i < 0 || columns[i]["filter"] != nil {
			panic("brume: unknown or duplicate header filter")
		}
		columns[i]["filter"] = fl.key
		filters = append(filters, fl.schema(locale))
	}
	if len(filters) > 0 {
		doc["columnFilters"] = filters
	}
}

func (fl *Filter) Header(column string) *Filter {
	if column == "" || fl.placement != "panel" {
		panic("brume: header requires a panel filter and a column")
	}
	fl.header = column
	return fl
}

// Where transforms a parsed filter into data-source predicates. Field names must be host constants.
func (f *Filters) Where(key, label string, build func(any) []source.Condition) *Filter {
	if build == nil {
		panic("brume: missing filter callback")
	}
	fl := f.Equal(key, label)
	fl.build = build
	return fl
}
func (f *Filters) WhereBetween(key, label string, build func(start, end *string) []source.Condition) *Filter {
	if build == nil {
		panic("brume: missing range callback")
	}
	fl := f.Between(key, label)
	fl.build = func(v any) []source.Condition {
		c := condition(fl.field, "between", v, fl.in.valueKind())
		return build(c.Start, c.End)
	}
	return fl
}
func (f *Filters) special(key, label string, op source.Op, path string) *Filter {
	fl := f.Equal(key, label)
	fl.build = func(v any) []source.Condition {
		return []source.Condition{{Field: fl.field, Op: op, Value: v, JSONPath: path}}
	}
	return fl
}
func (f *Filters) Day(key, label string) *Filter   { return f.special(key, label, source.Day, "") }
func (f *Filters) Month(key, label string) *Filter { return f.special(key, label, source.Month, "") }
func (f *Filters) Year(key, label string) *Filter  { return f.special(key, label, source.Year, "") }
func (f *Filters) FindInSet(key, label string) *Filter {
	return f.special(key, label, source.FindInSet, "")
}
func (f *Filters) JSON(key, label, path string) *Filter {
	return f.special(key, label, source.JSONEq, path)
}
