package form

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
)

// Path names the value a condition tests: a field of the form, by its path ("kind", "meta.color").
type Path struct {
	scope string
	path  string
}

// Root is the path of a field of the form, such as Root("kind").
func Root(path string) Path {
	if !conditionPathOK(path) {
		panic("brume: Invalid condition path.")
	}
	return Path{scope: "root", path: path}
}

// MarshalJSON writes the protocol's ConditionPath: {"scope","path"}.
func (p Path) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Scope string `json:"scope"`
		Path  string `json:"path"`
	}{p.scope, p.path})
}

// conditionPathOK is ConditionPath's pattern: dotted segments, each a JavaScript-like name or a
// number (a later segment may be "*"), none of __proto__, prototype, constructor or _brume.
func conditionPathOK(path string) bool {
	for i, seg := range strings.Split(path, ".") {
		switch {
		case seg == "*" && i > 0:
		case isDigits(seg):
		case nameSegment(seg) && !reservedPrefix(seg):
		default:
			return false
		}
	}
	return true
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// nameSegment is [A-Za-z_$][A-Za-z0-9_$-]*.
func nameSegment(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '$'
		if !letter && (i == 0 || !(c >= '0' && c <= '9' || c == '-')) {
			return false
		}
	}
	return true
}

// reservedPrefix is the pattern's (?!__proto__\b|prototype\b|constructor\b|_brume\b): the word,
// followed by the end or a character that is not a word character.
func reservedPrefix(seg string) bool {
	for _, w := range []string{"__proto__", "prototype", "constructor", "_brume"} {
		if strings.HasPrefix(seg, w) && (len(seg) == len(w) || !wordChar(seg[len(w)])) {
			return true
		}
	}
	return false
}

func wordChar(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_'
}

// Condition is a showWhen test: Eq, Ne, In, Empty, or All/Any/Not of others.
type Condition struct {
	op         string
	field      Path
	value      any
	values     []any
	conditions []Condition
	condition  *Condition
}

func leaf(op string, p Path) Condition {
	if p.scope == "" {
		panic("brume: Invalid condition path.")
	}
	if strings.Contains(p.path, "*") {
		panic("brume: Conditions require scalar paths.")
	}
	return Condition{op: op, field: p}
}

// Eq holds when the value at p equals v (a string, number, bool or nil).
func Eq(p Path, v any) Condition {
	c := leaf("eq", p)
	c.value = operand(v)
	return c
}

// Ne holds when the value at p differs from v.
func Ne(p Path, v any) Condition {
	c := leaf("ne", p)
	c.value = operand(v)
	return c
}

// In holds when the value at p is one of values.
func In(p Path, values ...any) Condition {
	c := leaf("in", p)
	c.values = make([]any, len(values))
	for i, v := range values {
		c.values[i] = operand(v)
	}
	return c
}

// Empty holds when the value at p is null, "" or an empty list (false and 0 are not empty).
func Empty(p Path) Condition { return leaf("empty", p) }

// All holds when every condition holds.
func All(conditions ...Condition) Condition {
	return Condition{op: "all", conditions: append([]Condition{}, conditions...)}
}

// Any holds when at least one condition holds.
func Any(conditions ...Condition) Condition {
	return Condition{op: "any", conditions: append([]Condition{}, conditions...)}
}

// Not holds when c does not.
func Not(c Condition) Condition { return Condition{op: "not", condition: &c} }

// operand checks a comparison operand is a JSON primitive (finite numbers only).
func operand(v any) any {
	switch x := v.(type) {
	case nil, bool, string, json.Number:
		return v
	case float32:
		if math.IsInf(float64(x), 0) || math.IsNaN(float64(x)) {
			panic("brume: Condition numbers must be finite.")
		}
		return v
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			panic("brume: Condition numbers must be finite.")
		}
		return v
	}
	switch reflect.ValueOf(v).Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v
	}
	panic(fmt.Sprintf("brume: Condition operands must be JSON primitives (got %T).", v))
}

// MarshalJSON writes the protocol's Condition in brume-laravel's key order.
func (c Condition) MarshalJSON() ([]byte, error) {
	o := newObj().set("op", c.op)
	switch c.op {
	case "all", "any":
		o.set("conditions", c.conditions)
	case "not":
		o.set("condition", c.condition)
	case "in":
		o.set("field", c.field).set("values", c.values)
	case "empty":
		o.set("field", c.field)
	case "eq", "ne":
		o.set("field", c.field).set("value", c.value)
	default:
		return nil, fmt.Errorf("brume: empty form condition")
	}
	return o.MarshalJSON()
}

// leaves lists the condition's comparisons (eq, ne, in, empty), in order.
func (c Condition) leaves() []Condition {
	switch c.op {
	case "all", "any":
		var out []Condition
		for _, sub := range c.conditions {
			out = append(out, sub.leaves()...)
		}
		return out
	case "not":
		return c.condition.leaves()
	}
	return []Condition{c}
}

// paths lists every field path the condition reads, in order.
func (c Condition) paths() []string {
	switch c.op {
	case "all", "any":
		var out []string
		for _, sub := range c.conditions {
			out = append(out, sub.paths()...)
		}
		return out
	case "not":
		return c.condition.paths()
	}
	return []string{c.field.path}
}

// gated is a section's condition put in front of a field's own: All(section, own), or the
// section's alone (Field::gatedBy).
func gated(section Condition, own *Condition) Condition {
	if own == nil {
		return section
	}
	return All(section, *own)
}

// combined is the one condition a field carries: an `all` is spliced in and a repeated term kept
// once, so the output stays flat; a single term stays unwrapped (FormNode::combined).
func combined(own *Condition) *Condition {
	if own == nil {
		return nil
	}
	terms := []Condition{*own}
	if own.op == "all" {
		terms = own.conditions
	}
	var parts []Condition
	seen := map[string]bool{}
	for _, t := range terms {
		b, err := json.Marshal(t)
		if err != nil {
			panic(err)
		}
		if k := string(b); !seen[k] {
			seen[k] = true
			parts = append(parts, t)
		}
	}
	switch len(parts) {
	case 0:
		return nil
	case 1:
		return &parts[0]
	}
	all := All(parts...)
	return &all
}

// checkDependencies is DeclarationRegistry's check: every path a showWhen reads names a declared
// field, a keyValue or list field is only tested by Empty, and no field's activity depends on
// itself. It panics otherwise.
func checkDependencies(fields []*Field) {
	byPath := map[string]*Field{}
	for _, f := range fields {
		byPath[f.path()] = f
	}
	edges := map[string][]string{}
	for _, f := range fields {
		if c := f.effectiveShowWhen(); c != nil {
			for _, leaf := range c.leaves() {
				dep := leaf.field.path
				target := byPath[dep]
				if target == nil {
					panic("brume: Unknown declaration dependency: " + dep)
				}
				// These values only have an "is empty" test; there is nothing to compare with.
				if leaf.op != "empty" && target.isStructural() {
					panic("brume: Only an empty condition can test a " + target.typ + " field: " + dep)
				}
				edges[f.path()] = append(edges[f.path()], dep)
			}
		}
	}
	visited, visiting := map[string]bool{}, map[string]bool{}
	var visit func(p string)
	visit = func(p string) {
		if visiting[p] {
			panic("brume: Activity cycle at " + p)
		}
		if visited[p] {
			return
		}
		visiting[p] = true
		for _, dep := range edges[p] {
			visit(dep)
		}
		delete(visiting, p)
		visited[p] = true
	}
	for _, f := range fields {
		visit(f.path())
	}
}
