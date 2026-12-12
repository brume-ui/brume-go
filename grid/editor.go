package grid

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brume-ui/brume-go/i18n"
)

// Editor is a column's inline editor (an InlineEditor), declared with Column.Editable; the
// switch has Column.Switch. The zero Editor is a text editor.
type Editor struct {
	typ               string // text, textarea, number, select, radio, switch, date, currency
	maxLength         int
	min, max, step    *float64
	options           []Option
	onLabel, offLabel string
	withTime          bool
	symbol            string
	decimals          int
}

// Rule is an extra check of an edited value, run after the editor's own: it gets the page's
// locale, the column's label (for the message) and the value as decoded from the request's JSON
// (nil, bool, string, int64 for a whole number, float64 for any other, []any or map[string]any),
// a blank string already made nil for every editor but text and textarea. It returns the error
// message, or "" when the value is fine.
type Rule func(locale, attribute string, v any) string

// Required is the Rule refusing a blank value: nil, a blank string, or an empty list or object
// (Laravel's required).
func Required(locale, attribute string, v any) string {
	if blank(v) {
		return i18n.T(locale, "validation.required", map[string]string{"attribute": attribute})
	}
	return ""
}

// TextEditor edits the cell as one line of text of at most maxLength characters (0 for no limit).
func TextEditor(maxLength int) Editor {
	if maxLength < 0 {
		panic(fmt.Sprintf("brume: TextEditor takes a maximum length of at least 1 (0 for none), not %d", maxLength))
	}
	return Editor{typ: "text", maxLength: maxLength}
}

// TextareaEditor edits the cell as several lines of text.
func TextareaEditor() Editor { return Editor{typ: "textarea"} }

// NumberEditor edits the cell as a number between min and max, nil for no bound. A whole step
// (e.g. 1) also makes it a whole number.
func NumberEditor(min, max, step *float64) Editor {
	return Editor{typ: "number", min: min, max: max, step: step}
}

// SelectEditor edits the cell with a drop-down of opts; the saved value is the chosen Value.
func SelectEditor(opts ...Option) Editor { return choiceEditor("select", opts) }

// RadioEditor edits the cell with radio buttons of opts; the saved value is the chosen Value.
func RadioEditor(opts ...Option) Editor { return choiceEditor("radio", opts) }

func choiceEditor(typ string, opts []Option) Editor {
	if len(opts) == 0 {
		panic(fmt.Sprintf("brume: the %s editor needs options, e.g. grid.Option{Value: \"paid\", Label: \"Paid\"}", typ))
	}
	return Editor{typ: typ, options: slices.Clone(opts)}
}

// DateEditor edits the cell as a date, saved as "2006-01-02", or with withTime a date and time,
// saved as "2006-01-02 15:04:00".
func DateEditor(withTime bool) Editor { return Editor{typ: "date", withTime: withTime} }

// CurrencyEditor edits the cell as an amount with symbol ("" is "NT$") and decimals digits after
// the point, saved as a decimal string rounded half up to them, e.g. "1280.50".
func CurrencyEditor(symbol string, decimals int) Editor {
	if decimals < 0 {
		panic(fmt.Sprintf("brume: CurrencyEditor takes 0 or more decimals, not %d", decimals))
	}
	if symbol == "" {
		symbol = "NT$"
	}
	return Editor{typ: "currency", symbol: symbol, decimals: decimals}
}

func switchEditor(onLabel, offLabel string) Editor {
	return Editor{typ: "switch", onLabel: onLabel, offLabel: offLabel}
}

// schema is the InlineEditor.
func (e Editor) schema() map[string]any {
	s := map[string]any{"type": e.typ}
	switch e.typ {
	case "text":
		if e.maxLength > 0 {
			s["maxLength"] = e.maxLength
		}
	case "number":
		for name, v := range map[string]*float64{"min": e.min, "max": e.max, "step": e.step} {
			if v != nil {
				s[name] = *v
			}
		}
	case "select", "radio":
		s["options"] = optionsSchema(e.options)
	case "switch":
		if e.onLabel != "" {
			s["onLabel"] = e.onLabel
		}
		if e.offLabel != "" {
			s["offLabel"] = e.offLabel
		}
	case "date":
		s["withTime"] = e.withTime
	case "currency":
		s["symbol"] = e.symbol
		s["decimals"] = e.decimals
	}
	return s
}

// readOnlyDisplay is the label display a column without a display of its own gets when its
// editor is left out, so the cell does not show a raw boolean or option value: a switch as its
// on/off labels, a select or radio as its option labels; nil for any other editor.
func (e Editor) readOnlyDisplay(locale string) map[string]any {
	options := map[string]any{}
	switch e.typ {
	case "switch":
		on, off := e.onLabel, e.offLabel
		if on == "" {
			on = i18n.T(locale, "grid.switch.on", nil)
		}
		if off == "" {
			off = i18n.T(locale, "grid.switch.off", nil)
		}
		options["true"] = map[string]any{"label": on, "tone": "success"}
		options["false"] = map[string]any{"label": off, "tone": "neutral"}
	case "select", "radio":
		for _, o := range e.options {
			options[o.Value] = map[string]any{"label": o.Label, "tone": "neutral"}
		}
	default:
		return nil
	}
	return map[string]any{"type": "label", "options": options}
}

// cellValue is the value the editor works on, from the row's field: a switch's as a bool, a
// date's as "2006-01-02" (with time "2006-01-02T15:04"), a currency's as its decimal string.
// It is what Display gets and what _meta.raw sends.
func (e Editor) cellValue(v any) any {
	switch e.typ {
	case "switch":
		return phpTruthy(v)
	case "date":
		return editorDate(v, e.withTime)
	case "currency":
		if v == nil {
			return nil
		}
		return canonicalDecimal(phpString(v), e.decimals)
	}
	return v
}

// prepare is the request's value as the rules see it: except for text and textarea, a blank
// string is nil, in a list too.
func (e Editor) prepare(v any) any {
	if e.typ == "text" || e.typ == "textarea" {
		return v
	}
	switch x := v.(type) {
	case string:
		if strings.TrimSpace(x) == "" {
			return nil
		}
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = e.prepare(item)
		}
		return out
	}
	return v
}

// The date_format parameters as Laravel's rule writes them, and their Go layouts.
const (
	dateFormat     = "Y-m-d"
	datetimeFormat = `Y-m-d\TH:i`
)

// currencyPattern is the currency editor's regex rule.
var currencyPattern = regexp.MustCompile(`^[+-]?[0-9]+(?:\.[0-9]*)?$`)

// check is the editor's rules on the prepared value v, as brume-laravel's Editor::rules: each
// failed rule's message, in order, :attribute being the column's label.
func (e Editor) check(locale, attribute string, v any) []string {
	var errs []string
	fail := func(key string, args map[string]string) {
		all := map[string]string{"attribute": attribute}
		for k, val := range args {
			all[k] = val
		}
		errs = append(errs, i18n.T(locale, key, all))
	}
	switch e.typ {
	case "select", "radio":
		if _, ok := e.matchOption(v); !ok {
			fail("validation.in", nil)
		}
	case "switch":
		if !phpBoolean(v) {
			fail("validation.boolean", nil)
		}
	case "number":
		if !phpNumeric(v) {
			fail("validation.numeric", nil)
		}
		if e.step != nil && *e.step == math.Floor(*e.step) && !phpInteger(v) {
			fail("validation.integer", nil)
		}
		if e.min != nil && size(v, true) < *e.min {
			fail("validation.min.numeric", map[string]string{"min": phpFloat(*e.min)})
		}
		if e.max != nil && size(v, true) > *e.max {
			fail("validation.max.numeric", map[string]string{"max": phpFloat(*e.max)})
		}
	case "date":
		format, layout := dateFormat, "2006-01-02"
		if e.withTime {
			format, layout = datetimeFormat, "2006-01-02T15:04"
		}
		s, ok := stringForm(v)
		if t, err := time.Parse(layout, s); !ok || err != nil || t.Format(layout) != s {
			fail("validation.date_format", map[string]string{"format": format})
		}
	case "currency":
		if !phpNumeric(v) {
			fail("validation.numeric", nil)
		}
		if s, ok := stringForm(v); !ok || !currencyPattern.MatchString(s) {
			fail("validation.regex", nil)
		}
	default: // text, textarea
		if !isScalarJSON(v) {
			fail("grid.cell.not_text", nil)
		} else if e.maxLength > 0 && size(v, false) > float64(e.maxLength) {
			fail("validation.max.string", map[string]string{"max": strconv.Itoa(e.maxLength)})
		}
	}
	return errs
}

// saved is the value to save once v passed the rules: a select or radio value as the declared
// option, a switch's as a bool, a date and time as "2006-01-02 15:04:00", an amount as its
// decimal string.
func (e Editor) saved(v any) any {
	if v == nil {
		return nil
	}
	switch e.typ {
	case "select", "radio":
		opt, _ := e.matchOption(v)
		return opt
	case "switch":
		return v == true || v == int64(1) || v == "1"
	case "date":
		if s, ok := v.(string); ok && e.withTime {
			return strings.ReplaceAll(s, "T", " ") + ":00"
		}
	case "currency":
		return canonicalDecimal(phpString(v), e.decimals)
	}
	return v
}

// matchOption is the declared option v names: a string or whole number whose string form is an
// option value exactly ("01" is not "1"; true and 1.0 are no option).
func (e Editor) matchOption(v any) (string, bool) {
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case int64:
		s = strconv.FormatInt(x, 10)
	default:
		return "", false
	}
	for _, o := range e.options {
		if o.Value == s {
			return s, true
		}
	}
	return "", false
}

// decodeJSONValue turns json.Number (from a UseNumber decoder) into what PHP's json_decode gives:
// an int64 for an integer literal within its range, else a float64; lists and objects
// throughout.
func decodeJSONValue(v any) any {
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
			x[i] = decodeJSONValue(item)
		}
	case map[string]any:
		for k, item := range x {
			x[k] = decodeJSONValue(item)
		}
	}
	return v
}

// isScalarJSON reports a decoded JSON value that is not a list or an object.
func isScalarJSON(v any) bool {
	switch v.(type) {
	case []any, map[string]any:
		return false
	}
	return true
}

// phpString is PHP's string form of a decoded JSON scalar: true "1", false and nil "".
func phpString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case bool:
		if x {
			return "1"
		}
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return phpFloat(x)
	}
	return fmt.Sprint(v)
}

// stringForm is the string a string-or-numeric rule (date_format, regex) reads, false for any
// other value.
func stringForm(v any) (string, bool) {
	switch v.(type) {
	case string, int64, float64:
		return phpString(v), true
	}
	return "", false
}

// phpFloat is PHP's string form of a float (precision 14): 1000.0 is "1000", 1e25 "1.0E+25".
func phpFloat(f float64) string {
	s := strconv.FormatFloat(f, 'G', 14, 64)
	if mant, exp, ok := strings.Cut(s, "E"); ok {
		if !strings.Contains(mant, ".") {
			mant += ".0"
		}
		return mant + "E" + exp
	}
	return s
}

var numericString = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?[ \t\n\r\v\f]*$`)

// phpNumeric is PHP's is_numeric: a number, or a numeric string (spaces around allowed).
func phpNumeric(v any) bool {
	switch x := v.(type) {
	case int64, float64:
		return true
	case string:
		return numericString.MatchString(x)
	}
	return false
}

var integerString = regexp.MustCompile(`^[+-]?(0|[1-9][0-9]*)$`)

// phpInteger is Laravel's integer rule, filter_var(FILTER_VALIDATE_INT): an int, a whole float,
// true, or a string of an int without leading zeros (spaces around allowed), within int64.
func phpInteger(v any) bool {
	s := phpString(v)
	if _, ok := v.(string); ok {
		s = strings.Trim(s, " \t\n\r\v\x00")
	}
	if !integerString.MatchString(s) {
		return false
	}
	_, err := strconv.ParseInt(s, 10, 64)
	return err == nil
}

// phpBoolean is Laravel's boolean rule: true, false, 0, 1, "0" or "1".
func phpBoolean(v any) bool {
	switch x := v.(type) {
	case bool:
		return true
	case int64:
		return x == 0 || x == 1
	case string:
		return x == "0" || x == "1"
	}
	return false
}

// phpTruthy is PHP's (bool) cast of a stored value: nil, false, zero, "" and "0" are false.
func phpTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != "" && x != "0"
	case []byte:
		return len(x) > 0 && string(x) != "0"
	case float32:
		return x != 0
	case float64:
		return x != 0
	}
	if n, err := strconv.ParseFloat(fmt.Sprint(v), 64); err == nil {
		return n != 0
	}
	return true
}

// size is what Laravel's min and max rules compare: the number itself when the rules make it
// numeric, the item count of a list or object, else the string length in characters.
func size(v any, numeric bool) float64 {
	if numeric && phpNumeric(v) {
		if s, ok := v.(string); ok {
			f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
			return f
		}
		if n, ok := v.(int64); ok {
			return float64(n)
		}
		return v.(float64)
	}
	switch x := v.(type) {
	case []any:
		return float64(len(x))
	case map[string]any:
		return float64(len(x))
	}
	return float64(utf8.RuneCountInString(phpString(v)))
}

var decimalParts = regexp.MustCompile(`^([+-]?)([0-9]+)(?:\.([0-9]*))?$`)

// canonicalDecimal is s with exactly scale digits after the point, rounded half up without going
// through a float, or nil when s is not a decimal (brume-laravel's Decimal::canonical).
func canonicalDecimal(s string, scale int) any {
	m := decimalParts.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	whole := strings.TrimLeft(m[2], "0")
	if whole == "" {
		whole = "0"
	}
	fraction := m[3] + strings.Repeat("0", max(0, scale+1-len(m[3])))
	digits := []byte(whole + fraction[:scale])
	if fraction[scale] >= '5' {
		carry := true
		for i := len(digits) - 1; i >= 0 && carry; i-- {
			if digits[i] == '9' {
				digits[i] = '0'
			} else {
				digits[i]++
				carry = false
			}
		}
		if carry {
			digits = append([]byte{'1'}, digits...)
		}
	}
	out := string(digits)
	if len(out) < scale+1 {
		out = strings.Repeat("0", scale+1-len(out)) + out
	}
	sign := ""
	if m[1] == "-" && strings.Trim(out, "0") != "" {
		sign = "-"
	}
	if scale == 0 {
		return sign + out
	}
	return sign + out[:len(out)-scale] + "." + out[len(out)-scale:]
}

// storedDateLayouts are the string forms a source may hold a date or time in.
var storedDateLayouts = []string{
	time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02",
}

// editorDate is a stored date as the date editor shows it: "2006-01-02", or with time
// "2006-01-02T15:04"; nil or "" is nil, and a string it cannot read is left as it is.
func editorDate(v any, withTime bool) any {
	layout := "2006-01-02"
	if withTime {
		layout = "2006-01-02T15:04"
	}
	switch x := v.(type) {
	case time.Time:
		return x.Format(layout)
	case []byte:
		return editorDate(string(x), withTime)
	case string:
		if x == "" {
			return nil
		}
		for _, l := range storedDateLayouts {
			if t, err := time.Parse(l, x); err == nil {
				return t.Format(layout)
			}
		}
	}
	return v
}
