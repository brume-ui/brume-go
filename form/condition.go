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

// Row is the path of a field of the same repeater row, relative to the row, such as Row("kind").
// It is valid only in a condition of a field declared inside a repeater row; anywhere else the
// form panics when it is rendered or validated.
func Row(path string) Path {
	if !conditionPathOK(path) {
		panic("brume: Invalid condition path.")
	}
	return Path{scope: "row", path: path}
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

// Numeric comparisons use the same finite operands as the renderer.
func comparison(p Path, op string, value float64) Condition {
	c := leaf(op, p)
	c.value = operand(value)
	return c
}
func Gt(p Path, v float64) Condition      { return comparison(p, "gt", v) }
func Gte(p Path, v float64) Condition     { return comparison(p, "gte", v) }
func Lt(p Path, v float64) Condition      { return comparison(p, "lt", v) }
func Lte(p Path, v float64) Condition     { return comparison(p, "lte", v) }
func Contains(p Path, v string) Condition { c := leaf("contains", p); c.value = v; return c }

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
	case "eq", "ne", "gt", "gte", "lt", "lte", "contains":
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

// gated is a section's condition put in front of a field's own: All(section, own), or the
// section's alone (Field::gatedBy).
func gated(section Condition, own *Condition) Condition {
	if own == nil {
		return section
	}
	return All(section, *own)
}

// cascade is one when() branch a field or group sits in: its source field and the branch's
// condition.
type cascade struct {
	source *Field
	cond   Condition
}

// combined is the one condition for a list of when() branches plus an optional own condition:
// for each branch the source's gate and the branch condition, then own. An `all` is spliced in
// and a repeated term kept once (in first-seen order), so the output stays flat; a single term
// stays unwrapped (FormNode::combined).
func combined(cascades []cascade, own *Condition) *Condition {
	var parts []Condition
	seen := map[string]bool{}
	add := func(c Condition) {
		terms := []Condition{c}
		if c.op == "all" {
			terms = c.conditions
		}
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
	}
	for _, c := range cascades {
		if gate := c.source.gateWhen(); gate != nil {
			add(*gate)
		}
		add(c.cond)
	}
	if own != nil {
		add(*own)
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

// checkDependencies is DeclarationRegistry's check: the when() operands are options of their
// source, every path a showWhen, an enableWhen or an ExcludeSelectedIn reads names a declared
// field, a keyValue or list field is only tested by Empty, and no field's activity depends on
// itself. It panics otherwise. decls are every field of the page, row fields at their templates
// (items.*.sku); a row-scope path resolves against its row's template.
func checkDependencies(decls []declared) {
	edges := map[string][]string{}
	for _, d := range decls {
		f := d.fld
		// A row field is active only while its repeaters are (DeclarationRegistry: parents).
		edges[d.template] = append(edges[d.template], d.parents...)
		// Options may be declared after when(), so the operands are checked again here.
		f.checkCascadeOperands(f.cascadeChecked)
		for _, c := range []*Condition{f.effectiveShowWhen(), f.enableWhen} {
			if c == nil {
				continue
			}
			for _, leaf := range c.leaves() {
				dep := d.resolve(leaf.field)
				template, target := lookupTemplate(decls, dep)
				if target == nil {
					panic("brume: Unknown declaration dependency: " + dep)
				}
				// These values only have an "is empty" test; there is nothing to compare with.
				switch leaf.op {
				case "gt", "gte", "lt", "lte":
					if !slices.Contains([]string{"number", "slider", "decimal", "currency", "rate"}, target.typ) {
						panic("brume: numeric condition requires a numeric field: " + template)
					}
				case "contains":
					if !slices.Contains([]string{"checkbox", "multipleSelect", "tags"}, target.typ) {
						panic("brume: contains requires a collection: " + template)
					}
				}
				if leaf.op != "empty" && (target.isStructural() || target.typ == "map") {
					panic("brume: Only an empty condition can test a " + target.typ + " field: " + template)
				}
				edges[d.template] = append(edges[d.template], template)
			}
		}
		// Not an activity dependency: no edge.
		for _, p := range f.exclusions() {
			if _, target := lookupTemplate(decls, d.resolve(p)); target == nil {
				panic("brume: Unknown declaration dependency: " + p.path)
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
	for _, d := range decls {
		visit(d.template)
	}
}

// resolve is the template a condition path of this field reads: a root path as written, a row
// path under the field's row (ConditionPath::resolve). A row path outside a row panics.
func (d declared) resolve(p Path) string {
	if p.scope != "row" {
		return p.path
	}
	if d.prefix == "" {
		panic("brume: Row condition requires explicit row context.")
	}
	return d.prefix + p.path
}

// lookupTemplate is the first declaration, in declaration order, whose template matches path, a
// "*" segment of a template standing for a row index or "*" (DeclarationRegistry::resolve): its
// template and field, or nil.
func lookupTemplate(decls []declared, path string) (string, *Field) {
	segs := strings.Split(path, ".")
	for _, d := range decls {
		t := strings.Split(d.template, ".")
		if len(t) != len(segs) {
			continue
		}
		match := true
		for i := range t {
			if t[i] != segs[i] && !(t[i] == "*" && (segs[i] == "*" || isDigits(segs[i]))) {
				match = false
				break
			}
		}
		if match {
			return d.template, d.fld
		}
	}
	return "", nil
}

// When declares fields that exist only while this field equals value: WhenOp("=", value, fields).
func (fld *Field) When(value any, fields func(f *Form)) *Field {
	return fld.WhenOp("=", value, fields)
}

// WhenOp declares a when() branch (Dcat's cascade): fields declares, on the scope this field was
// declared in, fields that are shown, validated and written only while this field's value
// compares with value by op: "=", "!=", "in" or "notIn" (value a slice for the last two). Each of
// them gets the condition (after this field's own showWhen), and the nodes are wrapped in one
// group node, except directly in a Row. Only a Select, Radio or Switch can be the source.
//
// A select or radio compares with a string, an integer or a float (and any type whose kind is
// one of those), as its string form; each must be one of the options, when there are static
// options. A switch compares with true or false (or 1 and 0). The calls chain.
//
// Call it while the field's declaring scope (the Section, Fieldset, Block, Column... function, or
// the form itself) is still running: called later, it registers fields that never reach the
// layout.
func (fld *Field) WhenOp(op string, value any, fields func(f *Form)) *Field {
	if !slices.Contains([]string{"select", "radio", "switch"}, fld.typ) {
		panic(fmt.Sprintf(`brume: when() is only available on a single select, a radio or a switch, not on %s field "%s".`, fld.typ, fld.name))
	}
	if fields == nil {
		panic("brume: when() needs a closure that declares the fields of the branch.")
	}
	if fld.scope == nil {
		panic("brume: when() needs a field declared on a form: $form->select(...)->when(...).")
	}
	if !slices.Contains([]string{"=", "!=", "in", "notIn"}, op) {
		panic(`brume: when() operator "` + op + `" is not supported; use "=", "!=", "in" or "notIn", or declare the field with showWhen(Conditions::...) for anything else.`)
	}
	// In a repeater row the branch is judged against the row (ConditionPath::row).
	path := Root(fld.path())
	if fld.form != nil && fld.form.isRow() {
		path = Row(fld.path())
	}
	var cond Condition
	var operands []any
	switch op {
	case "=", "!=":
		operands = []any{fld.cascadeOperand(value)}
		if op == "=" {
			cond = Eq(path, operands[0])
		} else {
			cond = Ne(path, operands[0])
		}
	default:
		operands = fld.cascadeOperands(value)
		cond = In(path, operands...)
		if op == "notIn" {
			cond = Not(cond)
		}
	}
	fld.checkCascadeOperands(operands)
	fld.scope.cascade(fld, cond, fields)
	fld.cascadeChecked = append(fld.cascadeChecked, operands...)
	return fld
}

// cascadeOperands are the operands of an "in" or "notIn" branch.
func (fld *Field) cascadeOperands(values any) []any {
	rv := reflect.ValueOf(values)
	if values == nil || rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		panic(`brume: when() with "in" or "notIn" takes a list of values.`)
	}
	out := make([]any, rv.Len())
	for i := range out {
		out[i] = fld.cascadeOperand(rv.Index(i).Interface())
	}
	return out
}

// cascadeOperand is v in the form the source's value has on the wire: a string (PHP's string
// form) or null for a select or radio, a bool for a switch.
func (fld *Field) cascadeOperand(v any) any {
	rv := reflect.ValueOf(v)
	if fld.typ == "switch" {
		switch {
		case v != nil && rv.Kind() == reflect.Bool:
			return rv.Bool()
		case v != nil && rv.CanInt() && (rv.Int() == 0 || rv.Int() == 1):
			return rv.Int() == 1
		case v != nil && rv.CanUint() && rv.Uint() <= 1:
			return rv.Uint() == 1
		}
		panic("brume: A switch when() compares with true or false.")
	}
	if v == nil {
		return nil
	}
	switch {
	case rv.Kind() == reflect.String:
		return rv.String()
	case rv.CanInt():
		return strconv.FormatInt(rv.Int(), 10)
	case rv.CanUint():
		return strconv.FormatUint(rv.Uint(), 10)
	case rv.CanFloat():
		return phpval.Float(rv.Float())
	}
	panic("brume: when() on a select or radio compares with a string, an integer or a backed enum.")
}

// checkCascadeOperands panics unless every operand is one of the field's static options. A
// switch, a remote select and a field without options take any operand.
func (fld *Field) checkCascadeOperands(operands []any) {
	if len(operands) == 0 || fld.remote != nil || fld.typ != "select" && fld.typ != "radio" {
		return
	}
	values := fld.optionValues()
	if len(values) == 0 {
		return
	}
	for _, o := range operands {
		if s, ok := o.(string); ok && slices.Contains(values, s) {
			continue
		}
		msg := `brume: when() operand ` + phpJSONEncode(o) + ` is not an option of field "` + fld.name + `"`
		if o == nil {
			msg += "; use showWhen(Conditions::empty(...)) to test for no value."
		} else {
			msg += "."
		}
		panic(msg)
	}
}
