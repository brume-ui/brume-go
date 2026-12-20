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
// (OptionContext.Depends): name → field path, a field of the form (Root). Inside a repeater row,
// RemoteWith also reads the row's own fields.
//
// A remote select or multiple select has no fixed list to check a value against: when the form is
// saved, each chosen value must still be in src (with the dependencies as saved), else the save
// is refused. Remote tags and autocompletes take any string; the source only suggests. A remote
// field cannot be in an action form or quick create.
func (fld *Field) Remote(src *source.OptionSource, dependsOn map[string]string) *Field {
	paths := make(map[string]Path, len(dependsOn))
	for name, path := range dependsOn {
		paths[name] = Path{scope: "root", path: path} // checked by RemoteWith
	}
	return fld.RemoteWith(src, paths)
}

// RemoteWith is Remote with each dependency a condition path: Root("region") for a field of the
// form, Row("kind") for a field of the same repeater row (a field declared in a row only). A
// path naming a row index or "*" is refused.
func (fld *Field) RemoteWith(src *source.OptionSource, dependsOn map[string]Path) *Field {
	if fld.staticListbox {
		panic("brume: Remote options cannot be combined with static options (" + fld.name + ").")
	}
	if !slices.Contains([]string{"select", "multipleSelect", "tags", "autocomplete", "relation"}, fld.typ) {
		panic("brume: Remote source requires a form select, multipleSelect, tags, autocomplete or relation (" + fld.name + ").")
	}
	if fld.suggestions != nil {
		panic("brume: Static suggestions cannot also declare a remote source.")
	}
	if src == nil {
		panic("brume: Remote needs an option source (" + fld.name + ").")
	}
	var deps []dependency
	for name, path := range dependsOn {
		if name == "" || path.scope == "" || strings.Contains(path.path, "*") || !conditionPathOK(path.path) {
			panic("brume: Invalid source dependency.")
		}
		deps = append(deps, dependency{name: name, path: path})
	}
	slices.SortFunc(deps, func(a, b dependency) int { return strings.Compare(a.name, b.name) })
	fld.remote, fld.dependsOn = src, deps
	fld.schema.del("options")
	return fld
}

// remoteSchema is the field's RemoteOptions: the options endpoint for its template, and
// dependsOn.
func (fld *Field) remoteSchema(optionsURL, template string) (*obj, error) {
	if optionsURL == "" {
		return nil, fmt.Errorf("brume: remote options of %q need the form's Env.OptionsURL", template)
	}
	sep := "?"
	if strings.Contains(optionsURL, "?") {
		sep = "&"
	}
	o := newObj().set("url", optionsURL+sep+"field="+rawURLEncode(template))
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

// checkRemoteDependencies panics on a dependsOn path that names no declared field, a row path
// resolved against the row of the field declaring it (DeclarationRegistry::resolve); a row path
// outside a row panics too.
func checkRemoteDependencies(decls []declared) {
	for _, d := range decls {
		for _, dep := range d.fld.dependsOn {
			path := d.resolve(dep.path)
			if _, target := lookupTemplate(decls, path); target == nil {
				panic("brume: Unknown declaration dependency: " + path)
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
//  1. field names a remote field by its template (items.*.product inside repeater rows), else
//     ErrUnknownOptionSource (404);
//  2. the context, each a JSON parameter of at most 64 KiB, else a 422 "Invalid options
//     context." under its name: ancestorSources matches the picker owning the remote field;
//     rowContext names the field's row, a {path, key} per repeater holding it, outermost first,
//     path the repeater's template and key a stored row's or a new row's (none at the root);
//     depends and dependencyContexts are objects whose keys are declared dependency names;
//  3. each dependency's row: its dependencyContexts entry (a chain as rowContext is), else none
//     for a field outside rows, else for a Row path the field's own row; a Row dependency whose
//     row is not the field's row or one inside it is "Invalid options context." under
//     dependencyContexts.<name>, a row that does not fit its field under rowContext;
//  4. each dependency's value: the submitted one, or the stored one (of its row) when the user
//     cannot edit the field or a repeater holding it; a value of the wrong shape for the field is
//     "Invalid options context." under depends.<name>, and the field's own rules (with "value"
//     as the attribute) give their messages there;
//  5. page (1 to 999999) and per_page (1 to 50), ^[1-9][0-9]{0,8}$ each, q (at most 1000 bytes),
//     section (a declared picker section) and value (value[]=…, at most 100, each a key of the source, no
//     duplicates once normalized; tags take any distinct strings), else a 422 "Invalid options
//     parameter." under its name.
//
// Query values are trimmed and blanks made null first, as Laravel's host middleware does. With
// value, the choices are looked up in the requested order (missing ones left out; tags answer an
// unknown string as itself); else the search (q trimmed) runs over the source's search fields, in
// the source's order, then label, then key.
//
// Any other error (a data source that failed, a bad depth, stored rows Go cannot read) is the
// caller's 500.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) RemoteOptions(ctx context.Context, env Env, query url.Values) (map[string]any, error) {
	f.useContext(ctx)
	out, err := f.remoteOptions(ctx, env, query)
	return out, f.orTreeFailure(err)
}

func (f *Form) remoteOptions(ctx context.Context, env Env, query url.Values) (map[string]any, error) {
	r := f.root()
	r.check(false)
	if err := r.useRichText(env); err != nil {
		return nil, err
	}
	params := optionParams(query)
	var remote declared
	if name, ok := params.scalar("field"); ok {
		for _, d := range r.declarations() {
			if d.template == name && d.fld.remote != nil {
				remote = d
			}
		}
	}
	if remote.fld == nil {
		return nil, ErrUnknownOptionSource
	}
	fld := remote.fld

	oc, err := r.optionContext(ctx, env, remote, params)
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
	sections := fld.remote.Sections()
	if params.has("section") && !params.isNull("section") {
		key, ok := params.scalar("section")
		if ok && fld.typ == "relation" {
			for _, section := range sections {
				if section.Field == key {
					oc.Section = key
					break
				}
			}
		}
		if oc.Section == "" {
			return nil, page.Invalid("section", invalidOptionsParameter)
		}
	} else if len(sections) > 0 && fld.typ == "relation" && !params.has("value") {
		oc.Section = sections[0].Field
	}
	set, err := fld.remote.Open(ctx, oc)
	if err != nil {
		return nil, err
	}

	if params.has("value") {
		items, perPage, err := remoteLookup(ctx, fld, set, params)
		if err != nil {
			return nil, err
		}
		if fld.typ == "relation" {
			snap := r.newSnapshot(oc.Record, env)
			if len(remote.parents) > 0 {
				raw, _ := params.json("rowContext", []any{})
				links, _ := parseChain(raw)
				snap.pickerPath = remote.template
				for _, link := range links {
					ref := rowRef{Path: link.path, Key: link.key}
					if link.id != nil {
						ref.ID = *link.id
					}
					snap.pickerParents = append(snap.pickerParents, ref)
				}
				snap.recordKey = links[len(links)-1].id
			}
			return r.pickerResponse(ctx, env, fld, items, 1, perPage, false, snap)
		}
		return optionsResponse(items, 1, perPage, false), nil
	}
	items, more, err := set.Page(ctx, strings.Trim(q, " \t\n\r\x00\x0b"), pg, perPage)
	if err != nil {
		return nil, err
	}
	if fld.typ == "relation" {
		return r.pickerResponse(ctx, env, fld, items, pg, perPage, more, nil)
	}
	return optionsResponse(items, pg, perPage, more), nil
}

// remoteLookup answers value[]: the choices of the requested keys, in order, and the answer's
// perPage.
func remoteLookup(ctx context.Context, fld *Field, set *source.OptionSet, params optionQuery) ([]source.OptionItem, int, error) {
	values, ok := params.list("value")
	if !ok || len(values) > 100 {
		return nil, 0, page.Invalid("value", invalidOptionsParameter)
	}
	k := set.Key()
	var ids, requested []string
	for _, v := range values {
		if v == nil {
			return nil, 0, page.Invalid("value", invalidOptionsParameter)
		}
		s := *v
		id, valid := source.NormalizeKey(k, s)
		if fld.typ == "tags" {
			if slices.Contains(requested, s) {
				return nil, 0, page.Invalid("value", invalidOptionsParameter)
			}
			requested = append(requested, s)
			if !valid || id != s {
				continue // a literal tag
			}
		}
		if !valid || slices.Contains(ids, id) {
			return nil, 0, page.Invalid("value", invalidOptionsParameter)
		}
		ids = append(ids, id)
	}
	items, err := set.Lookup(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	if fld.typ != "tags" {
		return items, max(1, len(ids)), nil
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
	return out, max(1, len(requested)), nil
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
// OptionContext of the remote field d (FormOptionContext::resolve).
func (f *Form) optionContext(ctx context.Context, env Env, d declared, params optionQuery) (source.OptionContext, error) {
	return f.resolveOptionContext(ctx, env, d, params, nil)
}

func (f *Form) resolveOptionContext(ctx context.Context, env Env, d declared, params optionQuery, lockedOut *bool) (source.OptionContext, error) {
	r := f.root()
	oc := source.OptionContext{Record: r.record, Depends: map[string]any{}}
	ancestors, err := params.json("ancestorSources", []any{})
	if err != nil {
		return oc, err
	}
	list, isList := ancestors.([]any)
	inPicker := r.pickerIndex(d) >= 0
	if !isList || (!inPicker && len(list) > 0) {
		return oc, page.Invalid("ancestorSources", invalidOptionsContext)
	}
	rawRow, err := params.json("rowContext", []any{})
	if err != nil {
		return oc, err
	}
	owner, ok := parseChain(rawRow)
	if !ok {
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
	recordKey := r.formRecordKey(env)
	var ownerLocked bool
	if inPicker {
		oc.Record, ownerLocked, err = r.pickerOwner(ctx, env, d, owner, list)
	} else {
		_, oc.Record, ownerLocked, err = r.rowAt(ctx, d, owner, recordKey)
	}
	if err != nil {
		return oc, rowContextError(err)
	}
	depends, okDepends := rawDepends.(map[string]any)
	contexts, okContexts := rawContexts.(map[string]any)
	if !okDepends || !okContexts {
		return oc, page.Invalid("depends", invalidOptionsContext)
	}
	fld := d.fld
	declaredName := func(name string) bool {
		return slices.ContainsFunc(fld.dependsOn, func(dep dependency) bool { return dep.name == name })
	}
	for name := range depends {
		if !declaredName(name) {
			return oc, page.Invalid("depends", invalidOptionsContext)
		}
	}
	for name := range contexts {
		if !declaredName(name) {
			return oc, page.Invalid("depends", invalidOptionsContext)
		}
	}
	decls := r.declarations()
	for _, dep := range fld.dependsOn {
		template, _ := lookupTemplate(decls, d.resolve(dep.path))
		target := declaredEntry(decls, template)
		// The target's row: the dependencyContexts entry, else the root, else (for a row path
		// whose target sits in this field's rows) this field's own row (or the outer part of it).
		var chain []chainLink
		known := true
		switch c, given := contexts[dep.name]; {
		case given:
			if chain, ok = parseChain(c); !ok {
				return oc, page.Invalid("rowContext", invalidOptionsContext)
			}
		case len(target.parents) == 0:
			chain = []chainLink{}
		case dep.path.scope == "row" && len(d.parents) >= len(target.parents) && slices.Equal(d.parents[:len(target.parents)], target.parents):
			chain = owner[:len(target.parents)]
		default:
			known = false
		}
		if dep.path.scope == "row" && (!known || len(chain) < len(owner) || !slices.EqualFunc(chain[:len(owner)], owner, sameLink)) {
			return oc, page.Invalid("dependencyContexts."+dep.name, invalidOptionsContext)
		}
		if !known {
			return oc, page.Invalid("rowContext", invalidOptionsContext)
		}
		var row *obj
		var rec source.Record
		var locked bool
		if inPicker && slices.Equal(target.parents, d.parents) && slices.EqualFunc(chain, owner, sameLink) {
			rec, locked = oc.Record, ownerLocked
		} else {
			row, rec, locked, err = r.rowAt(ctx, target, chain, recordKey)
		}
		if err != nil {
			return oc, rowContextError(err)
		}
		value := depends[dep.name]
		if locked || !target.fld.isEditable(rec) {
			if row != nil && declaredAt(decls, target.parents[len(target.parents)-1]).relation() != relRepeater {
				value, err = target.fld.valueFromJSON(plain(row).(map[string]any))
			} else {
				value, err = target.fld.valueFor(rec)
			}
			if err != nil {
				return oc, err
			}
		}
		v, err := r.dependencyValue(ctx, env, dep.name, target.fld, value)
		if err != nil {
			return oc, err
		}
		oc.Depends[dep.name] = v
	}
	if lockedOut != nil {
		*lockedOut = ownerLocked
	}
	return oc, nil
}

// rowContextError is a rowAt error as the options endpoint answers it: a row context that does
// not fit is a 422 under rowContext, anything else (storage) the caller's 500.
func rowContextError(err error) error {
	if errors.Is(err, ErrInvalidRowContext) {
		return page.Invalid("rowContext", invalidOptionsContext)
	}
	return err
}

// sameLink reports two chain links equal: path, key and id.
func sameLink(a, b chainLink) bool {
	return a.path == b.path && a.key == b.key && (a.id == nil) == (b.id == nil) && (a.id == nil || *a.id == *b.id)
}

// declaredEntry is the declaration at template (its field nil when there is none).
func declaredEntry(decls []declared, template string) declared {
	for _, d := range decls {
		if d.template == template {
			return d
		}
	}
	return declared{}
}

// dependencyValue is the canonical value of the dependency name, value being the target
// field's submitted value or, when the field is not editable, its stored one
// (FormOptionContext::value): checked for its shape, then with the field's own server rules with
// "value" as the attribute (no custom messages), the failures under depends.<name>.
func (f *Form) dependencyValue(ctx context.Context, env Env, name string, target *Field, value any) (any, error) {
	r := f.root()
	key := "depends." + name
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

// checkEligibility refuses a remote select or multiple select value that is not a choice of its
// source any more (brume-laravel's RelationPlanner eligibility, B§3.6). clean is what run
// returned for this scope, so only active, editable fields are in it. Each remote select or
// multiple select in clean is checked in declaration order, the rows of a JSON repeater at its
// place (each row's fields in its own scope: "Nested JSON remote fields still require
// eligibility"); its source is opened with the edited record and its dependencies' values
// (value: the submitted ones, or the stored ones for a field not taken; a Row path read in the
// same row). Each id must be a string equal to its normalized key and not repeated, else a 422
// "Invalid relation graph."; it must then be among the source's rows, else "Selection is not
// currently eligible.", both at the field's concrete path (items.0.product). The ids before the
// first malformed or repeated one are looked up in the source first, so one of them that is not
// there is answered "Selection is not currently eligible." even when a later id is malformed;
// only then is the malformed id answered "Invalid relation graph.". Remote tags and autocompletes are not checked.
//
// A relation picker in clean (of any kind: JSON, BelongsTo, Pivot or Direct; ruling G5b-R7) has
// its selections' ids checked the same way, at the field's path, in submitted order. Its new
// selections have already passed checkNewSelections, so only a kept selection can fail here. Its Extra
// fields hold no remote field (checkRelationRowTypes), nor do relation repeater rows.
func (vd *validation) checkEligibility(clean map[string]any) error {
	for _, fld := range vd.form.fields {
		v, present := lookup(clean, fld.path())
		if !present {
			continue
		}
		if fld.typ == "relation" {
			// A relation picker's selections, of every kind: each id canonical and in the source.
			plan, err := vd.plannedRows(fld)
			if err != nil {
				return err
			}
			ids := make([]any, len(plan.rows))
			for i, r := range plan.rows {
				ids[i] = r.id
			}
			if err := vd.eligible(fld, ids); err != nil {
				return err
			}
			rows, _ := v.([]any)
			if fld.singleSelection() && v != nil {
				rows = []any{v}
			}
			for i, item := range rows {
				row, _ := item.(map[string]any)
				if row == nil || i >= len(plan.rows) {
					return errors.New("brume: invalid clean selection")
				}
				if err := vd.child(plan.rows[i], fld).checkEligibility(row); err != nil {
					return err
				}
			}
			continue
		}
		if fld.rows != nil {
			plan, err := vd.plannedRows(fld)
			if err != nil {
				return err
			}
			rows, _ := v.([]any)
			for i, item := range rows {
				row, _ := item.(map[string]any)
				if i >= len(plan.rows) || row == nil {
					return errors.New("brume: clean rows do not match the row plan of " + fld.path())
				}
				if err := vd.child(plan.rows[i], fld).checkEligibility(row); err != nil {
					return err
				}
			}
			continue
		}
		if fld.remote == nil || fld.typ == "tags" || fld.typ == "autocomplete" {
			continue
		}
		if err := vd.eligible(fld, v); err != nil {
			return err
		}
	}
	return nil
}

// eligible checks the ids v holds for fld, a field of this scope.
func (vd *validation) eligible(fld *Field, v any) error {
	path := fld.path()
	if vd.row != nil {
		path = vd.row.path + "." + path
	}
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
			return page.Invalid(path, invalidGraph)
		}
		if x != "" {
			ids = []any{x}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	set, err := vd.openSource(fld, path)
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
	found, err := lookupIDs(vd, set, valid)
	if err != nil {
		return err
	}
	for _, s := range valid {
		if !found[s] {
			return page.Invalid(path, "Selection is not currently eligible.")
		}
	}
	if bad >= 0 {
		return page.Invalid(path, invalidGraph)
	}
	return nil
}

// lookupIDs is which of ids the option set lists (one lookup; none for no ids).
func lookupIDs(vd *validation, set *source.OptionSet, ids []string) (map[string]bool, error) {
	found := map[string]bool{}
	if len(ids) == 0 {
		return found, nil
	}
	items, err := set.Lookup(vd.ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		found[it.Value] = true
	}
	return found, nil
}

// openSource opens fld's option source for the record and its dependencies' values (the
// submitted ones, or the stored ones for a field not taken; a Row path read in the same row). A
// dependency value of the wrong shape is a 422 "Invalid relation graph." at path.
func (vd *validation) openSource(fld *Field, path string) (*source.OptionSet, error) {
	oc := source.OptionContext{Record: vd.rec, Depends: map[string]any{}}
	for _, d := range fld.dependsOn {
		// The dependency's value in whichever scope holds it: the page's, or this row's.
		var target *Field
		var dv any
		err := vd.top.walk(vd.concrete(d.path), func(scope *validation, f *Field) error {
			var err error
			target = f
			dv, err = scope.value(f)
			return err
		})
		if err != nil {
			return nil, err
		}
		if target == nil {
			return nil, fmt.Errorf("brume: dependency %q of %s names no field", d.name, path)
		}
		ok, canon := canonical(target, dv)
		if !ok {
			return nil, page.Invalid(path, invalidGraph)
		}
		oc.Depends[d.name] = canon
	}
	return fld.remote.Open(vd.ctx, oc)
}

// checkNewSelections is RelationPlanner::owner for the root's relation pickers, which runs while
// the planner first evaluates the form, before any rule: in declaration order, each picker whose
// selections are the submitted ones (editable, active and submitted) has each selection's id
// checked to be canonical, and each new selection (one the record does not hold) to be in the
// option source. Either failure is a 422 "Invalid relation graph." at the picker's path; the first
// is the answer. A selection the record holds that has left the source is
// checkEligibility's "Selection is not currently eligible.", after the rules (ruling T7-a).
func (vd *validation) checkNewSelections() error {
	for _, fld := range vd.form.fields {
		if vd.stepFields != nil && !vd.stepFields[fld] {
			continue
		}
		if fld.typ != "relation" {
			continue
		}
		plan, err := vd.plannedRows(fld)
		if err != nil {
			return err
		}
		if !plan.taken || len(plan.rows) == 0 {
			continue
		}
		path := fld.path()
		set, err := vd.openSource(fld, path)
		if err != nil {
			return err
		}
		k := set.Key()
		var fresh []string
		for _, r := range plan.rows {
			canon, ok := source.NormalizeKey(k, r.id)
			if !ok || canon != r.id {
				return page.Invalid(path, invalidGraph)
			}
			if !r.exists {
				fresh = append(fresh, r.id)
			}
		}
		found, err := lookupIDs(vd, set, fresh)
		if err != nil {
			return err
		}
		for _, id := range fresh {
			if !found[id] {
				return page.Invalid(path, invalidGraph)
			}
		}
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

func (f *Form) pickerIndex(d declared) int {
	decls := f.declarations()
	for i := len(d.parents) - 1; i >= 0; i-- {
		if declaredAt(decls, d.parents[i]).typ == "relation" {
			return i
		}
	}
	return -1
}

// pickerOwner resolves the parent picker before opening an extra's option
// source. Recursion consumes one picker and its context at each level.
func (f *Form) pickerOwner(ctx context.Context, env Env, d declared, chain []chainLink, raw []any) (source.Record, bool, error) {
	invalid := page.Invalid("ancestorSources", invalidOptionsContext)
	n := f.pickerIndex(d)
	if n >= 0 && len(chain) == len(d.parents) && n < len(chain)-1 {
		prefix := d
		prefix.parents = d.parents[:n+1]
		rec, locked, err := f.pickerOwner(ctx, env, prefix, chain[:n+1], raw)
		if err != nil {
			return nil, false, err
		}
		row, _, locked, err := f.walkRows(ctx, d, chain, f.formRecordKey(env), n+1, rec, locked)
		if err != nil {
			return nil, false, err
		}
		return source.Record(plain(row).(map[string]any)), locked, nil
	}
	if n < 0 || len(chain) != n+1 {
		return nil, false, ErrInvalidRowContext
	}
	parent := declaredEntry(f.declarations(), d.parents[n])
	link := chain[n]
	if link.path != parent.template || link.id == nil || *link.id != link.key || link.key == "" || len(link.key) > maxRowKey {
		return nil, false, ErrInvalidRowContext
	}
	args := url.Values{}
	if len(raw) > len(chain) {
		return nil, false, invalid
	}
	if len(raw) > 0 {
		index := slices.IndexFunc(raw, func(v any) bool { m, ok := v.(map[string]any); return ok && m["path"] == parent.template })
		if index < 0 {
			return nil, false, invalid
		}
		if len(raw) > 1 {
			rest := slices.Delete(slices.Clone(raw), index, index+1)
			data, err := json.Marshal(rest)
			if err != nil {
				return nil, false, invalid
			}
			args.Set("ancestorSources", string(data))
		}
		item, ok := raw[index].(map[string]any)
		if !ok || item["path"] != parent.template {
			return nil, false, invalid
		}
		prefix, ok := parseChain(item["rowContext"])
		if !ok || !slices.EqualFunc(prefix, chain[:n], sameLink) {
			return nil, false, invalid
		}
		if _, ok := item["depends"].(map[string]any); !ok {
			return nil, false, invalid
		}
		for k, v := range item {
			if k == "path" {
				continue
			}
			if k != "rowContext" && k != "depends" && k != "dependencyContexts" {
				return nil, false, invalid
			}
			b, err := json.Marshal(v)
			if err != nil {
				return nil, false, invalid
			}
			args.Set(k, string(b))
		}
	} else if n != 0 {
		return nil, false, invalid
	}
	var locked bool
	oc, err := f.resolveOptionContext(ctx, env, parent, optionParams(args), &locked)
	if err != nil {
		return nil, false, err
	}
	locked = locked || !parent.fld.isEditable(oc.Record)
	set, err := parent.fld.remote.Open(ctx, oc)
	if err != nil {
		return nil, false, err
	}
	if id, ok := source.NormalizeKey(set.Key(), link.key); !ok || id != link.key {
		return nil, false, ErrInvalidRowContext
	}
	env.Context = ctx
	if n > 0 && chain[n-1].id != nil {
		env.RecordKey = *chain[n-1].id
	}
	stored, err := f.newSnapshot(oc.Record, env).storedSelections(parent.fld)
	if err != nil {
		return nil, false, err
	}
	for _, sel := range stored {
		if sel.id == link.key {
			if sel.json != nil {
				return source.Record(sel.json), locked, nil
			}
			return sel.rec, locked, nil
		}
	}
	found, err := set.Lookup(ctx, []string{link.key})
	if err != nil {
		return nil, false, err
	}
	if len(found) != 1 || found[0].Value != link.key {
		return nil, false, ErrInvalidRowContext
	}
	if parent.fld.relatedSource != nil {
		rec, err := parent.fld.relatedSource.Find(ctx, link.key)
		return rec, locked, err
	}
	return nil, locked, nil
}
