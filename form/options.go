package form

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// Remote loads the choices of a select, multiple select or tags field, or an autocomplete's
// suggestions, from src, page by page as the user searches (the form's options endpoint), instead
// of declaring Options. dependsOn names the fields whose current values the source gets
// (OptionContext.Depends): name → field path.
//
// A remote select or multiple select has no fixed list to check a value against: when the form is
// saved, each chosen value must still be in src (with the dependencies as saved), else the save
// is refused. Remote tags and autocompletes take any string; the source only suggests. A remote
// field cannot be in an action form or quick create.
func (fld *Field) Remote(src *source.OptionSource, dependsOn map[string]string) *Field {
	if fld.isListbox() {
		panic("brume: A listbox takes static options only.")
	}
	if !slices.Contains([]string{"select", "multipleSelect", "tags", "autocomplete"}, fld.typ) {
		panic("brume: Remote source requires a form select, multipleSelect, tags or autocomplete (" + fld.name + ").")
	}
	if fld.suggestions != nil {
		panic("brume: Static suggestions cannot also declare a remote source.")
	}
	if src == nil {
		panic("brume: Remote needs an option source (" + fld.name + ").")
	}
	var deps []dependency
	for name, path := range dependsOn {
		if name == "" || strings.Contains(path, "*") || !conditionPathOK(path) {
			panic("brume: Invalid source dependency.")
		}
		deps = append(deps, dependency{name: name, path: Root(path)})
	}
	slices.SortFunc(deps, func(a, b dependency) int { return strings.Compare(a.name, b.name) })
	fld.remote, fld.dependsOn = src, deps
	fld.schema.del("options")
	return fld
}

// remoteSchema is the field's RemoteOptions: the options endpoint for its path, and dependsOn.
func (fld *Field) remoteSchema(optionsURL string) (*obj, error) {
	if optionsURL == "" {
		return nil, fmt.Errorf("brume: remote options of %q need the form's Env.OptionsURL", fld.path())
	}
	sep := "?"
	if strings.Contains(optionsURL, "?") {
		sep = "&"
	}
	o := newObj().set("url", optionsURL+sep+"field="+rawURLEncode(fld.path()))
	if len(fld.dependsOn) > 0 {
		deps := newObj()
		for _, d := range fld.dependsOn {
			deps.set(d.name, d.path)
		}
		o.set("dependsOn", deps)
	}
	return o, nil
}

// rawURLEncode is PHP's rawurlencode: every byte but A-Z a-z 0-9 - _ . ~ percent-encoded.
func rawURLEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// checkRemoteDependencies panics on a dependsOn path that is not a field of the form.
func checkRemoteDependencies(fields []*Field) {
	byPath := map[string]bool{}
	for _, f := range fields {
		byPath[f.path()] = true
	}
	for _, f := range fields {
		for _, d := range f.dependsOn {
			if !byPath[d.path.path] {
				panic("brume: Unknown declaration dependency: " + d.path.path)
			}
		}
	}
}

// ErrUnknownOptionSource is RemoteOptions' answer to a field parameter that names no remote field
// of the form: a 404 {"message": "Unknown option source."}.
var ErrUnknownOptionSource = errors.New("brume: unknown option source")

// The untranslated literals of the options endpoint (brume-laravel's).
const (
	invalidOptionsParameter = "Invalid options parameter."
	invalidOptionsContext   = "Invalid options context."
)

// maxContextBytes is the longest JSON context parameter (depends, rowContext...).
const maxContextBytes = 65536

// RemoteOptions answers the form's options endpoint, GET <uri>[/{id}]/_brume/form-options, for
// the query parameters (brume-laravel's OptionsController and OptionSource::response). The form
// must be declared for the record the endpoint names (ForRecord). The answer is an
// OptionsResponse: {data: [{value, label, depth?}], pagination: {page, perPage, hasMore}}.
//
// It checks, in order, answering the first failure:
//
//  1. field names a remote field, else ErrUnknownOptionSource (404);
//  2. the context, each a JSON parameter of at most 64 KiB, else a 422 "Invalid options
//     context." under its name: ancestorSources and rowContext must be [] or absent (no
//     repeaters or relation pickers here); depends and dependencyContexts objects whose keys are
//     declared dependency names (a dependencyContexts entry must be []);
//  3. each dependency's value: the submitted one, or the stored one when the user cannot edit
//     the field; a value of the wrong shape for the field is "Invalid options context." under
//     depends.<name>, and the field's own rules (with "value" as the attribute) give their
//     messages there;
//  4. page (1 to 999999) and per_page (1 to 50), ^[1-9][0-9]{0,8}$ each, q (at most 1000 bytes),
//     section (none here) and value (value[]=…, at most 100, each a key of the source, no
//     duplicates once normalized; tags take any distinct strings), else a 422 "Invalid options
//     parameter." under its name.
//
// Query values are trimmed and blanks made null first, as Laravel's host middleware does. With
// value, the choices are looked up in the requested order (missing ones left out; tags answer an
// unknown string as itself); else the search (q trimmed) runs over the source's search fields, in
// the source's order, then label, then key.
//
// Any other error (a data source that failed, a bad depth) is the caller's 500.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) RemoteOptions(ctx context.Context, env Env, query url.Values) (map[string]any, error) {
	r := f.root()
	r.check(false)
	params := optionParams(query)
	var fld *Field
	if name, ok := params.scalar("field"); ok {
		for _, candidate := range r.fields {
			if candidate.path() == name && candidate.remote != nil {
				fld = candidate
			}
		}
	}
	if fld == nil {
		return nil, ErrUnknownOptionSource
	}

	oc, err := r.optionContext(ctx, env, fld, params)
	if err != nil {
		return nil, err
	}

	pg, err := params.positive("page", 1, 999999)
	if err != nil {
		return nil, err
	}
	perPage, err := params.positive("per_page", 20, 50)
	if err != nil {
		return nil, err
	}
	q := ""
	if params.has("q") {
		s, ok := params.scalar("q")
		if params.isNull("q") {
			s, ok = "", true
		}
		if !ok || len(s) > 1000 {
			return nil, page.Invalid("q", invalidOptionsParameter)
		}
		q = s
	}
	set, err := fld.remote.Open(ctx, oc)
	if err != nil {
		return nil, err
	}
	if params.has("section") && !params.isNull("section") {
		return nil, page.Invalid("section", invalidOptionsParameter)
	}

	if params.has("value") {
		return remoteLookup(ctx, fld, set, params)
	}
	items, more, err := set.Page(ctx, strings.Trim(q, " \t\n\r\x00\x0b"), pg, perPage)
	if err != nil {
		return nil, err
	}
	return optionsResponse(items, pg, perPage, more), nil
}

// remoteLookup answers value[]: the choices of the requested keys, in order.
func remoteLookup(ctx context.Context, fld *Field, set *source.OptionSet, params optionQuery) (map[string]any, error) {
	values, ok := params.list("value")
	if !ok || len(values) > 100 {
		return nil, page.Invalid("value", invalidOptionsParameter)
	}
	k := set.Key()
	var ids, requested []string
	for _, v := range values {
		if v == nil {
			return nil, page.Invalid("value", invalidOptionsParameter)
		}
		s := *v
		id, valid := source.NormalizeKey(k, s)
		if fld.typ == "tags" {
			if slices.Contains(requested, s) {
				return nil, page.Invalid("value", invalidOptionsParameter)
			}
			requested = append(requested, s)
			if !valid || id != s {
				continue // a literal tag
			}
		}
		if !valid || slices.Contains(ids, id) {
			return nil, page.Invalid("value", invalidOptionsParameter)
		}
		ids = append(ids, id)
	}
	items, err := set.Lookup(ctx, ids)
	if err != nil {
		return nil, err
	}
	if fld.typ != "tags" {
		return optionsResponse(items, 1, max(1, len(ids)), false), nil
	}
	byValue := map[string]source.OptionItem{}
	for _, it := range items {
		byValue[it.Value] = it
	}
	out := make([]source.OptionItem, len(requested))
	for i, s := range requested {
		if it, ok := byValue[s]; ok {
			out[i] = it
		} else {
			out[i] = source.OptionItem{Value: s, Label: s}
		}
	}
	return optionsResponse(out, 1, max(1, len(requested)), false), nil
}

func optionsResponse(items []source.OptionItem, pg, perPage int, more bool) map[string]any {
	data := make([]map[string]any, len(items))
	for i, it := range items {
		data[i] = map[string]any{"value": it.Value, "label": it.Label}
		if it.Depth != nil {
			data[i]["depth"] = *it.Depth
		}
	}
	return map[string]any{"data": data, "pagination": map[string]any{"page": pg, "perPage": perPage, "hasMore": more}}
}

// optionContext reads the context parameters (step 2 and 3 of RemoteOptions) into the
// OptionContext of fld.
func (f *Form) optionContext(ctx context.Context, env Env, fld *Field, params optionQuery) (source.OptionContext, error) {
	oc := source.OptionContext{Record: f.record, Depends: map[string]any{}}
	ancestors, err := params.json("ancestorSources", []any{})
	if err != nil {
		return oc, err
	}
	if list, ok := ancestors.([]any); !ok || len(list) > 0 {
		return oc, page.Invalid("ancestorSources", invalidOptionsContext)
	}
	rowContext, err := params.json("rowContext", []any{})
	if err != nil {
		return oc, err
	}
	if !emptyChain(rowContext) {
		return oc, page.Invalid("rowContext", invalidOptionsContext)
	}
	rawDepends, err := params.json("depends", map[string]any{})
	if err != nil {
		return oc, err
	}
	rawContexts, err := params.json("dependencyContexts", map[string]any{})
	if err != nil {
		return oc, err
	}
	depends, okDepends := rawDepends.(map[string]any)
	contexts, okContexts := rawContexts.(map[string]any)
	if !okDepends || !okContexts {
		return oc, page.Invalid("depends", invalidOptionsContext)
	}
	declared := func(name string) bool {
		return slices.ContainsFunc(fld.dependsOn, func(d dependency) bool { return d.name == name })
	}
	for name := range depends {
		if !declared(name) {
			return oc, page.Invalid("depends", invalidOptionsContext)
		}
	}
	for name := range contexts {
		if !declared(name) {
			return oc, page.Invalid("depends", invalidOptionsContext)
		}
	}
	for _, d := range fld.dependsOn {
		if c, ok := contexts[d.name]; ok && !emptyChain(c) {
			return oc, page.Invalid("rowContext", invalidOptionsContext)
		}
		v, err := f.dependencyValue(ctx, env, d, depends[d.name])
		if err != nil {
			return oc, err
		}
		oc.Depends[d.name] = v
	}
	return oc, nil
}

// emptyChain reports a row context naming no repeater row: an empty list.
func emptyChain(v any) bool {
	list, ok := v.([]any)
	return ok && len(list) == 0
}

// dependencyValue is the canonical value of dependency d (FormOptionContext::value): submitted,
// or stored when the field is not editable; checked for its shape, then with the field's own
// server rules with "value" as the attribute (no custom messages), the failures under
// depends.<name>.
func (f *Form) dependencyValue(ctx context.Context, env Env, d dependency, submitted any) (any, error) {
	r := f.root()
	key := "depends." + d.name
	var target *Field
	for _, fld := range r.fields {
		if fld.path() == d.path.path {
			target = fld
		}
	}
	value := submitted
	if !target.isEditable(r.record) {
		var err error
		if value, err = target.valueFor(r.record); err != nil {
			return nil, err
		}
	}
	ok, canon := canonical(target, value)
	if !ok {
		return nil, page.Invalid(key, invalidOptionsContext)
	}
	attr := *target
	attr.label, attr.messages = "value", nil
	vd := &validation{
		ctx: ctx, env: env, form: r, rec: r.record,
		values:      map[string]any{"value": value},
		byPath:      map[string]*Field{},
		controllers: map[string]bool{},
		active:      map[*Field]bool{},
		evaluated:   map[*Field]any{},
		errs:        &errorList{msgs: map[string][]string{}},
	}
	sets := []ruleSet{{"value", &attr, vd.serverRules(&attr, true), true}}
	if slices.Contains([]string{"multipleSelect", "checkbox", "tags"}, attr.typ) {
		itemRules := []ruleSpec{{name: "string"}}
		if attr.schema.has("options") {
			itemRules = append(itemRules, ruleSpec{"in", attr.optionValues()})
		}
		for _, k := range itemKeys(value) {
			sets = append(sets, ruleSet{"value." + k, &attr, itemRules, false})
		}
	}
	verr := &page.ValidationError{}
	for _, rs := range sets {
		msgs, err := vd.check(rs, true)
		if err != nil {
			return nil, err
		}
		for _, m := range msgs {
			verr.Add(key, m)
		}
	}
	if len(verr.Errors) > 0 {
		return nil, verr
	}
	return canon, nil
}

// CheckEligibility refuses a remote select or multiple select value that is not a choice of its
// source any more (brume-laravel's RelationPlanner eligibility, B§3.6). clean is what Validate
// returned. Each active, editable remote select or multiple select in clean is checked in
// declaration order; its source is opened with the edited record and its dependencies' values
// (the submitted ones, or the stored ones for a field not taken). Each id must be a string equal
// to its normalized key and not repeated, else a 422 "Invalid relation graph."; it must then be
// among the source's rows, else "Selection is not currently eligible.". The first failure is the
// answer. Remote tags and autocompletes are not checked. Call it inside the save's transaction,
// after Validate.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) CheckEligibility(ctx context.Context, env Env, clean map[string]any) error {
	r := f.root()
	vd, err := r.newValidation(ctx, env, clean)
	if err != nil {
		return err
	}
	// RelationPlanner judges activity on its own view: a controller not taken reads as stored.
	vd.planner = true
	for _, fld := range r.fields {
		if fld.remote == nil || fld.typ == "tags" || fld.typ == "autocomplete" {
			continue
		}
		v, present := lookup(vd.values, fld.path())
		if !present {
			continue
		}
		if active, err := vd.isActive(fld); err != nil || !active {
			if err != nil {
				return err
			}
			continue
		}
		if err := vd.eligible(fld, v); err != nil {
			return err
		}
	}
	return nil
}

// eligible checks the ids v holds for fld.
func (vd *validation) eligible(fld *Field, v any) error {
	path := fld.path()
	var ids []any
	switch x := v.(type) {
	case nil:
	case []any:
		ids = x
	case []string:
		for _, s := range x {
			ids = append(ids, s)
		}
	default:
		if fld.typ == "multipleSelect" {
			return page.Invalid(path, "Invalid relation graph.")
		}
		if x != "" {
			ids = []any{x}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	oc := source.OptionContext{Record: vd.rec, Depends: map[string]any{}}
	for _, d := range fld.dependsOn {
		target := vd.byPath[d.path.path]
		dv, err := vd.value(target)
		if err != nil {
			return err
		}
		ok, canon := canonical(target, dv)
		if !ok {
			return page.Invalid(path, "Invalid relation graph.")
		}
		oc.Depends[d.name] = canon
	}
	set, err := fld.remote.Open(vd.ctx, oc)
	if err != nil {
		return err
	}
	// Each id in order: its shape first, then whether the source has it (one lookup for the ids
	// before the first malformed one).
	k := set.Key()
	var valid []string
	bad := -1
	for i, id := range ids {
		s, isString := id.(string)
		canon, ok := source.NormalizeKey(k, s)
		if !isString || !ok || canon != s || slices.Contains(valid, s) {
			bad = i
			break
		}
		valid = append(valid, s)
	}
	found := map[string]bool{}
	if len(valid) > 0 {
		items, err := set.Lookup(vd.ctx, valid)
		if err != nil {
			return err
		}
		for _, it := range items {
			found[it.Value] = true
		}
	}
	for _, s := range valid {
		if !found[s] {
			return page.Invalid(path, "Selection is not currently eligible.")
		}
	}
	if bad >= 0 {
		return page.Invalid(path, "Invalid relation graph.")
	}
	return nil
}

// optionQuery is the options endpoint's query as Laravel's host middleware hands it on: each
// value trimmed, blanks null (nil).
type optionQuery struct {
	scalars map[string]*string   // name → its last plain value
	lists   map[string][]*string // name[] → its values
	bad     map[string]bool      // names given in another bracket form (name[x])
}

func optionParams(query url.Values) optionQuery {
	p := optionQuery{scalars: map[string]*string{}, lists: map[string][]*string{}, bad: map[string]bool{}}
	clean := func(s string) *string {
		if s = trimString(s); s == "" {
			return nil
		}
		return &s
	}
	for key, vals := range query {
		if len(vals) == 0 {
			continue
		}
		name, rest, bracketed := strings.Cut(key, "[")
		switch {
		case !bracketed:
			p.scalars[name] = clean(vals[len(vals)-1])
		case rest == "]":
			for _, v := range vals {
				p.lists[name] = append(p.lists[name], clean(v))
			}
		default:
			p.bad[name] = true
		}
	}
	return p
}

func (p optionQuery) has(name string) bool {
	_, scalar := p.scalars[name]
	_, list := p.lists[name]
	return scalar || list || p.bad[name]
}

// isNull reports a parameter given as one blank value.
func (p optionQuery) isNull(name string) bool {
	v, ok := p.scalars[name]
	_, list := p.lists[name]
	return ok && v == nil && !list && !p.bad[name]
}

// scalar is the parameter's string value; false when it is absent, blank or not a plain value.
func (p optionQuery) scalar(name string) (string, bool) {
	v, ok := p.scalars[name]
	if !ok || v == nil || p.lists[name] != nil || p.bad[name] {
		return "", false
	}
	return *v, true
}

// list is a name[] parameter's values (nil items for blanks); false when it is given otherwise.
func (p optionQuery) list(name string) ([]*string, bool) {
	_, scalar := p.scalars[name]
	if scalar || p.bad[name] {
		return nil, false
	}
	return p.lists[name], true
}

var positiveParam = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)

// positive is a page or per_page parameter, def when absent.
func (p optionQuery) positive(name string, def, limit int) (int, error) {
	if !p.has(name) {
		return def, nil
	}
	s, ok := p.scalar(name)
	if !ok || !positiveParam.MatchString(s) {
		return 0, page.Invalid(name, invalidOptionsParameter)
	}
	n, _ := strconv.Atoi(s)
	if n > limit {
		return 0, page.Invalid(name, invalidOptionsParameter)
	}
	return n, nil
}

// json is a JSON context parameter decoded as PHP's json_decode does it (numbers as int64 or
// float64), def when absent; "Invalid options context." under name when it is not one string of
// at most 64 KiB holding one JSON value.
func (p optionQuery) json(name string, def any) (any, error) {
	if !p.has(name) {
		return def, nil
	}
	s, ok := p.scalar(name)
	if !ok || len(s) > maxContextBytes {
		return nil, page.Invalid(name, invalidOptionsContext)
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, page.Invalid(name, invalidOptionsContext)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, page.Invalid(name, invalidOptionsContext)
	}
	return phpJSON(v), nil
}

// phpJSON turns a decoded json.Number into what PHP's json_decode gives: an int64 for an integer
// literal within range, else a float64. Strings are left as they are.
func phpJSON(v any) any {
	switch x := v.(type) {
	case json.Number:
		s := string(x)
		if !strings.ContainsAny(s, ".eE") {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				return n
			}
		}
		f, _ := strconv.ParseFloat(s, 64)
		return f
	case []any:
		for i, item := range x {
			x[i] = phpJSON(item)
		}
	case map[string]any:
		for k, item := range x {
			x[k] = phpJSON(item)
		}
	}
	return v
}
