package grid

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"github.com/brume-ui/brume-go/source"
)

// hierarchy is the tree of a TreeView grid, built from its rows in sibling order (the order field
// ascending, NULLs last, ties by key), as brume-laravel's Ordering\Tree.
//
// A row is a root when its parent is NULL or the tree's root value, when its parent is not one of
// the rows (an orphan: deleted, or outside the Source's scope), or when it sits on a parent
// cycle; so every row shows exactly once and nothing loops. Ids are normalized keys; a row whose
// key repeats is kept once, the first time.
type hierarchy struct {
	rows     map[string]source.Record
	parents  map[string]string   // the parent each row is shown under; "" for a root
	kids     map[string][]string // children by parent, "" holding the roots
	depths   map[string]int
	heights  map[string]int
	ordered  []string
	inserted []string // ids in sibling order, each once
	orderBy  string   // the order field, read by value
}

// newHierarchy builds the tree of rows (in sibling order) keyed by key, whose parent is in
// parentField. root is the stored parent value meaning "top level" (nil: only NULL); it matches
// as a string, so 0 and "0" both match a stored int64(0). A row whose key is not a valid key is
// left out: treeRows refuses those first. orderField is the field value reads; the rows are
// already in its order.
func newHierarchy(rows []source.Record, key source.Key, parentField, orderField string, root any) *hierarchy {
	h := &hierarchy{
		orderBy: orderField,
		rows:    map[string]source.Record{},
		parents: map[string]string{},
		kids:    map[string][]string{"": {}},
		depths:  map[string]int{},
		heights: map[string]int{},
	}
	for _, r := range rows {
		id, ok := source.NormalizeKey(key, r[key.Field])
		if !ok {
			continue
		}
		// A join that repeats a row keeps it once.
		if _, seen := h.rows[id]; !seen {
			h.rows[id] = r
			h.inserted = append(h.inserted, id)
		}
	}
	for _, id := range h.inserted {
		p := h.rows[id][parentField]
		if p == nil || root != nil && scalarString(p) == scalarString(root) {
			h.parents[id] = ""
			continue
		}
		if pid, ok := source.NormalizeKey(key, p); ok {
			if _, found := h.rows[pid]; found {
				h.parents[id] = pid
				continue
			}
		}
		h.parents[id] = ""
	}
	h.breakCycles()
	for _, id := range h.inserted {
		p := h.parents[id]
		h.kids[p] = append(h.kids[p], id)
	}
	h.walk("", 0)
	return h
}

// order is the rows depth first, siblings in order.
func (h *hierarchy) order() []string { return slices.Clone(h.ordered) }

func (h *hierarchy) has(id string) bool { _, ok := h.rows[id]; return ok }

// row is the record of id; nil when the tree does not have it.
func (h *hierarchy) row(id string) source.Record { return h.rows[id] }

// value is id's stored order value, as the Source returned it.
func (h *hierarchy) value(id string) any { return h.rows[id][h.orderBy] }

// parent is the id of the row id is shown under; false for a root (or a row the tree does not
// have).
func (h *hierarchy) parent(id string) (string, bool) {
	p := h.parents[id]
	return p, p != ""
}

// children are parent's children in order; "" asks for the roots.
func (h *hierarchy) children(parent string) []string { return slices.Clone(h.kids[parent]) }

// depth is 1 for a root; 0 for a row the tree does not have.
func (h *hierarchy) depth(id string) int { return h.depths[id] }

// height is the levels the row and its descendants take: 1 for a leaf.
func (h *hierarchy) height(id string) int { return h.heights[id] }

// within reports whether id is ancestor or lies below it.
func (h *hierarchy) within(id, ancestor string) bool {
	if !h.has(id) {
		return false
	}
	for cur := id; cur != ""; cur = h.parents[cur] {
		if cur == ancestor {
			return true
		}
	}
	return false
}

// breakCycles makes every row on a parent cycle a root. Each row is walked up once (marked
// walking, then done), so this is linear.
func (h *hierarchy) breakCycles() {
	const walking, done = 1, 2
	state := map[string]int{}
	for _, start := range h.inserted {
		var path []string
		cur := start
		for cur != "" && state[cur] == 0 {
			state[cur] = walking
			path = append(path, cur)
			cur = h.parents[cur]
		}
		if cur != "" && state[cur] == walking {
			for _, member := range path[slices.Index(path, cur):] {
				h.parents[member] = ""
			}
		}
		for _, id := range path {
			state[id] = done
		}
	}
}

// walk records the depth-first order and the depth and height of parent's descendants; it
// returns the height of the tallest child.
func (h *hierarchy) walk(parent string, depth int) int {
	tallest := 0
	for _, id := range h.kids[parent] {
		h.ordered = append(h.ordered, id)
		h.depths[id] = depth + 1
		h.heights[id] = 1 + h.walk(id, depth+1)
		tallest = max(tallest, h.heights[id])
	}
	return tallest
}

// scalarString is v as PHP's (string) cast writes a scalar: integers in decimal, floats without
// a trailing ".0", bools as "1" and "".
func scalarString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case bool:
		if x {
			return "1"
		}
		return ""
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(rv.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(rv.Float(), 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// treeRows is the tree of every Source row, read in one query in sibling order (the order field
// NULLs last, then the key), with no search, filter, paging or count. An unlocked read is cached
// on the grid for the request, as Laravel's builtTree; lock reads with Query.Lock (inside the
// reorder transaction) and is never cached. A row whose key cannot be a row id is an error.
func (g *Grid) treeRows(ctx context.Context, lock bool) (*hierarchy, error) {
	if g.tree == nil {
		return nil, fmt.Errorf("brume: the grid has no TreeView")
	}
	if !lock && g.builtTree != nil {
		return g.builtTree, nil
	}
	key := g.src.Key()
	q := source.Query{Sort: g.orderingSort(), NoCount: true, Lock: lock}
	res, err := g.src.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	for _, r := range res.Rows {
		if _, err := g.rowID(r); err != nil {
			return nil, err
		}
	}
	h := newHierarchy(res.Rows, key, g.tree.parent, g.orderDecl.column, g.tree.opts.Root)
	if !lock {
		g.builtTree = h
	}
	return h, nil
}

// treeRowsSchema is a tree page's rows: every row of the tree depth first, each the normal row
// plus _meta.parent, the id (as row.id writes it) of the row it is shown under; null for a root,
// whatever the table stores for one.
func (g *Grid) treeRowsSchema(ctx context.Context, rowActions []*Action, editURL func(rec source.Record, id string) string) ([]map[string]any, error) {
	h, err := g.treeRows(ctx, false)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(h.ordered))
	for _, id := range h.ordered {
		row, err := g.row(h.row(id), rowActions, editURL)
		if err != nil {
			return nil, err
		}
		var parent any
		if p, ok := h.parent(id); ok {
			if parent, err = g.rowID(h.row(p)); err != nil {
				return nil, err
			}
		}
		meta, _ := row["_meta"].(map[string]any)
		if meta == nil {
			meta = map[string]any{}
		}
		meta["parent"] = parent
		row["_meta"] = meta
		rows = append(rows, row)
	}
	return rows, nil
}
