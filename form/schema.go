package form

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/phpval"
)

// ruleSpec is one of a field's implied server rules, named as Laravel names them.
type ruleSpec struct {
	name   string
	params []string
}

// Date formats as the date_format rule shows them (PHP's syntax).
const (
	dateFormat     = "Y-m-d"
	datetimeFormat = `Y-m-d\TH:i`
)

// The fixed and default patterns of the text-like types (Color, Tel, Mobile, Icon), and their limits.
const (
	colorPattern      = `^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`
	colorAlphaPattern = `^#(?:[0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`
	telPattern        = `^(?:\+886[- ]?|\(?0)[0-9]{1,3}\)?[- ]?[0-9]{2,4}[- ]?[0-9]{3,4}(?:(?:#| ?ext\.? ?| ?分機 ?| ?轉 ?)[0-9]{1,6})?$`
	mobilePattern     = `^09[0-9]{8}$`
	iconPatternSrc    = `^[a-z0-9]+(?:-[a-z0-9]+)*$`
	timePattern       = `^(?:[01][0-9]|2[0-3]):[0-5][0-9](?::[0-5][0-9])?$`

	maxSwatches    = 24
	maxIcons       = 200
	maxIconLength  = 64
	maxSuggestions = 500
)

var iconPattern = regexp.MustCompile(iconPatternSrc)

// builtinPatterns are the compiled default patterns, by source.
var builtinPatterns = func() map[string]*regexp.Regexp {
	m := map[string]*regexp.Regexp{}
	for _, p := range []string{colorPattern, colorAlphaPattern, telPattern, mobilePattern, iconPatternSrc, timePattern} {
		m[p] = regexp.MustCompile(p)
	}
	return m
}()

// compiled is the regexp of src, the field's own pattern, a range's bound pattern or one of the
// built-in ones. A built-in pattern missing from builtinPatterns is a bug in this package, and
// panics.
func (fld *Field) compiled(src string) *regexp.Regexp {
	if fld.pattern != nil && src == fld.patternSrc {
		return fld.pattern
	}
	if fld.typ == "range" && src == fld.boundPattern() {
		re, ok := boundPatterns.Load(src)
		if !ok {
			re, _ = boundPatterns.LoadOrStore(src, regexp.MustCompile(src))
		}
		return re.(*regexp.Regexp)
	}
	re, ok := builtinPatterns[src]
	if !ok {
		panic("brume: the built-in pattern " + src + " of a " + fld.typ + " field is not compiled (add it to builtinPatterns)")
	}
	return re
}

// impliedRules are the rules a field's type and settings imply, in Laravel's order: the type's
// rules, required, the sizes (minLength, maxLength, min, max, maxFiles), then regex, then the
// rules some types add after (Field::impliedRules, Decimal::impliedRules, Upload::impliedRules,
// Icon, Ip, Time, Slider, Timezone, Range, TimeRange, Markdown and Map::impliedRules).
func (fld *Field) impliedRules() []ruleSpec {
	var rules []ruleSpec
	add := func(name string, params ...string) { rules = append(rules, ruleSpec{name, params}) }
	if fld.typ == "repeater" {
		// Repeater::impliedRules: required, the row counts, then array and list (unlike keyValue
		// and list, the counts come first).
		if fld.schema.has("required") {
			add("required")
		}
		for _, k := range []string{"min", "max"} {
			if n, ok := fld.schema.get(k); ok {
				add(k, strconv.Itoa(n.(int)))
			}
		}
		add("array")
		add("list")
		return rules
	}
	if fld.isStructural() {
		// KeyValue and ListField::impliedRules: required first; counts, keys, values and items
		// are checked after validation (structuralErrors).
		if fld.schema.has("required") {
			add("required")
		}
		add("array")
		add("list")
		return rules
	}
	switch fld.typ {
	case "email":
		add("email")
	case "url":
		add("url", "http", "https")
	case "number":
		add("integer")
	case "decimal", "currency", "rate":
		add("string")
		add("numeric")
	case "slider":
		fld.assertSliderBounds()
		add("numeric")
	case "select", "radio":
		add("string")
		if fld.remote == nil { // a remote choice is checked against its source when saved
			add("in", fld.optionValues()...)
		}
	case "multipleSelect", "checkbox", "tags":
		add("array")
		add("list")
	case "upload":
		if fld.multiple() {
			add("array")
			add("list")
		}
	case "date":
		add("date_format", dateFormat)
	case "datetime":
		add("date_format", datetimeFormat)
	case "dateRange", "datetimeRange", "range", "timeRange":
		add("array", "start", "end")
	case "markdown", "richText":
		add("string")
	case "switch":
		add("boolean")
	}
	if fld.schema.has("required") {
		add("required")
	}
	list := slices.Contains([]string{"tags", "checkbox", "multipleSelect"}, fld.typ)
	if fld.minLength != nil && !list {
		add("min", strconv.Itoa(*fld.minLength))
	}
	if fld.maxLength != nil && !list {
		add("max", strconv.Itoa(*fld.maxLength))
	}
	if fld.min != nil {
		add("min", phpval.Float(*fld.min))
	}
	if fld.max != nil {
		add("max", phpval.Float(*fld.max))
	}
	if fld.maxItems != nil {
		add("max", strconv.Itoa(*fld.maxItems))
	}
	if fld.maxFiles != nil {
		add("max", strconv.Itoa(*fld.maxFiles))
	}
	if p := fld.validationPattern(); p != "" {
		add("regex", p)
	}
	if fld.patternSrc != "" && fld.decimalTyped() {
		add("regex", fld.strictPattern())
	}
	if fld.typ == "upload" && !fld.multiple() {
		add("array")
	}
	switch fld.typ {
	case "icon":
		add("string")
		add("max", strconv.Itoa(maxIconLength))
		if icons, ok := fld.schema.get("icons"); ok {
			add("in", icons.([]string)...)
		}
	case "ip":
		key := "ip"
		if v, ok := fld.schema.get("version"); ok {
			key += "v" + strconv.Itoa(v.(int))
		}
		add("ip", key)
	case "time":
		add("string")
	case "slider":
		add("sliderStep")
	case "markdown":
		if fld.maxLength == nil {
			add("max", strconv.Itoa(markdownMaxLength))
		}
	case "range", "timeRange":
		if fld.schema.has("required") {
			add("boundsBlank")
		}
	case "map":
		if fld.schema.has("required") {
			add("mapBlank")
		}
	}
	if fld.variant == "timezone" {
		add("timezone", "all")
	}
	return rules
}

// decimalTyped reports whether the field's value is a decimal string (decimal, currency, rate).
func (fld *Field) decimalTyped() bool {
	return fld.typ == "decimal" || fld.typ == "currency" || fld.typ == "rate"
}

// optionValues are the declared choices' values.
func (fld *Field) optionValues() []string {
	opts, _ := fld.schema.get("options")
	list, _ := opts.([]any)
	out := make([]string, 0, len(list))
	for _, o := range list {
		v, _ := o.(*obj).get("value")
		out = append(out, v.(string))
	}
	return out
}

// validationPattern is the field's own pattern, else its type's: a decimal's strict one, or the
// fixed or default pattern of a colour, tel, mobile, icon or time field.
func (fld *Field) validationPattern() string {
	if fld.patternSrc != "" {
		return fld.patternSrc
	}
	switch fld.typ {
	case "decimal", "currency", "rate":
		return fld.strictPattern()
	case "time":
		return timePattern
	case "color":
		if fld.schema.has("alpha") {
			return colorAlphaPattern
		}
		return colorPattern
	case "tel":
		return telPattern
	case "mobile":
		return mobilePattern
	case "icon":
		return iconPatternSrc
	}
	return ""
}

// boundPatterns are the compiled bound patterns of range fields, by source.
var boundPatterns sync.Map

// boundPattern is the pattern a range bound must match (Range::boundPattern): an optionally
// negative decimal with at most `decimals` fraction digits. Unlike a decimal's, it takes no "+"
// and no trailing ".".
func (fld *Field) boundPattern() string {
	d, _ := fld.schema.get("decimals")
	if d.(int) == 0 {
		return `^-?[0-9]+$`
	}
	return `^-?[0-9]+(?:\.[0-9]{1,` + strconv.Itoa(d.(int)) + `})?$`
}

// strictPattern is the pattern a decimal value must match (Decimal::strictPattern).
func (fld *Field) strictPattern() string {
	d, _ := fld.schema.get("decimals")
	return `^[+-]?[0-9]+(?:\.[0-9]{0,` + strconv.Itoa(d.(int)) + `})?$(?![\s\S])`
}

// sizeKind picks the min/max message variant: numeric, array or string.
func sizeKind(rules []ruleSpec) string {
	kind := "string"
	for _, r := range rules {
		switch r.name {
		case "integer", "numeric":
			return "numeric"
		case "array":
			kind = "array"
		}
	}
	return kind
}

// message is the text for rule failing on this field: the field's Messages entry or the catalog's
// validation line, with :attribute (the label) and the rule's parameters filled in.
func (fld *Field) message(locale, rule, kind string, params map[string]string) string {
	label := fld.label
	if fld.typ == "captcha" {
		label = fld.captchaLabel(locale)
	}
	args := map[string]string{"attribute": label}
	for k, v := range params {
		args[k] = v
	}
	if m, ok := fld.messages[rule]; ok {
		return fillIn(m, args)
	}
	key := "validation." + rule
	if rule == "min" || rule == "max" {
		key += "." + kind
	}
	return i18n.T(locale, key, args)
}

// fillIn replaces :name placeholders, longer names first (as the catalog does).
func fillIn(s string, args map[string]string) string {
	names := make([]string, 0, len(args))
	for k := range args {
		names = append(names, k)
	}
	slices.SortFunc(names, func(a, b string) int { return len(b) - len(a) })
	for _, k := range names {
		s = strings.ReplaceAll(s, ":"+k, args[k])
	}
	return s
}

// clientRules are the rules the browser checks, with their messages (ClientRules::for).
func (fld *Field) clientRules(locale string) []any {
	rules := fld.impliedRules()
	kind := sizeKind(rules)
	array := kind == "array" || slices.Contains([]string{"multipleSelect", "checkbox", "tags", "upload"}, fld.typ)
	var out []any
	for _, r := range rules {
		switch r.name {
		case "min", "max":
			if array && !(fld.typ == "upload" && fld.multiple() && r.name == "max") {
				continue
			}
			msg := fld.message(locale, r.name, kind, map[string]string{r.name: r.params[0]})
			switch {
			case array:
				n, _ := strconv.Atoi(r.params[0])
				out = append(out, newObj().set("rule", "maxFiles").set("value", n).set("message", msg))
			case kind == "numeric":
				f, _ := strconv.ParseFloat(r.params[0], 64)
				out = append(out, newObj().set("rule", r.name).set("value", jsonNumber(f)).set("message", msg))
			default:
				n, _ := strconv.Atoi(r.params[0])
				out = append(out, newObj().set("rule", r.name+"Length").set("value", n).set("message", msg))
			}
		case "regex":
			out = append(out, newObj().set("rule", "pattern").set("pattern", r.params[0]).set("message", fld.message(locale, "regex", kind, nil)))
		case "required", "email", "url", "integer", "numeric":
			out = append(out, newObj().set("rule", r.name).set("message", fld.message(locale, r.name, kind, nil)))
		}
	}
	return out
}

// schemaFor is the protocol's FieldDef for rec (nil on create), in Laravel's key order:
// remote, defaultValue, rules, type, name, label, the settings in call order, readOnly, then an
// autocomplete's options (Field::toSchema, Autocomplete::toSchema). r.optionsURL is the form's
// options endpoint, which a remote field needs; a map reads r.mapSettings and r.geocodeURL.
func (fld *Field) schemaFor(r render) (*obj, error) {
	locale, rec, edit, optionsURL := r.locale, r.rec, r.edit, r.optionsURL
	if fld.typ == "color" && !fld.schema.has("alpha") {
		// Checked here, as Color::toSchema does, so Swatches and Alpha may come in either order.
		sw, _ := fld.schema.get("swatches")
		list, _ := sw.([]string)
		for _, s := range list {
			if len(s) == 9 {
				panic("brume: Alpha swatches need alpha() on the colour field.")
			}
		}
	}
	if fld.typ == "slider" {
		fld.assertSliderBounds()
	}
	o := newObj()
	if fld.selection != nil && len(fld.selection.root().fields) > 0 {
		// RelationPicker::schemaFor: before every other key, only with Extra fields.
		o.set("hydrateAuthority", true)
	}
	if fld.typ == "captcha" {
		// Captcha::toSchema: src before every other key.
		o.set("src", fld.captchaSrc(r.captchaURL))
	}
	if fld.remote != nil {
		remote, err := fld.remoteSchema(optionsURL, r.prefix+fld.path())
		if err != nil {
			return nil, err
		}
		o.set("remote", remote)
	}
	// A repeater or relation picker never has a defaultValue (Field::toSchema).
	var def any
	if fld.rows == nil && fld.typ != "relation" {
		v, err := fld.valueFor(nil)
		if err != nil {
			return nil, err
		}
		def = v
	}
	if bounds, ok := def.(map[string]any); ok && fld.isPair() {
		def = newObj().set("start", bounds["start"]).set("end", bounds["end"])
	}
	if def != nil {
		o.set("defaultValue", def)
	}
	if fld.isEditable(rec) {
		if rules := fld.clientRules(locale); len(rules) > 0 {
			o.set("rules", rules)
		}
	}
	label := fld.label
	if fld.typ == "captcha" {
		label = fld.captchaLabel(locale)
	}
	o.set("type", fld.typ).set("name", fld.name).set("label", label)
	showWhen := fld.effectiveShowWhen()
	for _, k := range fld.schema.keys {
		v := fld.schema.vals[k]
		// The effective showWhen replaces the declared one in place; ShowWhen(All()) alone is sent
		// as declared (ruling G4-R8).
		if k == "showWhen" && showWhen != nil {
			v = *showWhen
		}
		if k == "options" && fld.monthLabels {
			v = monthOptions(locale)
		}
		o.set(k, v)
	}
	// A field in a when() branch without a showWhen of its own: after every other setting.
	if showWhen != nil && !o.has("showWhen") {
		o.set("showWhen", *showWhen)
	}
	if fld.isReadOnly(rec) {
		o.set("readOnly", true)
	}
	if o.has("treeUrl") {
		o.set("options", []treeOption{})
	} else if fld.tree != nil {
		// Tree::toSchema: the options after every other key.
		opts, err := fld.treeOptions()
		if err != nil {
			return nil, err
		}
		o.set("options", opts)
	}
	if fld.rows != nil {
		// Repeater::schemaFor: the row nodes last.
		nodes, err := fld.rowNodesSchema(r)
		if err != nil {
			return nil, err
		}
		o.set("nodes", nodes)
	}
	if fld.selection != nil {
		// RelationPicker::schemaFor: the Extra fields last, judged as for a new record.
		er := r
		er.rec, er.edit = nil, false
		er.prefix += fld.path() + "."
		if fld.pickerMultiple() {
			er.prefix += "*."
		}
		nodes, err := nodesSchema(fld.selection.nodes, er)
		if err != nil {
			return nil, err
		}
		o.set("fields", nodes)
	}
	if fld.typ == "map" {
		// Map::toSchema: the map keys after readOnly, those Zoom and Center set kept in place.
		if err := fld.mapSchema(o, r); err != nil {
			return nil, err
		}
	}
	if images := fld.imagesSchema(); images != nil {
		// RichText and Markdown::toSchema: after readOnly, only while images are on.
		o.set("images", images)
	}
	if fld.extra != nil {
		// Upload::toSchema: after readOnly, each child as its own FieldDef for the same record.
		children := []any{}
		for _, c := range fld.extra.root().fields {
			def, err := c.schemaFor(r)
			if err != nil {
				return nil, err
			}
			children = append(children, def)
		}
		o.set("extra", children)
	}
	if fld.suggestions != nil {
		o.set("options", fld.suggestions)
	}
	if fld.typ == "password" && edit && !o.has("help") {
		o.set("help", i18n.T(locale, "form.password_keep", nil))
	}
	return o, nil
}

// obj is a JSON object that keeps its keys in insertion order; setting a key again keeps its place.
type obj struct {
	keys []string
	vals map[string]any
}

func newObj() *obj { return &obj{vals: map[string]any{}} }

func (o *obj) set(k string, v any) *obj {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
	return o
}

func (o *obj) get(k string) (any, bool) {
	v, ok := o.vals[k]
	return v, ok
}

// del removes k.
func (o *obj) del(k string) {
	if _, ok := o.vals[k]; ok {
		delete(o.vals, k)
		o.keys = slices.DeleteFunc(o.keys, func(x string) bool { return x == k })
	}
}

func (o *obj) has(k string) bool {
	_, ok := o.vals[k]
	return ok
}

// MarshalJSON writes the keys in insertion order.
func (o *obj) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, err := marshalRaw(k)
		if err != nil {
			return nil, err
		}
		buf.Write(kb)
		buf.WriteByte(':')
		vb, err := marshalRaw(o.vals[k])
		if err != nil {
			return nil, err
		}
		buf.Write(vb)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// marshalRaw is json.Marshal without HTML escaping: an encoder that escapes (json.Marshal) escapes
// what MarshalJSON returns anyway, and phpJSONEncode, which does not, keeps "<" as PHP does.
func marshalRaw(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// plain is v with every ordered object turned into a map[string]any (key order is lost).
func plain(v any) any {
	switch x := v.(type) {
	case *obj:
		m := make(map[string]any, len(x.keys))
		for _, k := range x.keys {
			m[k] = plain(x.vals[k])
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = plain(item)
		}
		return out
	}
	return v
}
