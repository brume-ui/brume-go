package form

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/internal/phpval"
)

// The checkbox tree's limits (TreeModel::MAX_OPTIONS, MAX_DEPTH).
const (
	treeMaxOptions = 2000
	treeMaxDepth   = 20
)

// treeOption is one node of a tree's flat depth-first option list: depth 0 is a root and each
// depth is at most the previous plus one; a node is a parent when the next option is deeper.
type treeOption struct {
	value, label string
	depth        int
	disabled     bool
}

// MarshalJSON is the wire option {value, label, depth, disabled?}.
func (o treeOption) MarshalJSON() ([]byte, error) {
	out := newObj().set("value", o.value).set("label", o.label).set("depth", o.depth)
	if o.disabled {
		out.set("disabled", true)
	}
	return json.Marshal(out)
}

// treeCanonical is TreeModel::canonical, mirrored from the browser (checkbox-tree-model.ts): the
// value's known string ids in option order, without duplicates. In leaves and all mode a checked
// parent expands to its unlocked leaves (a node is locked when it or an ancestor is disabled) and
// a checked leaf stays even when locked; all mode also keeps every parent whose leaves are all in.
// Independent mode keeps exactly the checked known ids.
func treeCanonical(options []treeOption, value []any, mode string) []string {
	n := len(options)
	end := make([]int, n)
	isParent := make([]bool, n)
	locked := make([]bool, n)
	index := map[string]int{}
	var stack []int
	for i, o := range options {
		end[i] = n
		for len(stack) > 0 && options[stack[len(stack)-1]].depth >= o.depth {
			end[stack[len(stack)-1]] = i
			stack = stack[:len(stack)-1]
		}
		p := -1
		if len(stack) > 0 {
			p = stack[len(stack)-1]
			isParent[p] = true
		}
		locked[i] = o.disabled || mode != "independent" && p >= 0 && locked[p]
		if _, ok := index[o.value]; !ok {
			index[o.value] = i
		}
		stack = append(stack, i)
	}
	on := make([]bool, n)
	for _, id := range value {
		if s, ok := id.(string); ok {
			if i, known := index[s]; known {
				on[i] = true
			}
		}
	}
	result := []string{}
	if mode == "independent" {
		for i, o := range options {
			if on[i] {
				result = append(result, o.value)
			}
		}
		return result
	}
	// Parents expand to their unlocked leaves.
	leaf := make([]bool, n)
	for i := range options {
		if !on[i] {
			continue
		}
		if !isParent[i] {
			leaf[i] = true
			continue
		}
		for j := i + 1; j < end[i]; j++ {
			if !isParent[j] && !locked[j] {
				leaf[j] = true
			}
		}
	}
	full := make([]bool, n)
	if mode == "all" {
		// A parent is in when all of its leaves are, locked ones included.
		present, total := make([]int, n+1), make([]int, n+1)
		for i := range options {
			total[i+1], present[i+1] = total[i], present[i]
			if !isParent[i] {
				total[i+1]++
				if leaf[i] {
					present[i+1]++
				}
			}
		}
		for i := range options {
			full[i] = isParent[i] && present[end[i]]-present[i+1] == total[end[i]]-total[i+1]
		}
	}
	for i, o := range options {
		if isParent[i] && full[i] || !isParent[i] && leaf[i] {
			result = append(result, o.value)
		}
	}
	return result
}

// treeUnknown is TreeModel::unknown: the ids of value that are not a string option value.
func treeUnknown(options []treeOption, value []any) []any {
	var out []any
	for _, id := range value {
		s, ok := id.(string)
		if !ok || !slices.ContainsFunc(options, func(o treeOption) bool { return o.value == s }) {
			out = append(out, id)
		}
	}
	return out
}

// assertTreeOptions is TreeModel::assertOptions: at most 2000 options, depths from 0 to 20 each
// at most one deeper than the one before, no duplicate value.
func assertTreeOptions(options []treeOption) error {
	if len(options) > treeMaxOptions {
		return treeError(fmt.Sprintf("A tree holds at most %d nodes.", treeMaxOptions))
	}
	seen := map[string]bool{}
	previous := -1
	for i, o := range options {
		if o.depth < 0 || o.depth > treeMaxDepth {
			return treeError(fmt.Sprintf("Tree node %d needs a string value and a depth from 0 to %d.", i, treeMaxDepth))
		}
		if o.depth > previous+1 {
			return treeError(fmt.Sprintf("Tree node %s is deeper than its predecessor allows.", o.value))
		}
		if seen[o.value] {
			return treeError("Duplicate tree node id: " + o.value)
		}
		seen[o.value] = true
		previous = o.depth
	}
	return nil
}

// treeError is a refused declaration or node list, in TreeModel's own words (InvalidArgumentException).
type treeError string

func (e treeError) Error() string { return string(e) }

// treeColumns are the row attributes a tree reads; disabled "" reads none.
type treeColumns struct {
	id, title, parent, disabled string
}

// treeNode is one row read by treeFromRows.
type treeNode struct {
	label    string
	parent   *string
	disabled bool
}

// treeFromRows is TreeModel::fromRows: the flat depth-first options of rows. A row without an id
// is skipped; a parent that is empty, rootParent (compared as strings, nil for none) or not among
// the ids makes a root; children keep the row order. A non-scalar id, a duplicate id, more than
// 2000 nodes, a depth beyond 20 or a cycle (named by its ids) is an error.
func treeFromRows(rows []map[string]any, cols treeColumns, rootParent *string) ([]treeOption, error) {
	nodes := map[string]treeNode{}
	var order []string
	for _, row := range rows {
		raw := dataGet(row, cols.id)
		if raw == nil || raw == "" {
			continue
		}
		id, ok := treeScalar(raw)
		if !ok {
			return nil, treeError("Tree ids must be strings or numbers.")
		}
		if _, dup := nodes[id]; dup {
			return nil, treeError("Duplicate tree node id: " + id)
		}
		if len(nodes) >= treeMaxOptions {
			return nil, treeError(fmt.Sprintf("A tree holds at most %d nodes.", treeMaxOptions))
		}
		node := treeNode{}
		node.label, _ = treeScalar(dataGet(row, cols.title))
		if p, ok := treeScalar(dataGet(row, cols.parent)); ok && p != "" {
			node.parent = &p
		}
		node.disabled = cols.disabled != "" && truthy(dataGet(row, cols.disabled))
		nodes[id] = node
		order = append(order, id)
	}
	children := map[string][]string{}
	var roots []string
	for _, id := range order {
		p := nodes[id].parent
		_, known := nodes[deref(p)]
		if p == nil || rootParent != nil && *p == *rootParent || !known {
			roots = append(roots, id)
		} else {
			children[*p] = append(children[*p], id)
		}
	}
	type entry struct {
		id    string
		depth int
	}
	options := []treeOption{}
	var stack []entry
	for i := len(roots) - 1; i >= 0; i-- {
		stack = append(stack, entry{roots[i], 0})
	}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		node := nodes[e.id]
		options = append(options, treeOption{value: e.id, label: node.label, depth: e.depth, disabled: node.disabled})
		kids := children[e.id]
		for i := len(kids) - 1; i >= 0; i-- {
			stack = append(stack, entry{kids[i], e.depth + 1})
		}
	}
	if len(options) < len(nodes) {
		reached := map[string]bool{}
		for _, o := range options {
			reached[o.value] = true
		}
		return nil, treeError("Tree rows form a cycle: " + strings.Join(treeCycle(nodes, order, reached), ", "))
	}
	if err := assertTreeOptions(options); err != nil {
		return nil, err
	}
	return options, nil
}

// treeCycle is TreeModel::cycle: the ids on the cycles among the nodes the walk from the roots
// never reached, in the order the walks meet them.
func treeCycle(nodes map[string]treeNode, order []string, reached map[string]bool) []string {
	var members []string
	member := map[string]bool{}
	for _, start := range order {
		if reached[start] {
			continue
		}
		var path []string
		onPath := map[string]bool{}
		id, ok := start, true
		for ok && !onPath[id] {
			path = append(path, id)
			onPath[id] = true
			var node treeNode
			if node, ok = nodes[id]; ok {
				if node.parent == nil {
					ok = false
				} else {
					id = *node.parent
					_, ok = nodes[id]
				}
			}
		}
		// The walk ended on a repeat (a cycle) or at a descendant of one already known.
		if onPath[id] && ok {
			for _, m := range path[slices.Index(path, id):] {
				if !member[m] {
					member[m] = true
					members = append(members, m)
				}
			}
		}
	}
	return members
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// treeScalar is PHP's (string) cast of a scalar row value (is_scalar): a string, a bool, an
// integer or a float; ok false for anything else (nil included).
func treeScalar(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool, float64:
		return phpval.String(x), true
	case float32:
		return phpval.Float(float64(x)), true
	case json.Number:
		return phpval.String(normalizeValue(x)), true
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(rv.Uint(), 10), true
	}
	return "", false
}

// treeStoredID is one stored tree id as Tree::normalizeValue keeps it: a string as is, an integer
// as its digits. A float64 with an integer value (what encoding/json gives a host for a JSON
// integer) counts as an integer; any other value is dropped (ok false).
func treeStoredID(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool, float32:
		return "", false
	case float64:
		if x != math.Trunc(x) || math.Abs(x) > 1<<53 {
			return "", false
		}
		return strconv.FormatInt(int64(x), 10), true
	case json.Number:
		n, ok := normalizeValue(x).(int64)
		return strconv.FormatInt(n, 10), ok
	}
	s, ok := treeScalar(v)
	return s, ok
}
