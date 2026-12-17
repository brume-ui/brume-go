package grid

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/source"
)

// Option is one choice of a choice input, a selector or a choice editor. Disabled shows it but it
// cannot be picked: a filter or selector drops a disabled value read from the URL, as it drops a
// value it does not offer. (A choice editor only shows it disabled; its value check does not
// refuse it.)
type Option struct {
	Value, Label string
	Disabled     bool
}

// maxListItems is the most values a list filter reads; a longer list is ignored, as it would
// bind that many parameters.
const maxListItems = 100

// groupOperators are the operators a Group filter may offer.
var groupOperators = []string{"equal", "notEqual", "gt", "lt", "ngt", "nlt", "like", "ilike", "startWith", "endWith"}

var defaultGroupOperators = []string{"equal", "gt", "lt", "ngt", "nlt"}

// Filters is a grid's filters: the panel (with its layout), hidden filters, selectors and
// scopes. Each filter reads filter[key] from the URL; keys are unique per grid.
type Filters struct {
	columns int
	layout  []*Filter // the panel's filters in order; nil is a line break
	all     []*Filter // every filter read from filter[key], in declaration order
	scopes  []*scope
}

type scope struct {
	key, label string
	conds      []source.Condition
}

// Filter is one filter: a condition on a field, the input it is edited with, and where it shows.
// Its modifiers panic when the condition cannot take the input.
type Filter struct {
	header            string
	build             func(any) []source.Condition
	key, label, field string
	cond              string // equal, notEqual, like, ..., in, notIn, between, date, group
	in                filterInput
	placement         string // panel, hidden or selector
	multiple          bool   // a selector choosing several values
	span              int
	def               any // the raw default; nil = none
}

// filterInput is a FilterInput and the value shape it reads from the URL.
type filterInput struct {
	typ         string // text, select, multipleSelect, radio, checkbox, date, range, group
	placeholder string
	numeric     bool
	options     []Option
	withTime    bool
	of          string // range and group: text, number, date or datetime
	operators   []string
	remote      *source.OptionSource // select and multipleSelect: choices loaded from the server
}

func newFilters() *Filters { return &Filters{columns: 3} }

// Filters declares the grid's filters, selectors and scopes in fn. It may be called again to
// add more.
func (g *Grid) Filters(fn func(f *Filters)) *Grid {
	fn(g.filters)
	return g
}

// Columns sets how many columns the panel lays its filters out in: 1 to 4, 3 by default.
func (f *Filters) Columns(n int) *Filters {
	if n < 1 || n > 4 {
		panic(fmt.Sprintf("brume: the filter panel's Columns is 1 to 4, not %d", n))
	}
	f.columns = n
	return f
}

// NewLine starts a new row of the panel before the next filter.
func (f *Filters) NewLine() { f.layout = append(f.layout, nil) }

// Equal matches field = value; a list input (MultipleSelect, Checkbox) matches any of the values.
func (f *Filters) Equal(key, label string) *Filter { return f.simple("equal", key, label) }

// NotEqual matches field != value; a list input matches none of the values.
func (f *Filters) NotEqual(key, label string) *Filter { return f.simple("notEqual", key, label) }

// Like matches values containing the text; case follows the database.
func (f *Filters) Like(key, label string) *Filter { return f.simple("like", key, label) }

// ILike matches values containing the text, ignoring case.
func (f *Filters) ILike(key, label string) *Filter { return f.simple("ilike", key, label) }

// StartsWith matches values starting with the text; case follows the database.
func (f *Filters) StartsWith(key, label string) *Filter { return f.simple("startWith", key, label) }

// EndsWith matches values ending with the text; case follows the database.
func (f *Filters) EndsWith(key, label string) *Filter { return f.simple("endWith", key, label) }

// Gt matches field > value.
func (f *Filters) Gt(key, label string) *Filter { return f.simple("gt", key, label) }

// Lt matches field < value.
func (f *Filters) Lt(key, label string) *Filter { return f.simple("lt", key, label) }

// Ngt (not greater than) matches field <= value.
func (f *Filters) Ngt(key, label string) *Filter { return f.simple("ngt", key, label) }

// Nlt (not less than) matches field >= value.
func (f *Filters) Nlt(key, label string) *Filter { return f.simple("nlt", key, label) }

// In matches any of the chosen values, picked from opts in a multiple select (or set the
// options later with MultipleSelect or Checkbox).
func (f *Filters) In(key, label string, opts ...Option) *Filter {
	return f.panel(&Filter{key: key, label: label, cond: "in", in: filterInput{typ: "multipleSelect", options: slices.Clone(opts)}})
}

// NotIn matches none of the chosen values; see In.
func (f *Filters) NotIn(key, label string, opts ...Option) *Filter {
	return f.panel(&Filter{key: key, label: label, cond: "notIn", in: filterInput{typ: "multipleSelect", options: slices.Clone(opts)}})
}

// Between matches a range, filter[key][start] and/or filter[key][end], both inclusive.
// Number compares numbers; DateInput(false) compares the date part of each value, and
// DateInput(true) date-times, an end without seconds covering its whole minute.
func (f *Filters) Between(key, label string) *Filter {
	return f.panel(&Filter{key: key, label: label, cond: "between", in: filterInput{typ: "range", of: "text"}})
}

// Date matches the date part of the field, picked with a date input.
func (f *Filters) Date(key, label string) *Filter {
	return f.panel(&Filter{key: key, label: label, cond: "date", in: filterInput{typ: "date"}})
}

// Group lets the user pick an operator next to the value: filter[key][op] and
// filter[key][value]. ops are of equal, notEqual, gt, lt, ngt, nlt, like, ilike, startWith and
// endWith; none gives equal, gt, lt, ngt and nlt.
func (f *Filters) Group(key, label string, ops ...string) *Filter {
	if len(ops) == 0 {
		ops = defaultGroupOperators
	}
	for _, op := range ops {
		if !slices.Contains(groupOperators, op) {
			panic(fmt.Sprintf("brume: Group filter %q: the operators are %s, not %q", key, strings.Join(groupOperators, ", "), op))
		}
	}
	return f.panel(&Filter{key: key, label: label, cond: "group", in: filterInput{typ: "group", of: "text", operators: slices.Clone(ops)}})
}

// Hidden is an Equal filter with no input anywhere, for links such as ?filter[customer_id]=5.
// It still shows a chip, labelled after the key ("customer_id" reads "Customer Id").
func (f *Filters) Hidden(key string) *Filter {
	return f.register(&Filter{key: key, label: headline(key), field: key, cond: "equal", in: filterInput{typ: "text"}, placement: "hidden", span: 1})
}

// Selector is a row of pills above the table: one choice filters with Equal, multiple with
// In. Values outside opts are ignored. A selector has no default and no other input.
func (f *Filters) Selector(key, label string, multiple bool, opts ...Option) *Filter {
	if len(opts) == 0 {
		panic(fmt.Sprintf("brume: selector %q needs options", key))
	}
	fl := &Filter{key: key, label: label, field: key, cond: "equal", placement: "selector", multiple: multiple, span: 1,
		in: filterInput{typ: "radio", options: slices.Clone(opts)}}
	if multiple {
		fl.cond, fl.in.typ = "in", "checkbox"
	}
	return f.register(fl)
}

// Scope declares a named subset of the list (?scope=key): its conditions are added to the
// query while it is chosen.
func (f *Filters) Scope(key, label string, conds ...source.Condition) {
	checkFilterKey(key)
	if slices.ContainsFunc(f.scopes, func(s *scope) bool { return s.key == key }) {
		panic(fmt.Sprintf("brume: the grid already has a scope %q", key))
	}
	f.scopes = append(f.scopes, &scope{key: key, label: label, conds: slices.Clone(conds)})
}

func (f *Filters) simple(cond, key, label string) *Filter {
	return f.panel(&Filter{key: key, label: label, cond: cond, in: filterInput{typ: "text"}})
}

func (f *Filters) panel(fl *Filter) *Filter {
	fl.field, fl.placement, fl.span = fl.key, "panel", 1
	f.layout = append(f.layout, f.register(fl))
	return fl
}

func (f *Filters) register(fl *Filter) *Filter {
	checkFilterKey(fl.key)
	if f.filter(fl.key) != nil {
		panic(fmt.Sprintf("brume: the grid already has a filter or selector %q", fl.key))
	}
	f.all = append(f.all, fl)
	return fl
}

func (f *Filters) filter(key string) *Filter {
	for _, fl := range f.all {
		if fl.key == key {
			return fl
		}
	}
	return nil
}

func checkFilterKey(key string) {
	if key == "" || strings.ContainsAny(key, "[]") || slices.Contains([]string{"__proto__", "constructor", "prototype"}, key) {
		panic(fmt.Sprintf("brume: %q cannot key a filter or scope: it must be non-empty, without [ or ], and not __proto__, constructor or prototype", key))
	}
}

// Column sets the field the filter matches when it differs from the key.
func (fl *Filter) Column(field string) *Filter {
	if field == "" {
		panic(fmt.Sprintf("brume: filter %q: Column needs a field", fl.key))
	}
	fl.field = field
	return fl
}

// Select picks one of opts.
func (fl *Filter) Select(opts ...Option) *Filter {
	return fl.setInput("Select", fl.choice("Select", "select", opts))
}

// MultipleSelect picks several of opts; only Equal, NotEqual, In and NotIn take it.
func (fl *Filter) MultipleSelect(opts ...Option) *Filter {
	return fl.setInput("MultipleSelect", fl.choice("MultipleSelect", "multipleSelect", opts))
}

// Radio picks one of opts.
func (fl *Filter) Radio(opts ...Option) *Filter {
	return fl.setInput("Radio", fl.choice("Radio", "radio", opts))
}

// Checkbox picks several of opts; only Equal, NotEqual, In and NotIn take it.
func (fl *Filter) Checkbox(opts ...Option) *Filter {
	return fl.setInput("Checkbox", fl.choice("Checkbox", "checkbox", opts))
}

// Text is a text input with an optional placeholder ("" for none).
func (fl *Filter) Text(placeholder string) *Filter {
	return fl.setInput("Text", filterInput{typ: "text", placeholder: placeholder})
}

// Number takes numbers only: a text input gets a numeric keyboard, a range or group compares
// numbers.
func (fl *Filter) Number() *Filter {
	fl.notSelector("Number")
	switch fl.in.typ {
	case "text":
		fl.in.numeric = true
	case "range", "group":
		fl.in.of = "number"
	default:
		panic(fmt.Sprintf("brume: filter %q has a %s input; Number only applies to a text, range or group input", fl.key, fl.in.typ))
	}
	return fl
}

// DateInput is a date picker (with the time when withTime); on Between a date or date-time range.
func (fl *Filter) DateInput(withTime bool) *Filter {
	fl.notSelector("DateInput")
	switch fl.cond {
	case "group":
		panic(fmt.Sprintf("brume: Group filter %q takes text or numbers only; for dates use Between with DateInput", fl.key))
	case "between":
		fl.in.of = "date"
		if withTime {
			fl.in.of = "datetime"
		}
		return fl
	}
	return fl.setInput("DateInput", filterInput{typ: "date", withTime: withTime})
}

// Span sets how many panel columns the filter takes: 1 or 2.
func (fl *Filter) Span(n int) *Filter {
	fl.notSelector("Span")
	if n != 1 && n != 2 {
		panic(fmt.Sprintf("brume: filter %q: Span is 1 or 2, not %d", fl.key, n))
	}
	fl.span = n
	return fl
}

// Default is the value used while the URL has no filter parameter at all, in the URL's shape: a
// string, a []string, or a map[string]string with start and/or end, or op and value. Any filter
// parameter in the URL (even a bare filter=) turns every default off, so a filter the user
// removed stays removed. A default that does not fit the input is ignored.
func (fl *Filter) Default(v any) *Filter {
	fl.notSelector("Default")
	raw, ok := rawFilterValue(v)
	if !ok {
		panic(fmt.Sprintf("brume: filter %q: Default takes a string, []string or map[string]string, not %T", fl.key, v))
	}
	fl.def = raw
	return fl
}

func (fl *Filter) notSelector(method string) {
	if fl.placement == "selector" {
		panic(fmt.Sprintf("brume: selector %q cannot take %s: it has fixed pills and no default", fl.key, method))
	}
}

func (fl *Filter) choice(method, typ string, opts []Option) filterInput {
	if len(opts) == 0 {
		panic(fmt.Sprintf("brume: filter %q: %s needs options, e.g. %s(grid.Option{Value: \"paid\", Label: \"Paid\"})", fl.key, method, method))
	}
	return filterInput{typ: typ, options: slices.Clone(opts)}
}

// setInput replaces the input when the condition takes that kind of value.
func (fl *Filter) setInput(method string, in filterInput) *Filter {
	fl.notSelector(method)
	fits := true
	switch {
	case fl.cond == "between" || fl.cond == "group":
		fits = false
	case in.isList():
		fits = slices.Contains([]string{"equal", "notEqual", "in", "notIn"}, fl.cond)
	}
	if !fits {
		panic(fmt.Sprintf("brume: filter %q is a %s filter and cannot take a %s input", fl.key, fl.cond, method))
	}
	fl.in = in
	return fl
}

// check panics on a choice input with nothing to choose from (In or NotIn never given options).
func (f *Filters) check() {
	for _, fl := range f.all {
		if fl.in.isChoice() && len(fl.in.options) == 0 && fl.in.remote == nil {
			panic(fmt.Sprintf("brume: filter %q needs options: pass them to In or NotIn, or use MultipleSelect or Checkbox", fl.key))
		}
	}
}

func (in filterInput) isList() bool {
	return in.typ == "multipleSelectTable" || in.typ == "multipleSelect" || in.typ == "checkbox"
}

func (in filterInput) isChoice() bool {
	return slices.Contains([]string{"select", "multipleSelect", "radio", "checkbox", "selectTable", "multipleSelectTable"}, in.typ)
}

// valueKind is what the value holds: a range's or group's of, date or datetime for a date
// input, number for a numeric text input, else "".
func (in filterInput) valueKind() string {
	switch in.typ {
	case "range", "group":
		return in.of
	case "date":
		if in.withTime {
			return "datetime"
		}
		return "date"
	case "text":
		if in.numeric {
			return "number"
		}
	}
	return ""
}

// allows reports whether v is one of the input's options that can be picked (not Disabled); a
// remote input takes any non-empty value.
func (in filterInput) allows(v string) bool {
	if v == "" {
		return false
	}
	return in.remote != nil || slices.ContainsFunc(in.options, func(o Option) bool { return o.Value == v && !o.Disabled })
}

// --- Reading values -------------------------------------------------------------------------

// filterParams reads the filter[...] parameters into raw values by filter key: a []string for
// filter[k][]; else a map[string]string for filter[k][sub]; else the last filter[k]. seen
// reports any filter parameter at all, a bare filter= included. url.ParseQuery has already
// decoded percent-encoded brackets.
func filterParams(v url.Values) (raws map[string]any, seen bool) {
	type acc struct {
		single *string
		list   []string
		isList bool
		parts  map[string]string
	}
	accs := map[string]*acc{}
	for key, vals := range v {
		if key == "filter" {
			seen = true
			continue
		}
		rest, ok := strings.CutPrefix(key, "filter[")
		if !ok {
			continue
		}
		name, rest, ok := strings.Cut(rest, "]")
		if !ok {
			continue // PHP reads filter[x without its ] as another parameter
		}
		seen = true
		if name == "" || len(vals) == 0 {
			continue
		}
		a := accs[name]
		if a == nil {
			a = &acc{parts: map[string]string{}}
			accs[name] = a
		}
		last := vals[len(vals)-1]
		switch {
		case rest == "":
			a.single = &last
		case rest == "[]":
			a.list, a.isList = append(a.list, vals...), true
		case len(rest) > 2 && rest[0] == '[' && rest[len(rest)-1] == ']' && !strings.ContainsAny(rest[1:len(rest)-1], "[]"):
			a.parts[rest[1:len(rest)-1]] = last
		}
	}
	raws = make(map[string]any, len(accs))
	for name, a := range accs {
		switch {
		case a.isList:
			raws[name] = a.list
		case len(a.parts) > 0:
			raws[name] = a.parts
		case a.single != nil:
			raws[name] = *a.single
		}
	}
	return raws, seen
}

// rawFilterValue holds v to a raw filter value: a string, a []string or a map[string]string.
// Non-string items of a []any or map[string]any are dropped.
func rawFilterValue(v any) (any, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case []string:
		return slices.Clone(x), true
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out, true
	case map[string]string:
		out := make(map[string]string, len(x))
		for k, s := range x {
			out[k] = s
		}
		return out, true
	case map[string]any:
		out := make(map[string]string, len(x))
		for k, item := range x {
			if s, ok := item.(string); ok {
				out[k] = s
			}
		}
		return out, true
	}
	return nil, false
}

// values are the usable filter values by key: from raws, else, when no filter parameter was
// seen, the defaults.
func (f *Filters) values(raws map[string]any, seen bool) map[string]any {
	out := map[string]any{}
	for _, fl := range f.all {
		raw, ok := raws[fl.key]
		if !ok && !seen {
			raw = fl.def
		}
		if v := fl.in.parse(raw); v != nil {
			out[fl.key] = v
		}
	}
	return out
}

// corrected holds hand-built filter values to what parsing would give; unknown keys are dropped.
func (f *Filters) corrected(values map[string]any) map[string]any {
	out := map[string]any{}
	for _, fl := range f.all {
		if raw, ok := rawFilterValue(values[fl.key]); ok {
			if v := fl.in.parse(raw); v != nil {
				out[fl.key] = v
			}
		}
	}
	return out
}

// scopeKey is key when the grid declares that scope, else "".
func (f *Filters) scopeKey(key string) string {
	if f.scope(key) == nil {
		return ""
	}
	return key
}

func (f *Filters) scope(key string) *scope {
	for _, s := range f.scopes {
		if s.key == key {
			return s
		}
	}
	return nil
}

// parse reads a raw value in this input's shape: a []string for list inputs, a
// map[string]string range or group, else a string. nil when missing, empty or malformed.
func (in filterInput) parse(raw any) any {
	if in.isList() {
		var vals []string
		switch r := raw.(type) {
		case string:
			vals = []string{r}
		case []string:
			vals = r
		default:
			return nil
		}
		if len(vals) > maxListItems {
			return nil
		}
		out := []string{}
		for _, v := range vals {
			if in.allows(v) && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	switch in.typ {
	case "range":
		parts, ok := raw.(map[string]string)
		if !ok {
			return nil
		}
		out := map[string]string{}
		for _, end := range []string{"start", "end"} {
			if s, ok := parts[end]; ok {
				if v, ok := scalar(s, in.of); ok {
					out[end] = v
				}
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case "group":
		parts, ok := raw.(map[string]string)
		if !ok || !slices.Contains(in.operators, parts["op"]) {
			return nil
		}
		value, ok := parts["value"]
		if !ok {
			return nil
		}
		if v, ok := scalar(value, in.of); ok {
			return map[string]string{"op": parts["op"], "value": v}
		}
		return nil
	case "select", "radio":
		if s, ok := raw.(string); ok && in.allows(s) {
			return s
		}
		return nil
	}
	if s, ok := raw.(string); ok {
		if v, ok := scalar(s, in.valueKind()); ok {
			return v
		}
	}
	return nil
}

var (
	numericValue  = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)
	dateValue     = regexp.MustCompile(`^([0-9]{4})-([0-9]{2})-([0-9]{2})$`)
	datetimeValue = regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2})[T ]([01][0-9]|2[0-3]):[0-5][0-9](:[0-5][0-9])?$`)
)

// scalar is s trimmed, when it suits kind: a number (PHP's is_numeric), a real date
// YYYY-MM-DD, a date-time YYYY-MM-DD[T ]HH:MM[:SS], or else any non-empty text.
func scalar(s, kind string) (string, bool) {
	s = trimSpace(s)
	switch kind {
	case "number":
		return s, numericValue.MatchString(s)
	case "date":
		return s, isDate(s)
	case "datetime":
		m := datetimeValue.FindStringSubmatch(s)
		return s, m != nil && isDate(m[1])
	}
	return s, s != ""
}

// isDate reports a YYYY-MM-DD that names a real day (PHP's checkdate: years 1 to 32767).
func isDate(s string) bool {
	m := dateValue.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	d, err := time.Parse("2006-01-02", s)
	return err == nil && d.Year() >= 1
}

// trimSpace trims Unicode spaces (the full-width space a CJK keyboard types included), as
// Laravel's Str::trim does.
func trimSpace(s string) string { return strings.TrimFunc(s, unicode.IsSpace) }

// --- Applying values ------------------------------------------------------------------------

// conditions are the chosen scope's conditions, then one per filter value in declaration order.
func (f *Filters) conditions(st State) []source.Condition {
	var out []source.Condition
	if s := f.scope(st.Scope); s != nil {
		out = append(out, s.conds...)
	}
	for _, fl := range f.all {
		if v, ok := st.Filters[fl.key]; ok {
			if fl.build != nil {
				out = append(out, fl.build(v)...)
				continue
			}
			out = append(out, condition(fl.field, fl.cond, v, fl.in.valueKind()))
		}
	}
	return out
}

var comparisonOps = map[string]source.Op{
	"like": source.Like, "ilike": source.ILike, "startWith": source.StartsWith, "endWith": source.EndsWith,
	"gt": source.Gt, "lt": source.Lt, "ngt": source.Lte, "nlt": source.Gte,
}

// condition is cond on field for a parsed value v holding kind.
func condition(field, cond string, v any, kind string) source.Condition {
	c := source.Condition{Field: field}
	switch cond {
	case "between":
		r := v.(map[string]string)
		c.Op = source.Between
		if kind == "date" {
			c.Op = source.DateBetween
		}
		if s, ok := r["start"]; ok {
			s = rangeBound(s, kind, false)
			c.Start = &s
		}
		if s, ok := r["end"]; ok {
			s = rangeBound(s, kind, true)
			c.End = &s
		}
		return c
	case "group":
		g := v.(map[string]string)
		return condition(field, g["op"], g["value"], kind)
	case "in", "notIn":
		c.Op = source.In
		if cond == "notIn" {
			c.Op = source.NotIn
		}
		c.Values = anyList(v)
		return c
	}
	if list, ok := v.([]string); ok { // equal or notEqual with a list input
		c.Op = source.In
		if cond == "notEqual" {
			c.Op = source.NotIn
		}
		c.Values = anyList(list)
		return c
	}
	s := rangeBound(v.(string), kind, false)
	switch cond {
	case "equal":
		c.Op = source.Eq
	case "notEqual":
		c.Op = source.Ne
	case "date":
		c.Op = source.DateEq
		s = s[:min(len(s), 10)]
	default:
		c.Op = comparisonOps[cond]
	}
	c.Value = s
	return c
}

// rangeBound is a datetime-local value as the database stores it ("2026-10-28T09:30" →
// "2026-10-28 09:30:00"); an end without seconds covers its whole minute. Other kinds are as given.
func rangeBound(s, kind string, end bool) string {
	if kind != "datetime" {
		return s
	}
	s = strings.ReplaceAll(s, "T", " ")
	if len(s) == 16 {
		if end {
			return s + ":59"
		}
		return s + ":00"
	}
	return s
}

func anyList(v any) []any {
	switch x := v.(type) {
	case string:
		return []any{x}
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	}
	return nil
}

// --- Page keys ------------------------------------------------------------------------------

// chips are the AppliedFilters for the chosen scope and each filter value. A remote filter's
// labels are looked up in its source; a lookup that fails is logged and its values show as they
// are.
func (f *Filters) chips(ctx context.Context, env Env, st State) []map[string]any {
	locale := env.Locale
	var out []map[string]any
	if s := f.scope(st.Scope); s != nil {
		out = append(out, map[string]any{"key": "scope", "label": i18n.T(locale, "grid.scope", nil), "display": s.label})
	}
	for _, fl := range f.all {
		if v, ok := st.Filters[fl.key]; ok {
			labels, err := fl.in.remoteLabels(ctx, v)
			if err != nil {
				env.logger().Warn("brume: remote filter labels", "filter", fl.key, "err", err)
			}
			out = append(out, map[string]any{"key": fl.key, "label": fl.label, "display": fl.in.display(locale, v, labels)})
		}
	}
	return out
}

// display is how a value reads on its chip; labels are a remote input's, by value.
func (in filterInput) display(locale string, v any, labels map[string]string) string {
	switch in.typ {
	case "range":
		r := v.(map[string]string)
		start, hasStart := r["start"]
		end, hasEnd := r["end"]
		start, end = in.readable(start), in.readable(end)
		switch {
		case hasStart && hasEnd:
			return start + " – " + end
		case hasStart:
			return "≥ " + start
		}
		return "≤ " + end
	case "group":
		g := v.(map[string]string)
		return i18n.T(locale, "grid.operators."+g["op"], nil) + " " + g["value"]
	}
	if in.isChoice() {
		var shown []string
		for _, s := range anyList(v) {
			label := s.(string)
			if l, ok := labels[label]; ok {
				label = l
			} else if i := slices.IndexFunc(in.options, func(o Option) bool { return o.Value == label }); i >= 0 {
				label = in.options[i].Label
			}
			shown = append(shown, label)
		}
		return strings.Join(shown, i18n.T(locale, "grid.separator", nil))
	}
	return in.readable(v.(string))
}

// readable shows a date-time with a space instead of the T.
func (in filterInput) readable(s string) string {
	if in.valueKind() == "datetime" {
		return strings.ReplaceAll(s, "T", " ")
	}
	return s
}

// addSchema writes the page keys filters (when a panel filter exists), selectors and scopes.
func (f *Filters) addSchema(page map[string]any, locale string) {
	var items, selectors []map[string]any
	panel := false
	for _, fl := range f.layout {
		if fl == nil {
			items = append(items, map[string]any{"type": "newline"})
			continue
		}
		if fl.header != "" {
			continue
		}
		panel = true
		items = append(items, fl.schema(locale))
	}
	if panel {
		page["filters"] = map[string]any{"columns": f.columns, "items": items}
	}
	for _, fl := range f.all {
		if fl.placement == "selector" {
			selectors = append(selectors, map[string]any{"key": fl.key, "label": fl.label, "multiple": fl.multiple, "options": optionsSchema(fl.in.options)})
		}
	}
	if len(selectors) > 0 {
		page["selectors"] = selectors
	}
	if len(f.scopes) > 0 {
		scopes := make([]map[string]any, len(f.scopes))
		for i, s := range f.scopes {
			scopes[i] = map[string]any{"key": s.key, "label": s.label}
		}
		page["scopes"] = scopes
	}
}

// schema is a FilterDef.
func (fl *Filter) schema(locale string) map[string]any {
	def := map[string]any{"key": fl.key, "label": fl.label, "input": fl.in.schema(locale), "placement": fl.placement}
	if fl.span != 1 {
		def["span"] = fl.span
	}
	return def
}

// schema is a FilterInput.
func (in filterInput) schema(locale string) map[string]any {
	out := map[string]any{"type": in.typ}
	switch in.typ {
	case "text":
		if in.numeric {
			out["inputMode"] = "numeric"
		}
		if in.placeholder != "" {
			out["placeholder"] = in.placeholder
		}
	case "select", "multipleSelect":
		if in.remote != nil {
			out["remote"] = true
		} else {
			out["options"] = optionsSchema(in.options)
		}
	case "radio", "checkbox":
		out["options"] = optionsSchema(in.options)
	case "date":
		out["withTime"] = in.withTime
	case "range":
		out["of"] = in.of
	case "group":
		out["of"] = in.of
		ops := make([]map[string]any, len(in.operators))
		for i, op := range in.operators {
			ops[i] = map[string]any{"value": op, "label": i18n.T(locale, "grid.operators."+op, nil)}
		}
		out["operators"] = ops
	}
	return out
}

func optionsSchema(opts []Option) []map[string]any {
	out := make([]map[string]any, len(opts))
	for i, o := range opts {
		out[i] = map[string]any{"value": o.Value, "label": o.Label}
		if o.Disabled {
			out[i]["disabled"] = true
		}
	}
	return out
}

// headline is Laravel's Str::headline: "customer_id" and "customerId" read "Customer Id".
func headline(key string) string {
	var words []string
	var word []rune
	flush := func() {
		if len(word) > 0 {
			word[0] = unicode.ToUpper(word[0])
			words = append(words, string(word))
			word = nil
		}
	}
	runes := []rune(key)
	for i, r := range runes {
		switch {
		case r == '_' || r == '-' || unicode.IsSpace(r):
			flush()
		case unicode.IsUpper(r) && i > 0 && !unicode.IsUpper(runes[i-1]):
			flush()
			word = append(word, r)
		default:
			word = append(word, r)
		}
	}
	flush()
	return strings.Join(words, " ")
}
