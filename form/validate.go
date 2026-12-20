package form

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"net"
	"net/mail"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// Validate checks the submitted values against the form's fields, as brume-laravel's
// FormValidator (B§1) with the host middleware's trimming and blank-to-null applied first
// (ruling G3-R5). It returns the clean values by field path: only the declared, editable and
// active fields that were submitted, as submitted (Fill turns them into columns). Undeclared keys,
// display, read-only and disabled fields, and fields whose showWhen is false are dropped without
// an error.
//
// Validate is a standalone validation, as a grid action's input form, and an upload's extra
// children, are judged (Action::validateInput, UploadArchiver): showWhen, enableWhen and
// ExcludeSelectedIn read FormValidator's evaluation, the submitted value of an editable field,
// active or not (nil when absent), else the stored one. A Resource save uses ValidateSave.
// A JSON repeater's rows are judged as ValidateSave judges them (brume-laravel's FormValidator alone
// has its own texts for a malformed row; no Go form validated this way holds a repeater).
//
// A refusal is a *page.ValidationError: every failing message per key (the field path, "tags.1",
// "period.end"), in rule order, the field's label as :attribute. Any other error is a lookup of
// Unique that failed. A declaration mistake panics.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) Validate(ctx context.Context, env Env, values map[string]any) (map[string]any, error) {
	vd, err := f.root().newValidation(ctx, env, values, false)
	if err != nil {
		return nil, f.orTreeFailure(err)
	}
	clean, err := vd.run()
	if err = f.orTreeFailure(err); err != nil {
		return nil, err
	}
	return clean, nil
}

// ValidateSave is Validate as a Resource save (and a grid's quick create) judges values:
// brume-laravel's FormSaver, whose RelationPlanner hands FormValidator its own view of the form.
// showWhen, enableWhen and ExcludeSelectedIn read a field's submitted value only when it is
// editable, active (by that same view) and submitted, else its stored value (its default on
// create). Then each remote select or multiple select in the clean values, in JSON repeater rows
// too, is checked against its source (see checkEligibility): a value that is not a choice any
// more is a 422 at its concrete path (items.0.product). Call it inside the save's transaction.
//
// Eligibility is checked for every remote field the clean values hold, row fields included.
// RelationPlanner checks only the ones its own activity (which ignores a controller failing its
// rules) finds active, a subset: a field a failing controller leaves active is written by
// Laravel unchecked, by Go checked.
//
// A JSON repeater's rows are judged as RelationPlanner judges them (see judgeRows); its clean
// value is the list of rows, each {_brume: {key}} and its clean row values. The rows are matched
// with the stored rows of the form's record by key, never by position, and every run plans them
// again from that record (rowPlan).
//
// A relation container (a HasMany repeater, a relation picker of any kind) is judged the same
// way, its stored rows read again on every run with ctx (its store's Children, locked inside the
// save's transaction): a repeater row names a child by _brume.id, which must be one of this
// record's children; a selection is {id, ...extras}, its id then checked against the picker's
// option source as a remote select's is (see plannedChildren, plannedSelections and
// checkEligibility). Its clean value is the rows ({_brume: {key, id}} for a row naming a child)
// or selections. A container that is absent, read-only or inactive keeps its children: it is
// left out of the clean values. Each run that passes records the relation plan Saving writes
// from (relationPlan); one that refuses leaves none.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) ValidateSave(ctx context.Context, env Env, values map[string]any) (map[string]any, error) {
	r := f.root()
	// An earlier run's plan is dropped, and this run's kept only once it passes: Fill and Archive
	// never read the plan of a refused save.
	r.rowPlan, r.rowSources, r.relations = nil, nil, nil
	vd, err := r.newValidation(ctx, env, values, true)
	if err != nil {
		return nil, f.orTreeFailure(err)
	}
	clean, err := vd.run()
	if err == nil {
		err = vd.checkEligibility(clean)
	}
	if err = f.orTreeFailure(err); err != nil {
		return nil, err
	}
	relations, err := vd.relationPlan(clean)
	if err != nil {
		return nil, err
	}
	r.rowPlan, r.rowSources, r.relations = vd.plan, vd.sources, relations
	return clean, nil
}

// run judges vd's values: the active fields' rules, then the after hooks, then the rows of the
// JSON repeaters. It returns the clean values or the refusal.
func (vd *validation) run() (map[string]any, error) {
	clean, errs, err := vd.judge()
	if err != nil {
		return nil, err
	}
	if errs != nil {
		return nil, errs.result()
	}
	return clean, nil
}

// judge is run for one scope, the page or a row: the clean values, or the refusal's messages
// keyed relative to the scope.
func (vd *validation) judge() (map[string]any, *errorList, error) {
	r := vd.form
	if vd.row == nil {
		// RelationPlanner prepares every collection before judging anything: each repeater's rows
		// are planned (and their storage read) whether submitted or not.
		// So is every relation container's: its children are read once per run.
		for _, fld := range r.fields {
			if vd.stepFields != nil && !vd.stepFields[fld] {
				continue
			}
			if fld.rowForm() != nil {
				if _, err := vd.value(fld); err != nil {
					return nil, nil, err
				}
			}
		}
		// Then, before any rule, each new picker selection is looked up in its source.
		if err := vd.checkNewSelections(); err != nil {
			return nil, nil, err
		}
	}
	var plain, items []ruleSet
	for _, fld := range r.fields {
		if vd.stepFields != nil && !vd.stepFields[fld] {
			continue
		}
		active, err := vd.isActive(fld)
		if err != nil {
			return nil, nil, err
		}
		if !active {
			continue
		}
		p, i := vd.ruleSets(fld)
		plain, items = append(plain, p...), append(items, i...)
	}
	// Laravel expands a path.* rule into one rule per item after every other rule.
	for _, rs := range append(plain, items...) {
		msgs, err := vd.check(rs, true)
		if err != nil {
			return nil, nil, err
		}
		for _, m := range msgs {
			vd.errs.add(rs.key, m)
		}
	}
	if err := vd.afterChecks(); err != nil {
		return nil, nil, err
	}
	if len(vd.errs.order) > 0 {
		return nil, vd.errs, nil
	}

	clean := map[string]any{}
	for _, fld := range r.fields {
		if vd.stepFields != nil && !vd.stepFields[fld] {
			continue
		}
		if !vd.active[fld] {
			continue
		}
		v, ok := lookup(vd.values, fld.path())
		if !ok {
			continue
		}
		if fld.rowForm() != nil {
			if fld.relationContainer() {
				// A relation container whose rows are not the submitted ones keeps its children: it
				// is left out of the clean values, and its plan is untouched.
				plan, err := vd.plannedRows(fld)
				if err != nil {
					return nil, nil, err
				}
				if !plan.taken {
					continue
				}
			}
			rows, errs, err := vd.judgeRows(fld)
			if err != nil || errs != nil {
				return nil, errs, err
			}
			v = rows
		}
		dataSet(clean, fld.path(), v)
	}
	if vd.row != nil {
		if err := vd.keepStored(clean); err != nil {
			return nil, nil, err
		}
	}
	return clean, nil, nil
}

// newValidation is the state Validate judges values with: the values normalized, the fields by
// path and the condition controllers. f is the root; planner picks the view conditions read (see
// validation.planner).
func (f *Form) newValidation(ctx context.Context, env Env, values map[string]any, planner bool) (*validation, error) {
	f.check(false)
	if err := f.useRichText(env); err != nil {
		return nil, err
	}
	f.useContext(ctx)
	vd := &validation{
		ctx: ctx, env: env, form: f, rec: f.record, planner: planner,
		values:      Normalize(values),
		controllers: map[string]bool{},
		plan:        map[string]*plannedRow{},
		sources:     map[string]bool{},
		children:    map[*plannedRow]*validation{},
	}
	vd.top = vd
	if vd.values == nil {
		vd.values = map[string]any{}
	}
	if f.record != nil {
		key := env.RecordKey
		if key == "" {
			key = phpval.String(recordKey(env, f.record))
		}
		vd.recordKey = &key
	}
	// The controllers by template (DeclarationRegistry::resolve), row fields' included.
	decls := f.declarations()
	for _, d := range decls {
		for _, c := range []*Condition{d.fld.effectiveShowWhen(), d.fld.enableWhen} {
			if c == nil {
				continue
			}
			for _, leaf := range c.leaves() {
				if template, _ := lookupTemplate(decls, d.resolve(leaf.field)); template != "" {
					vd.controllers[template] = true
				}
			}
		}
	}
	vd.prepare()
	return vd, nil
}

// prepare makes the scope's maps and normalizes its values field by field, as FormValidator does
// before judging them.
func (vd *validation) prepare() {
	f := vd.form
	vd.byPath = map[string]*Field{}
	vd.active = map[*Field]bool{}
	vd.taken = map[*Field]bool{}
	vd.invalid = map[*Field]bool{}
	vd.evaluated = map[*Field]any{}
	vd.rowPlans = map[*Field]*rowsPlan{}
	vd.errs = &errorList{msgs: map[string][]string{}}
	for _, fld := range f.fields {
		vd.byPath[fld.path()] = fld
	}
	// FormValidator: an empty rich text document (RichText::isEmptyDocument) is null, so required
	// and its kin report it. Over-limit input is left as submitted for the limit rule.
	for _, fld := range f.fields {
		if fld.typ != "richText" {
			continue
		}
		v, _ := lookup(vd.values, fld.path())
		if s, ok := v.(string); ok && f.pageForm().rich.isEmptyDocument(s) {
			replaceAt(vd.values, fld.path(), nil)
		}
	}
	// Field::normalizeBlank of the keyValue, list and tree fields (Structural::normalize; a tree with
	// an unknown id is left as sent, Tree::normalizeBlank) and of the
	// markdown fields (line endings made "\n", a JS-trim-blank text null, so lengths count the
	// text as stored) and of the maps (a JS-trim blank bound nil), for the editable fields submitted.
	for _, fld := range f.fields {
		if !fld.isStructural() && fld.typ != "markdown" && fld.typ != "map" || !fld.isEditable(vd.rec) {
			continue
		}
		v, ok := lookup(vd.values, fld.path())
		switch {
		case !ok:
		case fld.typ == "markdown":
			replaceAt(vd.values, fld.path(), markdownCanonical(v))
		case fld.typ == "map":
			replaceAt(vd.values, fld.path(), mapNormalizeBlank(v))
		case fld.typ == "tree":
			replaceAt(vd.values, fld.path(), fld.treeNormalizeBlank(v))
		default:
			replaceAt(vd.values, fld.path(), normalizeStructural(fld, v))
		}
	}
}

type validation struct {
	stepFields  map[*Field]bool
	ctx         context.Context
	env         Env
	form        *Form
	rec         source.Record  // the page record (nil on create), in a row scope too
	values      map[string]any // the normalized submitted values of this scope (a row's, in a row)
	byPath      map[string]*Field
	controllers map[string]bool // the templates some showWhen or enableWhen reads (shared by every scope)
	invalid     map[*Field]bool // isInvalid's answers
	active      map[*Field]bool // FormValidator's activity: the field is validated and written
	taken       map[*Field]bool // RelationPlanner's activity (planner view): value takes the submitted value
	evaluated   map[*Field]any
	errs        *errorList
	// planner makes conditions and exclusions read value (RelationPlanner's view, a Resource
	// save: ValidateSave) instead of evaluation (FormValidator's own, Validate).
	planner bool

	// JSON repeater rows. The page's validation is the top scope; each planned row gets its own
	// scope (child), whose form is the row form and whose values are the row's.
	top            *validation
	row            *plannedRow // nil in the top scope
	locked         bool        // a repeater holding the row is not editable
	templatePrefix string      // "" in the top scope, "items.*." in a row of items
	rowPlans       map[*Field]*rowsPlan
	// Top scope only.
	// A declaration is shared by all its submitted rows, including nested parents.
	uniqueValues map[submittedUnique]bool
	recordKey    *string                     // the record key the legacy row keys hash (nil on create)
	plan         map[string]*plannedRow      // every planned row by concrete path (Form.rowPlan)
	sources      map[string]bool             // the repeaters planned from the submitted rows, by rowsKey (Form.rowSources)
	children     map[*plannedRow]*validation // each planned row's scope
}

// ruleSet is the rules of one error key.
type ruleSet struct {
	key      string
	fld      *Field
	rules    []ruleSpec
	nullable bool
}

// serverRules are the field's rules on its own path, in Laravel's order: the implied rules (the
// same list the client rules come from), the host's Rules, unique, then the strict-bool check a
// switch gets when a condition reads it (Field::serverRules, FormValidator).
func (vd *validation) serverRules(fld *Field, withUnique bool) []ruleSpec {
	rules := fld.impliedRules()
	if fld.typ == "markdown" {
		// Markdown::serverRules: bail and the encoding check first, so invalid UTF-8 is refused
		// alone and nothing else judges it.
		rules = append([]ruleSpec{{name: "bail"}, {name: "markdownEncoding"}}, rules...)
	}
	for i := range fld.rules {
		rules = append(rules, ruleSpec{"host", []string{strconv.Itoa(i)}})
	}
	if fld.unique && withUnique {
		rules = append(rules, ruleSpec{name: "unique"})
	}
	if fld.typ == "richText" {
		// RichText::serverRules: the limit rule after every other.
		rules = append(rules, ruleSpec{name: "richTextLimit"})
	}
	if fld.typ == "switch" && vd.controllers[vd.templatePrefix+fld.path()] {
		rules = append(rules, ruleSpec{name: "strictBool"})
	}
	return rules
}

// ruleSets are an active field's rule sets: its path and a range's bounds, then one per submitted
// item of a multi-value field.
func (vd *validation) ruleSets(fld *Field) (plain, items []ruleSet) {
	path := fld.path()
	plain = append(plain, ruleSet{path, fld, vd.serverRules(fld, true), true})
	switch fld.typ {
	case "multipleSelect", "checkbox", "tags":
		itemRules := []ruleSpec{{name: "string"}}
		if fld.typ != "tags" && fld.schema.has("options") {
			itemRules = append(itemRules, ruleSpec{"in", fld.optionValues()})
		}
		if fld.typ == "tags" && fld.maxLength != nil {
			itemRules = append(itemRules, ruleSpec{"max", []string{strconv.Itoa(*fld.maxLength)}})
		}
		v, _ := lookup(vd.values, path)
		for _, k := range itemKeys(v) {
			items = append(items, ruleSet{path + "." + k, fld, itemRules, false})
		}
	case "dateRange", "datetimeRange":
		format := dateFormat
		if fld.typ == "datetimeRange" {
			format = datetimeFormat
		}
		bound := []ruleSpec{{"date_format", []string{format}}}
		end := slices.Clone(bound)
		if start, _ := lookup(vd.values, path+".start"); start != nil {
			end = append(end, ruleSpec{"after_or_equal", []string{path + ".start"}})
		}
		plain = append(plain, ruleSet{path + ".start", fld, bound, true}, ruleSet{path + ".end", fld, end, true})
	case "range", "timeRange":
		// Range and TimeRange::boundRules; only a range checks the order, on its end.
		pattern := timePattern
		if fld.typ == "range" {
			pattern = fld.boundPattern()
		}
		bound := []ruleSpec{{name: "string"}, {"regex", []string{pattern}}}
		end := slices.Clone(bound)
		if fld.typ == "range" {
			end = append(end, ruleSpec{"rangeOrder", []string{path + ".start"}})
		}
		plain = append(plain, ruleSet{path + ".start", fld, bound, true}, ruleSet{path + ".end", fld, end, true})
	}
	return plain, items
}

// itemKeys are the keys of a submitted list (indexes) or object (sorted names); none otherwise.
func itemKeys(v any) []string {
	var keys []string
	switch x := v.(type) {
	case []any:
		for i := range x {
			keys = append(keys, strconv.Itoa(i))
		}
	case map[string]any:
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
	}
	return keys
}

// check is every message rs's rules give the value at rs.key, in order. As Laravel's validator, a
// rule other than required skips an absent value, a blank string and (when nullable) nil, and
// nothing runs after required fails. withUnique false skips the unique lookup.
func (vd *validation) check(rs ruleSet, withUnique bool) ([]string, error) {
	v, present := lookup(vd.values, rs.key)
	kind := sizeKind(rs.rules)
	bail := slices.ContainsFunc(rs.rules, func(r ruleSpec) bool { return r.name == "bail" })
	var msgs []string
	for _, r := range rs.rules {
		if r.name != "required" {
			if s, ok := v.(string); !present || ok && strings.Trim(s, " \t\n\r\x00\x0b") == "" || v == nil && rs.nullable {
				continue
			}
		}
		if r.name == "unique" && !withUnique {
			continue
		}
		msg, err := vd.rule(rs, r, v, present, kind)
		if err != nil {
			return nil, err
		}
		if msg != "" {
			msgs = append(msgs, msg)
			if r.name == "required" || bail {
				break
			}
		}
	}
	return msgs, nil
}

// rule is the message rule r gives v, "" when v passes.
func (vd *validation) rule(rs ruleSet, r ruleSpec, v any, present bool, kind string) (string, error) {
	fld, locale := rs.fld, vd.env.Locale
	fail := func(params map[string]string) (string, error) {
		return fld.message(locale, r.name, kind, params), nil
	}
	ok := true
	switch r.name {
	case "required":
		ok = present && !phpval.Blank(v)
	case "bail":
		return "", nil
	case "markdownEncoding":
		// Markdown::encodingRule: the form line, never the field's own message.
		if !validUTF8(v) {
			return i18n.T(locale, "form.markdown_encoding", map[string]string{"attribute": fld.label}), nil
		}
		return "", nil
	case "richTextLimit":
		// RichText::limitRule: the form line, never the field's own message.
		if s, isString := v.(string); isString {
			if violation := vd.form.pageForm().rich.clean(s).violation; violation != "" {
				return i18n.T(locale, "form.rich_text_"+violation, map[string]string{"attribute": fld.label}), nil
			}
		}
		return "", nil
	case "string":
		_, ok = v.(string)
	case "numeric":
		ok = phpval.Numeric(v)
	case "integer":
		ok = isScalar(v) && phpval.Integer(v)
	case "boolean":
		ok = phpval.Boolean(v)
	case "email":
		s, isString := v.(string)
		ok = isString && validEmail(s)
	case "url":
		s, isString := v.(string)
		ok = isString && validURL(s)
	case "in":
		// validateIn: in_array((string) $value, $choices, true), so "07" is not "7".
		ok = isScalar(v) && slices.Contains(r.params, phpval.String(v))
	case "array":
		ok = isArray(v) && arrayKeysIn(v, r.params)
	case "list":
		ok = isList(v)
	case "date_format":
		s, isString := stringOrNumber(v)
		ok = isString && dateMatches(r.params[0], s)
		if !ok {
			return fail(map[string]string{"format": r.params[0]})
		}
	case "after_or_equal":
		ok = vd.afterOrEqual(rs, r.params[0], v)
		if !ok {
			return fail(map[string]string{"date": fld.label})
		}
	case "min", "max":
		limit, _ := strconv.ParseFloat(r.params[0], 64)
		n := size(v, kind == "numeric")
		ok = r.name == "min" && n >= limit || r.name == "max" && n <= limit
		if !ok {
			return fail(map[string]string{r.name: r.params[0]})
		}
	case "regex":
		s, isString := stringOrNumber(v)
		if fld.decimalTyped() && r.params[0] == fld.strictPattern() {
			d, _ := fld.schema.get("decimals")
			ok = isString && strictDecimal(s, d.(int))
		} else {
			ok = isString && fld.compiled(r.params[0]).MatchString(s)
		}
	case "ip":
		// Ip::impliedRules' closure: a non-string gets the catalog line even when the field has
		// its own message; the address is judged JS-trimmed, as the browser sends it.
		key := r.params[0]
		s, isString := v.(string)
		if !isString {
			return i18n.T(locale, "validation."+key, map[string]string{"attribute": fld.label}), nil
		}
		if text := phpval.JSTrim(s); text != "" && !phpval.FilterIP(text, key != "ipv6", key != "ipv4") {
			return fld.message(locale, key, kind, nil), nil
		}
		return "", nil
	case "timezone":
		// timezone:all: one of PHP's identifiers, compared strictly.
		s, isString := v.(string)
		ok = isString && slices.Contains(timezoneIDs, s)
	case "sliderStep":
		// Slider::impliedRules' closure: a number off the grid gets the form line, never the
		// field's own message.
		if phpval.Numeric(v) && !onGrid(size(v, true), *fld.min, fld.sliderStep()) {
			return i18n.T(locale, "form.slider_step", map[string]string{
				"attribute": fld.label, "step": phpval.Float(fld.sliderStep()), "min": phpval.Float(*fld.min),
			}), nil
		}
		return "", nil
	case "boundsBlank":
		// DateRange::allBoundsBlankRule: a required range with every bound null or blank is
		// missing; an empty or non-array value is left to the other rules (a list has no bounds).
		var bounds map[string]any
		switch x := v.(type) {
		case map[string]any:
			bounds = x
		case []any:
			bounds = map[string]any{}
		}
		if bounds == nil || reflect.ValueOf(v).Len() == 0 {
			return "", nil
		}
		for _, b := range []string{"start", "end"} {
			if s, isString := bounds[b].(string); isString && phpval.PHPTrim(s) != "" || !isString && bounds[b] != nil {
				return "", nil
			}
		}
		return fld.message(locale, "required", kind, nil), nil
	case "mapBlank":
		// Map::allBlankRule: a required point with both bounds blank is missing.
		if mapAllBlank(v) {
			return fld.message(locale, "required", kind, nil), nil
		}
		return "", nil
	case "rangeOrder":
		// Range::boundRules' closure on the end: both bounds plain decimals and the end below the
		// start, compared exactly. The form line, never the field's own message.
		start, _ := lookup(vd.values, r.params[0])
		a, aString := start.(string)
		b, bString := v.(string)
		if aString && bString && plainDecimal.MatchString(a) && plainDecimal.MatchString(b) && compareDecimal(a, b) > 0 {
			return i18n.T(locale, "form.range_order", nil), nil
		}
		return "", nil
	case "host":
		i, _ := strconv.Atoi(r.params[0])
		return fld.rules[i](locale, fld.label, v), nil
	case "unique":
		return vd.unique(fld, v)
	case "strictBool":
		if _, isBool := v.(bool); !isBool {
			return i18n.T(locale, "validation.boolean", map[string]string{"attribute": fld.label}), nil
		}
	default:
		panic("brume: unknown form rule " + r.name)
	}
	if ok {
		return "", nil
	}
	return fail(nil)
}

// The database cannot see other submitted rows still in the save plan.
type submittedUnique struct {
	field      *Field
	normalized string
}

// samePivotIdentity compares both sides of a pivot, including the owner. A related
// ID alone may also occur on another owner's link.
func samePivotIdentity(keys []string, a, b source.Record) bool {
	for _, key := range keys {
		left, foundLeft := a[key]
		right, foundRight := b[key]
		if !foundLeft || !foundRight || !reflect.DeepEqual(left, right) {
			return false
		}
	}
	return true
}

// unique checks the declared scope and excludes only the record being written.
func (vd *validation) unique(fld *Field, v any) (string, error) {
	src := vd.env.Source
	if fld.uniqueSource != nil {
		src = fld.uniqueSource
		if vd.row != nil {
			// Compare normalized values just as Distinct does, across this declaration.
			_, normalized := canonical(fld, v)
			encoded, err := json.Marshal(normalized)
			if err != nil {
				return "", err
			}
			if vd.top.uniqueValues == nil {
				vd.top.uniqueValues = make(map[submittedUnique]bool)
			}
			item := submittedUnique{fld, string(encoded)}
			if vd.top.uniqueValues[item] {
				return fld.message(vd.env.Locale, "unique", "string", nil), nil
			}
			vd.top.uniqueValues[item] = true
		}
	}
	if src == nil {
		return "", errors.New("brume: Unique needs the form's Env.Source (field " + fld.path() + ")")
	}
	q := source.Query{Conditions: []source.Condition{{Field: fld.columnName(), Op: source.Eq, Value: v}}, Limit: 1, NoCount: true}
	key := src.Key().Field
	id := vd.rec[key]
	var pivotKeys []string
	if vd.row != nil && fld.uniqueSource != nil {
		owner := vd.form.root().owner
		switch {
		case !vd.row.model:
			// JSON rows inherit the parent record, never a child identity.
			id = nil
		case owner.relation() == relPivot && vd.row.exists:
			// Related IDs can repeat across parents. Read at most two matches:
			// only a single match on the whole link identity can be self.
			if keys := owner.identityColumns(); len(keys) >= 2 {
				pivotKeys = keys
				q.Limit = 2
				id = nil
			}
		case owner.relation() == relDirect && vd.rec == nil:
			// Attaching a direct child updates an existing record. The same
			// submitted ID is independently checked by the picker and store.
			if keys := owner.identityColumns(); len(keys) >= 2 && keys[1] == key {
				if normalized, ok := source.NormalizeKey(src.Key(), vd.row.id); ok && normalized == vd.row.id {
					id = normalized
				}
			}
		}
	}
	if id != nil {
		q.Conditions = append(q.Conditions, source.Condition{Field: key, Op: source.Ne, Value: id})
	}
	res, err := src.Query(vd.ctx, q)
	if err != nil {
		return "", err
	}
	if len(pivotKeys) > 0 && len(res.Rows) == 1 && samePivotIdentity(pivotKeys, vd.rec, res.Rows[0]) {
		return "", nil
	}
	if len(res.Rows) > 0 {
		return fld.message(vd.env.Locale, "unique", "string", nil), nil
	}
	return "", nil
}

// plainDecimal is a decimal the range order check compares: an optional "-", digits, and digits
// after a point if there is one.
var plainDecimal = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]+)?$`)

// compareDecimal is Range::compare: -1, 0 or 1 as the plain decimal a is below, equal to or above
// b, compared as strings, so no float rounding: leading zeros of the whole part and trailing zeros
// of the fraction do not count, and -0 is 0.
func compareDecimal(a, b string) int {
	part := func(text string) (whole, fraction string, negative bool) {
		negative = strings.HasPrefix(text, "-")
		whole, fraction, _ = strings.Cut(strings.TrimLeft(text, "-"), ".")
		if w := strings.TrimLeft(whole, "0"); w != "" {
			whole = w
		} else if whole != "" {
			whole = "0"
		}
		fraction = strings.TrimRight(fraction, "0")
		return whole, fraction, negative && !(whole == "0" && fraction == "")
	}
	aWhole, aFraction, aNegative := part(a)
	bWhole, bFraction, bNegative := part(b)
	if aNegative != bNegative {
		if aNegative {
			return -1
		}
		return 1
	}
	width := max(len(aWhole), len(bWhole))
	length := max(len(aFraction), len(bFraction))
	pad := func(whole, fraction string) string {
		return strings.Repeat("0", width-len(whole)) + whole + fraction + strings.Repeat("0", length-len(fraction))
	}
	magnitude := strings.Compare(pad(aWhole, aFraction), pad(bWhole, bFraction))
	if aNegative {
		return -magnitude
	}
	return magnitude
}

// afterOrEqual is Laravel's after_or_equal:<other> with a date_format rule: both dates read with
// the format (or, failing that, a common date layout), the other one passing when it is null.
func (vd *validation) afterOrEqual(rs ruleSet, other string, v any) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}
	layout := goLayout(dateFormat)
	if rs.fld.typ == "datetimeRange" {
		layout = goLayout(datetimeFormat)
	}
	first, okFirst := parseDate(layout, s)
	second, okSecond := parseDate(layout, other)
	if !okSecond {
		ov, _ := lookup(vd.values, other)
		if ov == nil {
			return true
		}
		os, isString := ov.(string)
		if !isString {
			return false
		}
		second, okSecond = parseDate(layout, os)
	}
	return okFirst && okSecond && !first.Before(second)
}

// afterChecks are the validator's after hooks, in order: a repeater, relation picker, multi-value,
// keyValue, list or tree field must have its shape ("array", at the field's path), then a map
// without an error so far gets its point checks (mapErrors), then a keyValue or list without an
// error so far gets its count, key, value and item checks (structuralErrors), then each choice
// must be a declared option, exactly ("in"), then no choice may be one an ExcludeSelectedIn field
// holds ("distinct").
func (vd *validation) afterChecks() error {
	locale := vd.env.Locale
	for _, fld := range vd.form.fields {
		if !vd.active[fld] || !slices.Contains([]string{"repeater", "relation", "multipleSelect", "checkbox", "tags", "keyValue", "list", "tree"}, fld.typ) {
			continue
		}
		v, _ := lookup(vd.values, fld.path())
		if ok, _ := canonical(fld, v); !ok {
			vd.errs.add(fld.path(), fld.message(locale, "array", "array", nil))
		}
	}
	for _, fld := range vd.form.fields {
		// A point is judged bound by bound; required and a wrong shape keep the one field error.
		if !vd.active[fld] || fld.typ != "map" || vd.errs.has(fld.path()) {
			continue
		}
		v, ok := lookup(vd.values, fld.path())
		if !ok {
			continue
		}
		for _, e := range fld.mapErrors(locale, v) {
			key := fld.path()
			if e.suffix != "" {
				key += "." + e.suffix
			}
			vd.errs.add(key, e.message)
		}
	}
	for _, fld := range vd.form.fields {
		if !vd.active[fld] || !fld.isStructural() || vd.errs.has(fld.path()) {
			continue
		}
		v, _ := lookup(vd.values, fld.path())
		rows, ok := v.([]any)
		if !ok {
			continue
		}
		for _, e := range structuralErrors(fld, locale, rows) {
			key := fld.path()
			if e.suffix != "" {
				key += "." + e.suffix
			}
			vd.errs.add(key, e.message)
		}
	}
	for _, fld := range vd.form.fields {
		if !vd.active[fld] || !slices.Contains([]string{"multipleSelect", "checkbox"}, fld.typ) || !fld.schema.has("options") {
			continue
		}
		v, _ := lookup(vd.values, fld.path())
		options := fld.optionValues()
		for _, k := range itemKeys(v) {
			key := fld.path() + "." + k
			item, _ := lookup(vd.values, key)
			s, isString := item.(string)
			if !vd.errs.has(key) && (!isString || !slices.Contains(options, s)) {
				vd.errs.add(key, fld.message(locale, "in", "string", nil))
			}
		}
	}
	return vd.exclusionChecks()
}

// exclusionChecks fail an active field ("distinct") when one of its submitted choices is held by
// a field its ExcludeSelectedIn names (FormValidator's excludeSelectedIn hook). The other field is
// read as conditions read it (see read): from the evaluation on Validate, from value on
// ValidateSave. A "*" segment of a path reads every row. A field never excludes itself.
func (vd *validation) exclusionChecks() error {
	for _, fld := range vd.form.fields {
		if !vd.active[fld] {
			continue
		}
		own, _ := lookup(vd.values, fld.path())
		for _, p := range fld.exclusions() {
			err := vd.top.walk(vd.concrete(p), func(scope *validation, other *Field) error {
				if scope == vd && other == fld {
					return nil
				}
				v, err := scope.read(other)
				if err != nil {
					return err
				}
				others := selectionIDs(v)
				for _, selected := range selectionIDs(own) {
					if selected != nil && selected != "" && slices.ContainsFunc(others, func(o any) bool { return reflect.DeepEqual(o, selected) }) {
						vd.errs.add(fld.path(), fld.message(vd.env.Locale, "distinct", "", nil))
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// evaluation is fld's value in FormValidator's evaluation: submitted (nil when absent) when it is
// editable, else stored (its default on create). A repeater's is value's.
func (vd *validation) evaluation(fld *Field) (any, error) {
	if fld.rowForm() != nil {
		return vd.value(fld)
	}
	if !fld.isEditable(vd.rec) {
		return vd.stored(fld)
	}
	v, _ := lookup(vd.values, fld.path())
	return v, nil
}

// stored is fld's stored value: the record's (its default on create) in the top scope, the
// stored row's (its default in a new row) in a JSON row, the row's record's (its default in a new
// one) in a model row.
func (vd *validation) stored(fld *Field) (any, error) {
	if vd.row != nil && !vd.row.model {
		return fld.valueFromJSON(vd.row.stored)
	}
	return fld.valueFor(vd.rec)
}

// selectionIDs are the choices a value holds: a list's items, else the value itself.
func selectionIDs(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case map[string]any:
		return slices.Collect(maps.Values(x))
	}
	return []any{v}
}

// isInvalid reports whether fld is editable and its own rules refuse its submitted value, an
// absent one included (a required controller not sent): a condition of this scope reading it
// holds (fail-open, FormValidator's invalidPaths).
func (vd *validation) isInvalid(fld *Field) (bool, error) {
	if invalid, ok := vd.invalid[fld]; ok {
		return invalid, nil
	}
	invalid := false
	if fld.isEditable(vd.rec) {
		msgs, err := vd.check(ruleSet{fld.path(), fld, vd.serverRules(fld, false), true}, false)
		if err != nil {
			return false, err
		}
		invalid = len(msgs) > 0
	}
	vd.invalid[fld] = invalid
	return invalid, nil
}

// isActive reports whether fld is validated and written (FormValidator's activity): editable, its
// showWhen holds (A§6.3, with the when() branches it sits in) and its enableWhen holds (B§2.2),
// each read through read with a controller of this scope failing its own rules counting as
// holding.
func (vd *validation) isActive(fld *Field) (bool, error) {
	if active, ok := vd.active[fld]; ok {
		return active, nil
	}
	active := fld.isEditable(vd.rec)
	for _, c := range []*Condition{fld.effectiveShowWhen(), fld.enableWhen} {
		if active && c != nil {
			var err error
			if active, err = vd.holds(*c, vd.planner, true); err != nil {
				return false, err
			}
		}
	}
	vd.active[fld] = active
	return active, nil
}

// isTaken is RelationPlanner::active: fld's showWhen (with its when() branches) and enableWhen
// hold on value. Only a controller whose value has the wrong shape counts as holding; one failing
// its other rules does not.
func (vd *validation) isTaken(fld *Field) (bool, error) {
	if taken, ok := vd.taken[fld]; ok {
		return taken, nil
	}
	taken := true
	for _, c := range []*Condition{fld.effectiveShowWhen(), fld.enableWhen} {
		if taken && c != nil {
			var err error
			if taken, err = vd.holds(*c, true, false); err != nil {
				return false, err
			}
		}
	}
	vd.taken[fld] = taken
	return taken, nil
}

// read is what conditions and exclusions read for fld: value on ValidateSave, evaluation on
// Validate.
func (vd *validation) read(fld *Field) (any, error) {
	if vd.planner {
		return vd.value(fld)
	}
	return vd.evaluation(fld)
}

// value is RelationPlanner::value: fld's submitted value when it is editable (in a row whose
// repeaters are editable), taken (isTaken) and submitted, else its stored value (its default on
// create or in a new row). A repeater's is its planned rows, each {_brume: {key}} and every row
// field's value; a relation picker's its planned selections, each {id} and every Extra field's
// value (a Multiple(false) picker's the one selection or nil).
func (vd *validation) value(fld *Field) (any, error) {
	if v, ok := vd.evaluated[fld]; ok {
		return v, nil
	}
	if fld.rowForm() != nil {
		plan, err := vd.plannedRows(fld)
		if err != nil {
			return nil, err
		}
		rows := []any{}
		for _, r := range plan.rows {
			scope := vd.child(r, fld)
			row := map[string]any{"_brume": map[string]any{"key": r.key}}
			if fld.typ == "relation" {
				row = map[string]any{"id": r.id}
			}
			for _, cf := range fld.rowForm().fields {
				v, err := scope.value(cf)
				if err != nil {
					return nil, err
				}
				dataSet(row, cf.path(), v)
			}
			rows = append(rows, row)
		}
		var v any = rows
		if fld.singleSelection() {
			v = nil
			if len(rows) > 0 {
				v = rows[0]
			}
		}
		vd.evaluated[fld] = v
		return v, nil
	}
	taken := !vd.locked && fld.isEditable(vd.rec)
	if taken {
		var err error
		if taken, err = vd.isTaken(fld); err != nil {
			return nil, err
		}
	}
	v, present := lookup(vd.values, fld.path())
	if !taken || !present {
		var err error
		if v, err = vd.stored(fld); err != nil {
			return nil, err
		}
	}
	vd.evaluated[fld] = v
	return v, nil
}

// condValue is a condition operand as holds read it: the field at its path (nil when no field
// is there, a row that does not exist) and its value.
type condValue struct {
	scope *validation
	fld   *Field
	v     any
}

// holds evaluates c (Conditions::evaluate) on the values its controllers have: value when planner,
// else evaluation. A path is resolved against this scope's row (ConditionPath::resolve) and read
// in whichever scope holds it. c holds when any controller has a value of the wrong shape for its
// type or, with ruleFailures, is a field of this scope refusing its own rules (FormValidator's
// invalidPaths, judged on the submitted values in both views).
func (vd *validation) holds(c Condition, planner, ruleFailures bool) (bool, error) {
	values := map[string]condValue{}
	for _, leaf := range c.leaves() {
		path := vd.concrete(leaf.field)
		var cv condValue
		err := vd.top.walk(path, func(scope *validation, fld *Field) error {
			var v any
			var err error
			if planner {
				v, err = scope.value(fld)
			} else {
				v, err = scope.evaluation(fld)
			}
			cv = condValue{scope, fld, v}
			return err
		})
		if err != nil {
			return false, err
		}
		if ok, _ := canonical(cv.fld, cv.v); !ok {
			return true, nil
		}
		if ruleFailures && cv.scope == vd {
			invalid, err := vd.isInvalid(cv.fld)
			if err != nil {
				return false, err
			}
			if invalid {
				return true, nil
			}
		}
		values[path] = cv
	}
	return vd.eval(c, values), nil
}

// concrete is the path p names from this scope: a row path under the scope's row, a root path
// as written.
func (vd *validation) concrete(p Path) string {
	if p.scope != "row" {
		return p.path
	}
	if vd.row == nil {
		panic("brume: Row condition requires explicit row context.")
	}
	return vd.row.path + "." + p.path
}

func (vd *validation) eval(c Condition, values map[string]condValue) bool {
	switch c.op {
	case "all":
		for _, sub := range c.conditions {
			if !vd.eval(sub, values) {
				return false
			}
		}
		return true
	case "any":
		for _, sub := range c.conditions {
			if vd.eval(sub, values) {
				return true
			}
		}
		return false
	case "not":
		return !vd.eval(*c.condition, values)
	}
	cv := values[vd.concrete(c.field)]
	fld, raw := cv.fld, cv.v
	if c.op == "empty" {
		if point, ok := raw.(map[string]any); ok && fld != nil && fld.typ == "map" {
			// A map is empty when both coordinates are blank.
			return mapBoundBlank(point["lat"]) && mapBoundBlank(point["lng"])
		}
		if fld != nil && fld.isStructural() {
			// A keyValue or list is judged normalized: blank rows and items are not there.
			if ok, v := canonical(fld, raw); ok {
				raw = v
			}
		}
		return raw == nil || raw == "" || isArray(raw) && reflect.ValueOf(raw).Len() == 0
	}
	_, v := canonical(fld, raw)
	operand := func(o any) any {
		if s, ok := o.(string); ok && fld != nil && fld.decimalTyped() {
			if _, cv := canonical(fld, s); cv != nil {
				return cv
			}
		}
		return o
	}
	switch c.op {
	case "contains":
		switch xs := v.(type) {
		case []string:
			return slices.Contains(xs, c.value.(string))
		case []any:
			return slices.Contains(xs, c.value)
		}
		return false
	case "gt", "gte", "lt", "lte":
		n, ok := asNumber(v)
		if text, yes := v.(string); yes {
			var err error
			n, err = strconv.ParseFloat(text, 64)
			ok = err == nil
		}
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return false
		}
		b := c.value.(float64)
		return c.op == "gt" && n > b || c.op == "gte" && n >= b || c.op == "lt" && n < b || c.op == "lte" && n <= b
	case "in":
		return slices.ContainsFunc(c.values, func(o any) bool { return strictEqual(v, operand(o)) })
	case "eq":
		return strictEqual(v, operand(c.value))
	}
	return !strictEqual(v, operand(c.value)) // ne
}

// canonical is Conditions::canonical: whether v has the shape fld's type needs, and v as compared
// (a decimal's canonical string, a number's number). A missing field (nil) takes any value.
func canonical(fld *Field, v any) (bool, any) {
	if fld == nil {
		return true, v
	}
	if fld.isStructural() && v != nil {
		// null is a valid empty value; a string, even "", is a wrong shape.
		if !hasShape(fld.typ, v) {
			return false, v
		}
		return true, normalizeStructural(fld, v)
	}
	if v == nil || v == "" {
		return true, v
	}
	switch fld.typ {
	case "repeater":
		// A list of objects. A JSON repeater takes an empty object as PHP's empty array; a HasMany
		// repeater refuses any object, {} included, as brume-laravel does (JsonValues keeps the
		// request's {} an object, which Conditions::canonical refuses; ruling T7-a).
		if m, ok := v.(map[string]any); ok {
			return len(m) == 0 && fld.relation() != relRepeater, v
		}
		rows, ok := v.([]any)
		if !ok {
			return false, v
		}
		for _, row := range rows {
			if _, ok := row.(map[string]any); !ok {
				return false, v
			}
		}
		return true, v
	case "relation":
		// A list of selections, or with Multiple(false) one selection: each an object whose id is
		// a non-empty string (Conditions::canonical; ruling T7-a).
		if !fld.pickerMultiple() {
			return isSelection(v), v
		}
		rows, ok := v.([]any)
		if !ok {
			return false, v
		}
		for _, row := range rows {
			if !isSelection(row) {
				return false, v
			}
		}
		return true, v
	case "decimal", "currency", "rate":
		s, ok := v.(string)
		d, _ := fld.schema.get("decimals")
		if !ok || !strictDecimal(s, d.(int)) {
			return false, nil
		}
		return true, phpval.CanonicalDecimal(s, d.(int))
	case "number", "slider":
		if _, isBool := v.(bool); isBool || !isNumericValue(v) {
			return false, v
		}
		return true, numberValue(v)
	case "switch":
		_, ok := v.(bool)
		return ok, v
	case "range", "timeRange", "map":
		// An object of string or null bounds; a point's are lat and lng only.
		bounds, ok := v.(map[string]any)
		if !ok || len(bounds) == 0 || fld.typ == "map" && !arrayKeysIn(bounds, []string{"lat", "lng"}) {
			return false, v
		}
		for _, b := range bounds {
			if _, isString := b.(string); !isString && b != nil {
				return false, v
			}
		}
		return true, v
	case "multipleSelect", "checkbox", "tags":
		switch x := v.(type) {
		case []string:
			return true, v
		case []any:
			for _, item := range x {
				if _, ok := item.(string); !ok {
					return false, v
				}
			}
			return true, v
		case map[string]any:
			return len(x) == 0, v
		}
		return false, v
	case "text", "textarea", "email", "url", "password", "select", "radio", "date", "datetime",
		"mobile", "tel", "color", "ip", "icon", "autocomplete", "time", "markdown", "richText":
		_, ok := v.(string)
		return ok, v
	}
	return true, v
}

// isSelection reports whether v is a relation selection's shape: an object with a non-empty
// string id.
func isSelection(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	id, ok := m["id"].(string)
	return ok && id != ""
}

// isNumericValue is is_numeric with a finite value.
func isNumericValue(v any) bool {
	switch n := numberValue(v).(type) {
	case nil:
		return false
	case float64:
		return !math.IsInf(n, 0) && !math.IsNaN(n)
	}
	return true
}

// strictEqual is PHP's === with ints and floats compared by value.
func strictEqual(a, b any) bool {
	if x, ok := asNumber(a); ok {
		y, ok := asNumber(b)
		return ok && x == y
	}
	if isArray(a) || isArray(b) {
		return false
	}
	if _, ok := asNumber(b); ok {
		return false
	}
	return a == b
}

// asNumber is a Go number (not a bool or string) as a float64.
func asNumber(v any) (float64, bool) {
	switch v.(type) {
	case bool, string, nil:
		return 0, false
	}
	switch n := numberValue(v).(type) {
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

// sliderStep is a slider's step.
func (fld *Field) sliderStep() float64 {
	switch s := fld.schema.vals["step"].(type) {
	case int:
		return float64(s)
	case int64:
		return float64(s)
	case float64:
		return s
	}
	panic("brume: a slider without a step (" + fld.name + ")")
}

// onGrid reports whether value is min plus a whole number of steps (Slider::onGrid). It counts on
// integers scaled by the fraction digits of min and step, so 0.3 is on a 0.1 grid whatever its
// binary error: float noise below 5e-10 of the scaled value is forgiven, a real fraction is not.
func onGrid(value, min, step float64) bool {
	scale := math.Pow10(max(fractionDigits(min), fractionDigits(step)))
	scaled := value * scale
	rounded := math.Round(scaled)
	if math.Abs(scaled-rounded) > math.Max(5e-10, math.Abs(rounded)*4*floatEpsilon) {
		return false
	}
	unit := math.Round(step * scale)
	return unit > 0 && math.Mod(rounded-math.Round(min*scale), unit) == 0
}

// floatEpsilon is PHP_FLOAT_EPSILON.
const floatEpsilon = 0x1p-52

// fractionDigits counts n's fraction digits as PHP prints it with sprintf('%.12F'), trailing zeros
// dropped (twelve at most).
func fractionDigits(n float64) int {
	s := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(n, 'f', 12, 64), "0"), ".")
	if _, frac, ok := strings.Cut(s, "."); ok {
		return len(frac)
	}
	return 0
}

// strictDecimal is the strict decimal pattern ^[+-]?[0-9]+(?:\.[0-9]{0,d})?$(?![\s\S]) as code
// (Go's regexp has no lookahead): ASCII digits, an optional sign and point, at most d fraction
// digits, nothing after ("12." passes, a trailing newline does not).
func strictDecimal(s string, d int) bool {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return false
	}
	if i == len(s) {
		return true
	}
	if s[i] != '.' {
		return false
	}
	i++
	n := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		n++
	}
	return i == len(s) && n <= d
}

func isScalar(v any) bool { return !isArray(v) }

// isArray is PHP's is_array of a decoded JSON value: a list or an object.
func isArray(v any) bool {
	switch v.(type) {
	case []any, []string, map[string]any:
		return true
	}
	return false
}

// isList is array_is_list: a list, or an empty object (PHP's []).
func isList(v any) bool {
	switch x := v.(type) {
	case []any, []string:
		return true
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// arrayKeysIn is the array rule's parameters: v has no key outside keys (none when keys is empty).
func arrayKeysIn(v any, keys []string) bool {
	if len(keys) == 0 {
		return true
	}
	switch x := v.(type) {
	case map[string]any:
		for k := range x {
			if !slices.Contains(keys, k) {
				return false
			}
		}
		return true
	case []any:
		return len(x) == 0
	}
	return false
}

// stringOrNumber is the string a regex or date_format rule reads: a string, or a number's string
// form; false for anything else.
func stringOrNumber(v any) (string, bool) {
	switch v.(type) {
	case string, int64, float64:
		return phpval.String(v), true
	}
	return "", false
}

// size is what min and max compare: the number when the rules are numeric and v is numeric, the
// item count of a list or object, else the length in characters.
func size(v any, numeric bool) float64 {
	if numeric && phpval.Numeric(v) {
		switch x := v.(type) {
		case int64:
			return float64(x)
		case float64:
			return x
		case string:
			f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
			return f
		}
	}
	if isArray(v) {
		return float64(reflect.ValueOf(v).Len())
	}
	return float64(utf8.RuneCountInString(phpval.String(v)))
}

// goLayout is the Go layout of a date_format parameter.
func goLayout(format string) string {
	if format == datetimeFormat {
		return "2006-01-02T15:04"
	}
	return "2006-01-02"
}

// dateMatches is the date_format rule: s reads in the format and prints back the same.
func dateMatches(format, s string) bool {
	layout := goLayout(format)
	t, err := time.Parse(layout, s)
	return err == nil && t.Format(layout) == s
}

// lenientLayouts stand in for PHP's date_create when a date does not read in its format.
var lenientLayouts = []string{"2006-01-02", "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006/01/02", time.RFC3339}

func parseDate(layout, s string) (time.Time, bool) {
	for _, l := range append([]string{layout}, lenientLayouts...) {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// validEmail stands in for Laravel's default email rule (RFC validation): one address, without a
// display name or line breaks.
func validEmail(s string) bool {
	if strings.ContainsAny(s, "\r\n") {
		return false
	}
	a, err := mail.ParseAddress(s)
	return err == nil && a.Name == "" && a.Address == s
}

// urlPattern is Laravel's Str::isUrl pattern with the protocols http and https (possessive
// quantifiers made greedy: their classes cannot overlap what follows). An IPv6 host is checked
// with net.ParseIP.
var urlPattern = regexp.MustCompile(`(?i)^(?:http|https)://` +
	`(?:(?:(?:[_.\pL\pN-]|%[0-9A-Fa-f]{2})+:)?(?:(?:[_.\pL\pN-]|%[0-9A-Fa-f]{2})+)@)?` +
	`(?:(?:(?:(?:[\pL\pN\pS\pM\-_]+\.)+(?:xn--[a-z0-9-]+|[\pL\pN\pM]+))|[a-z0-9\-_]+)\.?|\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[([0-9a-f:.]+)\])` +
	`(?::[0-9]+)?` +
	`(?:/(?:[\pL\pN\-._~!$&'()*+,;=:@]|%[0-9A-Fa-f]{2})*)*` +
	`(?:\?(?:[\pL\pN\-._~!$&'\[\]()*+,;=:@/?]|%[0-9A-Fa-f]{2})*)?` +
	`(?:#(?:[\pL\pN\-._~!$&'()*+,;=:@/?]|%[0-9A-Fa-f]{2})*)?$`)

func validURL(s string) bool {
	m := urlPattern.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	return m[1] == "" || strings.Contains(m[1], ":") && net.ParseIP(m[1]) != nil
}

// lookup reads a dotted path through objects and lists; ok is false when it is absent.
func lookup(root map[string]any, path string) (any, bool) {
	var cur any = root
	for _, seg := range strings.Split(path, ".") {
		switch x := cur.(type) {
		case map[string]any:
			v, ok := x[seg]
			if !ok {
				return nil, false
			}
			cur = v
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(x) || !isDigits(seg) {
				return nil, false
			}
			cur = x[i]
		default:
			return nil, false
		}
	}
	return cur, true
}

// replaceAt sets the value at a dotted path that lookup found, when its parent is an object.
func replaceAt(root map[string]any, path string, v any) {
	parent, last := root, path
	if i := strings.LastIndex(path, "."); i >= 0 {
		p, _ := lookup(root, path[:i])
		m, ok := p.(map[string]any)
		if !ok {
			return
		}
		parent, last = m, path[i+1:]
	}
	parent[last] = v
}

// errorList collects messages per key in the order the keys first fail; a key keeps a message
// once (Laravel's MessageBag).
type errorList struct {
	order []string
	msgs  map[string][]string
}

func (e *errorList) add(key, msg string) {
	if _, ok := e.msgs[key]; !ok {
		e.order = append(e.order, key)
	}
	if !slices.Contains(e.msgs[key], msg) {
		e.msgs[key] = append(e.msgs[key], msg)
	}
}

func (e *errorList) has(key string) bool { return len(e.msgs[key]) > 0 }

func (e *errorList) result() *page.ValidationError {
	v := &page.ValidationError{}
	for _, k := range e.order {
		for _, m := range e.msgs[k] {
			v.Add(k, m)
		}
	}
	return v
}
