package form

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/source"
)

// Rule is a server-side validation rule: it returns "" when v passes, else the message.
// attribute is the field's label. Rules run after the field's own rules and never reach the client.
type Rule func(locale, attribute string, v any) string

// Option is one choice of a select, radio, checkbox or tags field. Depth (select and
// multipleSelect only) indents a choice under the one before it, for trees.
type Option struct {
	Value string
	Label string
	Depth *int
}

// Field is one declared form field. The constructors on Form make them; the methods configure them
// and return the field, so calls chain.
type Field struct {
	form   *Form
	typ    string
	name   string
	prefix string // the embeds path it sits in, with a final ".", "" outside embeds (inContainer)
	label  string
	schema *obj // the type's settings, then the calls' keys, in call order

	def          any
	readOnly     bool
	readOnlyWhen func(source.Record) bool
	rules        []Rule
	messages     map[string]string
	uniqueSource source.DataSource
	unique       bool
	pattern      *regexp.Regexp
	patternSrc   string
	column       string
	value        func(source.Record) any
	showWhen     *Condition
	enableWhen   *Condition
	idField      bool

	scope          *Form     // the scope the field was declared in (a when() branch runs there)
	cascades       []cascade // the when() branches the field sits in, outermost first
	cascadeChecked []any     // the when() operands, checked again against the options by check

	minLength, maxLength *int
	min, max             *float64
	maxItems, maxFiles   *int

	variant        string // "month" or "timezone": a select with a fixed choice list
	monthLabels    bool   // a Month whose options are still the months, labelled per locale
	minSet, maxSet bool   // a slider bound declared with Min or Max

	startColumn, endColumn string       // the two-bound types (isPair); a map's lat and lng columns
	mapProvider            string       // map: Provider, "" for Config.Map.Provider
	mapNoSearch            bool         // map: WithoutSearch
	directory              string       // upload
	extra                  *Form        // upload: the form of each file's extra (Extra), nil without one
	rows                   *Form        // repeater: the row form (rowForm)
	tree                   *treeSpec    // tree: the node source and its options
	images                 editorImages // markdown, richText
	captchaConfig          string       // captcha: CaptchaConfig, "default" by default
	hash                   func(string) (string, error)

	staticListbox bool                 // Options was called explicitly, even with an empty list
	remote        *source.OptionSource // select, multipleSelect, tags, autocomplete, relation

	// relation picker (and the relation repeater's store and order): see picker.go.
	selection     *Form             // the row form of each selection's extras (Extra)
	relKind       relationKind      // how the selections are stored; relJSON without a builder
	store         source.ChildStore // Pivot, Direct (and HasMany)
	relatedSource source.DataSource
	belongsTo     string       // BelongsTo: the root column holding the selected id
	order         string       // OrderColumn
	suggestions   []string     // autocomplete's static suggestions; nil when none are declared
	dependsOn     []dependency // by name
}

// dependency is one entry of a remote field's dependsOn: the name its value is sent under and
// the field it reads.
type dependency struct {
	name string
	path Path
}

func newField(typ, name, label string) *Field {
	assertPath(name)
	if label == "" {
		label = headline(name)
	}
	return &Field{typ: typ, name: name, label: label, schema: newObj()}
}

// assertPath panics unless path is dotted safe segments (Field::assertPath).
func assertPath(path string) {
	for _, seg := range strings.Split(path, ".") {
		if !(nameSegment(seg) || isDigits(seg)) || slices.Contains([]string{"__proto__", "prototype", "constructor", "_brume"}, seg) {
			panic("brume: Unsafe form path: " + path)
		}
	}
}

// headline is Laravel's Str::headline: "first_name" and "firstName" give "First Name".
func headline(s string) string {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, string(cur))
			cur = nil
		}
	}
	runes := []rune(s)
	for i, r := range runes {
		switch {
		case r == '_' || r == '-' || r == '.' || unicode.IsSpace(r):
			flush()
			continue
		case unicode.IsUpper(r) && i > 0 && (unicode.IsLower(runes[i-1]) || unicode.IsDigit(runes[i-1])):
			flush()
		}
		cur = append(cur, r)
	}
	flush()
	for i, w := range words {
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

// path is where the field's value sits in the submitted values.
func (fld *Field) path() string { return fld.prefix + fld.name }

// columnName is the record attribute the field reads and writes.
func (fld *Field) columnName() string {
	if fld.column != "" {
		return fld.column
	}
	return fld.path()
}

// only panics unless the field is one of types.
func (fld *Field) only(method string, types ...string) {
	if !slices.Contains(types, fld.typ) {
		panic(fmt.Sprintf("brume: %s does not apply to a %s field (%s)", method, fld.typ, fld.name))
	}
}

// Label replaces the label (the field name as a headline by default).
func (fld *Field) Label(label string) *Field { fld.label = label; return fld }

// Help adds a hint under the input.
func (fld *Field) Help(text string) *Field { fld.schema.set("help", text); return fld }

// Placeholder sets the empty input's text.
func (fld *Field) Placeholder(text string) *Field { fld.schema.set("placeholder", text); return fld }

// Default is the value a new record starts with (and the field's defaultValue).
func (fld *Field) Default(v any) *Field { fld.def = v; return fld }

// Required refuses a blank value.
func (fld *Field) Required() *Field {
	fld.refuseOnCaptcha("A captcha is always required.")
	fld.schema.set("required", true)
	return fld
}

// ReadOnly shows the value but never takes it.
func (fld *Field) ReadOnly() *Field {
	fld.refuseOnCaptcha("A captcha cannot be read-only.")
	fld.readOnly = true
	return fld
}

// ReadOnlyWhen makes the field read-only for the records fn accepts (nil on create).
func (fld *Field) ReadOnlyWhen(fn func(source.Record) bool) *Field {
	fld.refuseOnCaptcha("A captcha cannot be read-only.")
	fld.readOnlyWhen = fn
	return fld
}

// Disabled greys the input out; its value is never taken.
func (fld *Field) Disabled() *Field {
	fld.refuseOnCaptcha("A captcha cannot be disabled.")
	fld.schema.set("disabled", true)
	return fld
}

// Span is "auto" or "full" (the field takes the whole row).
func (fld *Field) Span(span string) *Field {
	if span != "auto" && span != "full" {
		panic("brume: Span must be auto or full.")
	}
	fld.schema.set("span", span)
	return fld
}

// Width is the field's share of a row, 1 to 12.
func (fld *Field) Width(width int) *Field {
	if width < 1 || width > 12 {
		panic("brume: Width must be between 1 and 12.")
	}
	fld.schema.set("width", width)
	return fld
}

// MinLength refuses a shorter text.
func (fld *Field) MinLength(n int) *Field {
	switch {
	case fld.typ == "markdown":
		panic("brume: A markdown field has no minimum length; only maxLength() is supported.")
	case fld.typ == "keyValue":
		panic("brume: A keyValue has no minimum length.")
	case fld.typ == "list":
		panic("brume: A list has no minimum item length.")
	case fld.typ == "tree":
		panic("brume: A tree has no minimum length.")
	case fld.isListbox():
		panic("brume: A listbox has no minimum length.")
	}
	if n < 0 {
		panic("brume: Min length must be non-negative.")
	}
	fld.minLength = &n
	if fld.typ == "autocomplete" { // the only type whose v0 schema has the key
		fld.schema.set("minLength", n)
	}
	return fld
}

// MaxLength refuses a longer text; on tags, a longer tag; on a list, a longer item (255 by
// default).
func (fld *Field) MaxLength(n int) *Field {
	switch {
	case fld.typ == "keyValue":
		panic("brume: A keyValue has no maximum length.")
	case fld.typ == "tree":
		panic("brume: A tree has no maximum length.")
	case fld.isListbox():
		panic("brume: A listbox has no maximum length.")
	case fld.typ == "list":
		// Checked with the list's other limits after validation, not by a rule.
		if n < 1 {
			panic("brume: Max length must be positive.")
		}
		fld.schema.set("maxLength", n)
		return fld
	case fld.typ == "markdown" && (n < 1 || n > markdownMaxLength):
		panic("brume: Markdown max length must be between 1 and 65535.")
	}
	if n < 0 {
		panic("brume: Max length must be non-negative.")
	}
	fld.maxLength = &n
	// The v0 schema has the key only on these types; elsewhere only the rule is sent.
	if slices.Contains([]string{"text", "textarea", "tags", "autocomplete", "markdown"}, fld.typ) {
		fld.schema.set("maxLength", n)
	}
	return fld
}

// Min refuses a smaller number (number, decimal, currency, rate, slider). A slider's bounds,
// once both are declared, must have min below max. On a repeater it is the fewest rows (a whole
// number, 0 or more).
func (fld *Field) Min(n float64) *Field {
	if fld.typ == "repeater" {
		fld.rowCount("min", n, "Minimum must be nonnegative.")
		return fld
	}
	fld.only("Min", "number", "decimal", "currency", "rate", "slider")
	fld.min = &n
	fld.schema.set("min", jsonNumber(n))
	if fld.typ == "slider" {
		fld.minSet = true
		if fld.maxSet {
			fld.assertSliderBounds()
		}
	}
	return fld
}

// Max refuses a larger number (number, decimal, currency, rate, slider). A slider's bounds, once
// both are declared, must have min below max. On a repeater it is the most rows (a whole number,
// 0 or more; no upper cap).
func (fld *Field) Max(n float64) *Field {
	if fld.typ == "repeater" {
		fld.rowCount("max", n, "Maximum must be nonnegative.")
		return fld
	}
	fld.only("Max", "number", "decimal", "currency", "rate", "slider")
	fld.max = &n
	fld.schema.set("max", jsonNumber(n))
	if fld.typ == "slider" {
		fld.maxSet = true
		if fld.minSet {
			fld.assertSliderBounds()
		}
	}
	return fld
}

// assertSliderBounds panics unless a slider's min is below its max (Slider::assertBounds).
func (fld *Field) assertSliderBounds() {
	if *fld.min >= *fld.max {
		panic("brume: A slider needs min below max.")
	}
}

// Step is the input's increment (number, decimal, currency, slider). It is not checked on save,
// except on a slider, whose value must be on the grid min + k×step.
func (fld *Field) Step(n float64) *Field {
	fld.only("Step", "number", "decimal", "currency", "slider")
	if !(n > 0) {
		panic("brume: Step must be positive.")
	}
	fld.schema.set("step", jsonNumber(n))
	return fld
}

// Decimals is the number of fraction digits (decimal: 2, currency, rate and range: 0 by default).
func (fld *Field) Decimals(n int) *Field {
	fld.only("Decimals", "decimal", "currency", "rate", "range")
	if n < 0 {
		panic("brume: Decimals must be non-negative.")
	}
	if fld.typ == "range" && n > maxRangeDecimals {
		panic(fmt.Sprintf("brume: A range takes at most %d decimals (%s).", maxRangeDecimals, fld.name))
	}
	fld.schema.set("decimals", n)
	if fld.typ == "range" {
		// Compiled now, so a request never compiles it.
		src := fld.boundPattern()
		boundPatterns.LoadOrStore(src, regexp.MustCompile(src))
	}
	return fld
}

// maxRangeDecimals is the most a range's bound pattern can count: RE2 refuses a repeat above 1000.
const maxRangeDecimals = 1000

// Symbol is a currency's symbol (NT$ by default).
func (fld *Field) Symbol(s string) *Field {
	fld.only("Symbol", "currency")
	fld.schema.set("symbol", s)
	return fld
}

// Options sets the choices of a select, multiple select, radio, checkbox or tags field (tags:
// suggestions only).
func (fld *Field) Options(options ...Option) *Field {
	fld.only("Options", "select", "multipleSelect", "radio", "checkbox", "tags")
	if fld.remote != nil {
		panic("brume: Remote options cannot be combined with static options (" + fld.name + ").")
	}
	list := make([]any, len(options))
	for i, o := range options {
		item := newObj().set("value", o.Value).set("label", o.Label)
		if o.Depth != nil && (fld.typ == "select" || fld.typ == "multipleSelect") {
			item.set("depth", max(0, *o.Depth))
		}
		list[i] = item
	}
	fld.staticListbox = fld.isListbox()
	fld.monthLabels = false
	fld.schema.set("options", list)
	return fld
}

// Clearable gives a single select a clear button.
func (fld *Field) Clearable() *Field {
	if fld.typ != "select" {
		panic("brume: Only a single select can be clearable.")
	}
	fld.schema.set("clearable", true)
	return fld
}

// Searchable gives a single select a search box over its options.
func (fld *Field) Searchable() *Field {
	if fld.typ != "select" {
		panic("brume: Only a single select can be searchable.")
	}
	fld.schema.set("searchable", true)
	return fld
}

// MaxItems limits how many tags may be entered, or how many items a list holds (0 to 500).
func (fld *Field) MaxItems(n int) *Field {
	fld.only("MaxItems", "tags", "list")
	if fld.typ == "list" {
		// Checked with the list's other limits after validation, not by a rule.
		if n < 0 || n > listMaxItems {
			panic("brume: Max items must be between 0 and 500.")
		}
		fld.schema.set("max", n)
		return fld
	}
	if n < 1 {
		panic("brume: Max tags must be positive.")
	}
	fld.maxItems = &n
	fld.schema.set("max", n)
	return fld
}

// MinItems is the fewest items a list may hold; an empty list is refused too, a missing one is
// not (use Required).
func (fld *Field) MinItems(n int) *Field {
	fld.only("MinItems", "list")
	if n < 0 {
		panic("brume: Minimum must be nonnegative.")
	}
	fld.schema.set("min", n)
	return fld
}

// MaxSelections limits how many choices a listbox takes.
func (fld *Field) MaxSelections(n int) *Field {
	if !fld.isListbox() {
		fld.only("MaxSelections")
	}
	if n < 1 {
		panic("brume: Max selections must be positive.")
	}
	fld.maxItems = &n
	fld.schema.set("max", n)
	return fld
}

// KeyLabel is the heading of a key-value field's keys.
func (fld *Field) KeyLabel(label string) *Field {
	fld.only("KeyLabel", "keyValue")
	fld.schema.set("keyLabel", label)
	return fld
}

// ValueLabel is the heading of a key-value field's values.
func (fld *Field) ValueLabel(label string) *Field {
	fld.only("ValueLabel", "keyValue")
	fld.schema.set("valueLabel", label)
	return fld
}

// MaxPairs limits how many pairs a key-value field holds, 1 to 200.
func (fld *Field) MaxPairs(n int) *Field {
	fld.only("MaxPairs", "keyValue")
	if n < 1 || n > keyValueMaxPairs {
		panic("brume: Max pairs must be between 1 and 200.")
	}
	fld.schema.set("max", n)
	return fld
}

// Rules adds server-side rules, run after the field's own (and before Unique). As Laravel's
// closure rules they skip an absent, nil or blank value: use Required for that.
func (fld *Field) Rules(rules ...Rule) *Field { fld.rules = append(fld.rules, rules...); return fld }

// Messages replaces rule messages, keyed by rule ("required", "max", "regex"…). :attribute and the
// rule's parameters (:min, :max) are filled in.
func (fld *Field) Messages(messages map[string]string) *Field {
	if fld.messages == nil {
		fld.messages = map[string]string{}
	}
	for k, v := range messages {
		fld.messages[k] = v
	}
	return fld
}

// UniqueIn checks a supplied source, plus other submitted rows of the same
// declaration (even under different parents). Scope the source explicitly.
// For concurrent writers, enforce the same constraint in the database.
func (fld *Field) UniqueIn(src source.DataSource) *Field {
	if src == nil {
		panic("brume: UniqueIn needs a source")
	}
	fld.uniqueSource = src
	return fld.Unique()
}

// Unique refuses a value another record of the form's source already has.
func (fld *Field) Unique() *Field { fld.unique = true; return fld }

// Pattern refuses a value the regular expression does not match. It is sent to the browser as
// is, so write it in the common subset of Go and JavaScript syntax. message replaces the default
// text when not empty.
func (fld *Field) Pattern(re, message string) *Field {
	switch fld.typ {
	case "markdown":
		panic("brume: A markdown field cannot declare a pattern.")
	case "color":
		panic("brume: A colour field has a fixed format; use alpha() to allow transparency.")
	case "icon":
		panic("brume: An icon field has a fixed name format; use icons() to restrict the choice.")
	case "time":
		panic("brume: A time field has a fixed format.")
	}
	fld.pattern = regexp.MustCompile(re)
	fld.patternSrc = re
	if message != "" {
		fld.Messages(map[string]string{"regex": message})
	}
	return fld
}

// Column reads and writes a record attribute other than the field's name.
func (fld *Field) Column(name string) *Field {
	assertPath(name)
	fld.column = name
	return fld
}

// Value computes the shown value from the edited record instead of reading the column. For a
// two-bound field (DateRange, Range, TimeRange…) it returns map[string]any{"start": …, "end": …}.
func (fld *Field) Value(fn func(source.Record) any) *Field { fld.value = fn; return fld }

// ShowWhen shows the field (and takes its value) only while c holds.
func (fld *Field) ShowWhen(c Condition) *Field {
	fld.refuseOnCaptcha("A captcha is always shown.")
	fld.showWhen = &c
	fld.schema.set("showWhen", c)
	return fld
}

// EnableWhen keeps the field editable only while c holds. While c does not hold the field is
// disabled: its submitted value is ignored, it is not validated and its stored value is kept. The
// condition is sent as declared, never combined with a section or when() branch.
func (fld *Field) EnableWhen(c Condition) *Field {
	fld.refuseOnCaptcha("A captcha is always enabled.")
	fld.enableWhen = &c
	fld.schema.set("enableWhen", c)
	return fld
}

// ExcludeSelectedIn refuses a choice that one of the fields at paths has chosen too (a
// "distinct" failure on this field). It is not a condition: the fields stay active either way.
// Choice fields only (select, multipleSelect, tags, radio, checkbox).
func (fld *Field) ExcludeSelectedIn(paths ...string) *Field {
	if fld.isListbox() {
		panic("brume: A listbox cannot declare ExcludeSelectedIn.")
	}
	if !slices.Contains([]string{"select", "multipleSelect", "tags", "radio", "checkbox"}, fld.typ) {
		panic("brume: Exclusions require a choice field.")
	}
	list := make([]Path, len(paths))
	for i, p := range paths {
		list[i] = Root(p)
	}
	fld.schema.set("excludeSelectedIn", list)
	return fld
}

// exclusions are the paths ExcludeSelectedIn names.
func (fld *Field) exclusions() []Path {
	v, _ := fld.schema.get("excludeSelectedIn")
	list, _ := v.([]Path)
	return list
}

// Hash stores a password as fn(value). A password field needs it.
func (fld *Field) Hash(fn func(string) (string, error)) *Field {
	fld.only("Hash", "password")
	fld.hash = fn
	return fld
}

// Accept lists the accepted file types (MIME types as sniffed from the content). On a markdown or
// rich text field it lists the image types uploaded: some of image/jpeg, image/png, image/gif and
// image/webp (all four by default), lowercased and trimmed, never none and never SVG.
func (fld *Field) Accept(mimes ...string) *Field {
	fld.only("Accept", "upload", "markdown", "richText")
	if fld.isEditor() {
		fld.editorAccept(mimes)
		return fld
	}
	fld.schema.set("accept", append([]string{}, mimes...))
	return fld
}

// MaxSize is the largest accepted file, in kilobytes (10240 by default): an upload's files or an
// editor's images.
func (fld *Field) MaxSize(kb int) *Field {
	fld.only("MaxSize", "upload", "markdown", "richText")
	if kb < 1 {
		panic("brume: Max upload size must be positive.")
	}
	if fld.isEditor() {
		fld.images.maxBytes = int64(kb) * 1024
		return fld
	}
	fld.schema.set("maxSize", kb*1024)
	return fld
}

// MaxFiles limits how many files a multiple upload takes.
func (fld *Field) MaxFiles(n int) *Field {
	fld.only("MaxFiles", "upload")
	if n < 1 {
		panic("brume: Max files must be positive.")
	}
	fld.maxFiles = &n
	fld.schema.set("maxFiles", n)
	return fld
}

// Sortable lets the user reorder a multiple upload's files or a list's items (on by default for a
// list); Sortable(false) sends "sortable":false.
func (fld *Field) Sortable(on bool) *Field {
	fld.only("Sortable", "upload", "list")
	fld.schema.set("sortable", on)
	return fld
}

// Extra gives each file of an image or file field (single or multiple) a small form of its own,
// declared by fields on a fresh Form: a caption or a link per image, say. The children must be
// flat plain fields, as an action form's (no layout, upload, keyValue, list, listbox, remote
// options, ExcludeSelectedIn or dotted name); anything else panics.
//
// Each file's value is then {path, url, extra}, extra an object of every child's value. A
// submitted extra is validated when the record is saved, its errors under
// "<field>.<i>.extra.<child>" ("<field>.extra.<child>" for a single file), and stored with the
// file: the column holds a JSON array of {path, extra} objects (a JSON object for a single file).
// A kept file keeps the stored values of its declared children; only the editable children sent
// replace them. Keys no child declares are dropped, whether stored or sent.
//
// On a relation picker, Extra declares fields edited per selection instead (see RelationPicker).
func (fld *Field) Extra(fields func(f *Form)) *Field {
	fld.only("Extra", "upload", "relation")
	if fields == nil {
		panic("brume: Extra needs a func")
	}
	if fld.typ == "relation" {
		return fld.pickerExtra(fields)
	}
	ef := New("")
	fields(ef)
	for _, n := range ef.nodes {
		if c, ok := n.(*Field); !ok || !c.isPlain() {
			panic("brume: Upload extras must be flat non-upload fields.")
		} else if strings.Contains(c.column, ".") || strings.Contains(c.startColumn, ".") || strings.Contains(c.endColumn, ".") {
			// storeExtra reads the value back from the column it wrote: a dotted one is an object
			// set, never read back, so the value would be lost.
			panic("brume: Upload extras store their values under their own names: no dotted Column (" + c.name + ").")
		}
	}
	// The children's values are stored with the file, so they get a Resource form's checks.
	ef.check(true)
	fld.extra = ef
	return fld
}

// isPlain reports whether the field may sit in a flat plain form (Form::plainFields): an action
// form, quick create or an upload's Extra.
func (fld *Field) isPlain() bool {
	return slices.Contains(plainTypes, fld.typ) && !fld.isListbox() && !strings.Contains(fld.name, ".") &&
		fld.remote == nil && !fld.schema.has("excludeSelectedIn") && fld.relation() != relRepeater
}

// Directory is where stored files go (brume/<form id> by default).
func (fld *Field) Directory(dir string) *Field {
	fld.only("Directory", "upload")
	fld.directory = dir
	return fld
}

// Alpha lets a colour have transparency ("#rgba", "#rrggbbaa"); Alpha(false) takes it back.
func (fld *Field) Alpha(on bool) *Field {
	fld.only("Alpha", "color")
	if on {
		fld.schema.set("alpha", true)
	} else {
		fld.schema.del("alpha")
	}
	return fld
}

// Swatches are the colours offered next to a colour picker, at most 24. Each is hex of 3, 4, 6 or
// 8 digits, the "#" optional, and is sent as "#rrggbb" or "#rrggbbaa" lowercase; one with
// transparency needs Alpha.
func (fld *Field) Swatches(hex ...string) *Field {
	fld.only("Swatches", "color")
	if len(hex) > maxSwatches {
		panic("brume: A colour field takes at most 24 swatches.")
	}
	list := make([]string, len(hex))
	for i, h := range hex {
		c, ok := colorCanonical(h, true, true)
		if !ok {
			panic("brume: Invalid colour swatch.")
		}
		list[i] = c
	}
	fld.schema.set("swatches", list)
	return fld
}

// Seconds lets a time or time range field show and take seconds; Seconds(false) takes it back.
// Either way "HH:mm" and "HH:mm:ss" are both accepted.
func (fld *Field) Seconds(on bool) *Field {
	fld.only("Seconds", "time", "timeRange")
	if on {
		fld.schema.set("seconds", true)
	} else {
		fld.schema.del("seconds")
	}
	return fld
}

// V4 takes IPv4 addresses only.
func (fld *Field) V4() *Field {
	fld.only("V4", "ip")
	fld.schema.set("version", 4)
	return fld
}

// V6 takes IPv6 addresses only.
func (fld *Field) V6() *Field {
	fld.only("V6", "ip")
	fld.schema.set("version", 6)
	return fld
}

// Icons restricts an icon field to these names (at most 200), for the picker and on save.
func (fld *Field) Icons(names ...string) *Field {
	fld.only("Icons", "icon")
	if len(names) > maxIcons {
		panic("brume: An icon field takes at most 200 icons.")
	}
	for _, n := range names {
		if len(n) > maxIconLength || !iconPattern.MatchString(n) {
			panic("brume: Icon names are kebab-case lucide names of at most 64 characters.")
		}
	}
	fld.schema.set("icons", append([]string{}, names...))
	return fld
}

// Suggestions are an autocomplete's static suggestions, at most 500 (Laravel's options()). They
// never restrict the value.
func (fld *Field) Suggestions(s ...string) *Field {
	fld.only("Suggestions", "autocomplete")
	if fld.remote != nil {
		panic("brume: Remote suggestions cannot also declare static ones.")
	}
	if len(s) > maxSuggestions {
		panic("brume: Autocomplete takes at most 500 string suggestions.")
	}
	fld.suggestions = append([]string{}, s...)
	return fld
}

// jsonNumber keeps whole numbers integers in JSON and in messages (PHP prints 1.0 as 1).
func jsonNumber(n float64) any {
	if n == math.Trunc(n) && math.Abs(n) < 1<<53 {
		return int64(n)
	}
	return n
}

func (fld *Field) multiple() bool {
	if fld.typ == "upload" {
		m, _ := fld.schema.get("multiple")
		return m == true
	}
	return slices.Contains([]string{"multipleSelect", "checkbox", "tags"}, fld.typ)
}

// isReadOnly reports whether the field is read-only for rec (nil on create).
func (fld *Field) isReadOnly(rec source.Record) bool {
	if fld.readOnlyWhen != nil {
		return fld.readOnlyWhen(rec)
	}
	return fld.readOnly
}

// isEditable reports whether the field takes a submitted value for rec.
func (fld *Field) isEditable(rec source.Record) bool {
	return fld.typ != "display" && !fld.isReadOnly(rec) && !fld.schema.has("disabled")
}

// isLong is the size rule's "long field" (Field::isLong).
func (fld *Field) isLong() bool {
	if s, _ := fld.schema.get("span"); s == "full" {
		return true
	}
	return fld.isPair() || fld.isListbox() || slices.Contains([]string{"textarea", "tags", "upload", "checkbox", "keyValue", "list", "tree", "markdown", "richText", "map"}, fld.typ)
}

// isListbox reports whether the field is a Listbox: a multiple select shown as two lists.
func (fld *Field) isListbox() bool {
	a, _ := fld.schema.get("appearance")
	return fld.typ == "multipleSelect" && a == "listbox"
}

// isStructural reports whether the field is a keyValue, list or tree (Structural::TYPES).
func (fld *Field) isStructural() bool {
	return fld.typ == "keyValue" || fld.typ == "list" || fld.typ == "tree"
}

// isPair reports whether the field is a two-bound one: its value is {start, end}, each bound in
// its own column (DateRange).
func (fld *Field) isPair() bool {
	return slices.Contains([]string{"dateRange", "datetimeRange", "range", "timeRange"}, fld.typ)
}

// effectiveShowWhen is the condition the client and the server judge: each when() branch the
// field sits in (its source's gate, then the branch), then the field's own (with any section's).
func (fld *Field) effectiveShowWhen() *Condition { return combined(fld.cascades, fld.showWhen) }

// gateWhen decides whether a when() branch of this field is shown: the field's own effective
// showWhen, so a hidden source hides its branches. It is read when the schema is built, so a
// ShowWhen declared after When() counts.
func (fld *Field) gateWhen() *Condition { return fld.effectiveShowWhen() }

// gate puts a section's condition in front of the field's own.
func (fld *Field) gate(section Condition) {
	c := gated(section, fld.showWhen)
	fld.showWhen = &c
	fld.schema.set("showWhen", c)
}

// valueFor is the field's value for rec: the default on create, else the Value closure or the
// stored attribute, normalized for the type (Field::valueFor).
func (fld *Field) valueFor(rec source.Record) (any, error) {
	switch {
	case fld.typ == "password":
		return "", nil
	case fld.typ == "map":
		return fld.mapValue(rec), nil
	case fld.isPair():
		var v any
		switch {
		case rec == nil:
			v = fld.def
		case fld.value != nil:
			v = fld.value(rec)
		default:
			v = map[string]any{"start": recordGet(rec, fld.startColumn), "end": recordGet(rec, fld.endColumn)}
		}
		bounds, _ := v.(map[string]any)
		start, err := fld.normalize(bounds["start"])
		if err != nil {
			return nil, err
		}
		end, err := fld.normalize(bounds["end"])
		if err != nil {
			return nil, err
		}
		return map[string]any{"start": start, "end": end}, nil
	}
	var v any
	switch {
	case rec == nil:
		v = fld.def
	case fld.value != nil:
		v = fld.value(rec)
	default:
		v = recordGet(rec, fld.columnName())
	}
	return fld.normalize(v)
}

// dataGet reads a dotted path through nested maps.
func dataGet(rec map[string]any, path string) any {
	var cur any = rec
	for _, seg := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[seg]
	}
	return cur
}

// normalize turns a stored or default value into the value the client gets for this type.
func (fld *Field) normalize(v any) (any, error) {
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	switch fld.typ {
	case "number", "slider":
		return numberValue(v), nil
	case "time", "timeRange":
		return timeDisplay(v, fld.schema.has("seconds")), nil
	case "range":
		// Range::normalizeValue: "" is null too.
		if v == nil || v == "" {
			return nil, nil
		}
		d, _ := fld.schema.get("decimals")
		return phpval.CanonicalDecimal(phpval.String(v), d.(int)), nil
	case "decimal", "currency", "rate":
		if v == nil {
			return nil, nil
		}
		d, _ := fld.schema.get("decimals")
		return phpval.CanonicalDecimal(phpval.String(v), d.(int)), nil
	case "date", "dateRange":
		return dateValue(v, "2006-01-02")
	case "datetime", "datetimeRange":
		return dateValue(v, "2006-01-02T15:04")
	case "select", "radio":
		if v == nil {
			return nil, nil
		}
		return scalarString(v)
	case "multipleSelect", "checkbox", "tags":
		return listValue(v)
	case "keyValue":
		return keyValuePairs(v), nil
	case "list":
		return listItems(v), nil
	case "tree":
		return fld.treeValue(v)
	case "markdown":
		return editorText(v), nil
	case "richText":
		return fld.richValue(v)
	case "switch":
		return truthy(v), nil
	case "upload":
		// Stored files become {path, url} once uploads are wired to a Storage.
		if fld.multiple() {
			return []any{}, nil
		}
		return nil, nil
	}
	if t, ok := v.(time.Time); ok {
		return t.Format("2006-01-02T15:04:05-07:00"), nil // PHP DATE_ATOM
	}
	return v, nil
}

// numberValue is PHP's `is_numeric($v) ? $v + 0 : null`.
func numberValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case json.Number:
		return numberValue(string(x))
	case string:
		if !phpval.Numeric(x) {
			return nil
		}
		s := strings.TrimSpace(x)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		f, _ := strconv.ParseFloat(s, 64)
		return f
	case float32:
		return float64(x)
	case float64:
		return x
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return rv.Uint()
	}
	return nil
}

// storedTime is a time as a database may hold it: HH:mm, HH:mm:ss, or with an all-zero fraction.
var storedTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])(?::([0-5][0-9])(?:\.0+)?)?$`)

// timeDisplay is the time a time field shows for a stored value (Time::display): "HH:mm", plus
// ":ss" with seconds or when the seconds are not ":00". A time.Time is read as its clock; another
// string is shown as stored (nil when blank), anything else is nil.
func timeDisplay(v any, seconds bool) any {
	if t, ok := v.(time.Time); ok {
		v = t.Format("15:04:05")
	}
	s, ok := v.(string)
	if !ok {
		return nil
	}
	m := storedTime.FindStringSubmatch(s)
	if m == nil {
		if phpval.PHPTrim(s) == "" {
			return nil
		}
		return s
	}
	rest := m[3]
	if rest == "" {
		rest = "00"
	}
	if !seconds && rest == "00" {
		return m[1] + ":" + m[2]
	}
	return m[1] + ":" + m[2] + ":" + rest
}

// dateLayouts are the stored date and time strings a date field reads.
var dateLayouts = []string{"2006-01-02", "2006-01-02 15:04:05", "2006-01-02T15:04", time.RFC3339}

// dateValue formats a stored date (time.Time or one of dateLayouts) as layout; "" and nil are nil.
// Anything else is an error, as Carbon::parse throws in Laravel.
func dateValue(v any, layout string) (any, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case time.Time:
		return x.Format(layout), nil
	case string:
		if x == "" {
			return nil, nil
		}
		for _, l := range dateLayouts {
			if t, err := time.Parse(l, x); err == nil {
				return t.Format(layout), nil
			}
		}
		return nil, fmt.Errorf("brume: cannot read %q as a date", x)
	}
	return nil, fmt.Errorf("brume: cannot read a %T as a date", v)
}

// scalarString is PHP's (string) cast of a scalar.
func scalarString(v any) (string, error) {
	switch v.(type) {
	case string, bool, json.Number, float32, float64:
		return phpval.String(v), nil
	}
	if n := numberValue(v); n != nil {
		return phpval.String(n), nil
	}
	return "", fmt.Errorf("brume: cannot read a %T as a choice", v)
}

// listValue reads a multi-value field (G3-R7): a JSON array string, []any or []string; nil is [].
func listValue(v any) (any, error) {
	var items []any
	switch x := v.(type) {
	case nil:
		return []string{}, nil
	case string:
		if x == "" {
			return []string{}, nil
		}
		if err := json.Unmarshal([]byte(x), &items); err != nil {
			return nil, fmt.Errorf("brume: stored value %q is not a JSON list", x)
		}
	case []string:
		return append([]string{}, x...), nil
	case []any:
		items = x
	default:
		return nil, fmt.Errorf("brume: cannot read a %T as a list", v)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item == nil {
			out = append(out, "")
			continue
		}
		s, err := scalarString(item)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// truthy is PHP's (bool) cast.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != "" && x != "0"
	case json.Number:
		f, err := x.Float64()
		return err != nil || f != 0
	case float32:
		return x != 0
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	if n := numberValue(v); n != nil {
		return n != int64(0) && n != uint64(0)
	}
	return true
}
