package form

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/source"
)

// Fill is the column → value map to write for clean, the values Validate returned (Field::fill
// per type, A§4.2, and ruling G3-R7). A field whose path is absent from clean is not written, nor
// is a display, read-only or disabled field, nor an upload whose files Archive has not stored
// (an upload is written as Archive left it: a path or null, or a JSON array string of paths; with
// Extra, a JSON object string {path, extra} or a JSON array string of them, ruling G4-R6).
//
//   - Decimal and currency values are canonical strings with the declared fraction digits,
//     rounded half up on the digits.
//   - A datetime "2006-01-02T15:04" is written "2006-01-02 15:04:00"; a two-bound field (date,
//     datetime, decimal or time range) writes its bounds to its two columns (a null one nulls
//     both), a range's bounds as canonical decimals and a time range's as times are.
//   - Multiple selects (a listbox too), checkboxes, tags and lists are written as a JSON array
//     string; a key-value field as a JSON object string, its keys in submitted order ("{}" when
//     it has none, a null too); a switch as a bool.
//   - A rate is written as a decimal is; a slider as a number; a time "HH:mm" as "HH:mm:00"; a
//     month "7" as the int 7.
//   - A markdown text is written with its line endings as "\n", and null when JS-trim blank.
//   - A rich text value is written as Env.Sanitize cleaned it (null when empty); an empty value
//     leaves a stored value over the limits as it is.
//   - A map writes its bounds to its two columns as FormatCoordinate gives them (a blank one
//     null), leaving out a column whose stored value formats the same.
//   - A password is written as Hash(value), and not at all when blank.
//   - A dotted column (an Embeds child, meta.color) is set in the JSON object stored in the
//     column of its first segment (meta), its other keys kept in their order and new ones
//     appended; the column is written as a JSON string, and not at all when the object decodes
//     the same as the stored one. Values that are JSON strings above (lists, key-value objects,
//     multiple uploads, uploads with Extra) are set as JSON values in the object.
//   - A JSON repeater is written as one JSON list string (a list in the object when it sits in
//     an Embeds block), each row merged into its stored row as fillRows says, and not at all when
//     the list decodes the same as the stored one. It needs the row plan of a ValidateSave run on
//     the same form.
//   - A JSON relation picker is written as a JSON list string (one object or null with
//     Multiple(false); a value in the object inside an Embeds block), each selection merged into
//     its stored selection as fillPicker says, and not at all when it decodes the same as the
//     stored value.
//   - A BelongsTo picker writes the selected id to its column, or null when it was cleared; a
//     column that is NOT NULL then fails in the database (ruling G5b-R5).
//   - A HasMany repeater and a Pivot or Direct picker are not written here: SaveRelations writes
//     them to their stores.
//
// JSON repeaters and relation pickers need the plans of a ValidateSave run on the same form. An
// error is a password hash that failed, a stored object column that is not valid JSON, or a
// repeater row or relation container Fill has no plan for.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) Fill(clean map[string]any) (source.Record, error) {
	r := f.root()
	out := source.Record{}
	for _, fld := range r.fields {
		if !fld.isEditable(r.record) || !present(clean, fld.path()) {
			continue
		}
		v, _ := lookup(clean, fld.path())
		if fld.relationContainer() {
			// HasMany, Pivot and Direct containers are written to their stores (SaveRelations).
			if err := r.fillRelation(out, fld, v); err != nil {
				return nil, err
			}
			continue
		}
		if fld.typ == "upload" {
			a, ok := v.(archived)
			if !ok {
				continue
			}
			v := a.value
			if s, ok := v.(string); ok && fld.embedded() && (fld.multiple() || fld.extra != nil) {
				if decoded, err := decodeOrdered(s); err == nil {
					v = decoded
				}
			}
			if err := writeColumn(out, fld.columnName(), v); err != nil {
				return nil, fmt.Errorf("%w (field %s)", err, fld.path())
			}
			continue
		}
		if fld.rows != nil {
			rows, err := r.fillRows(fld, v, fld.path())
			if err != nil {
				return nil, err
			}
			v = rows
			if !fld.embedded() {
				if stored := decodedColumn(r.record, fld.columnName()); stored != nil && jsonEqual(stored, rows) {
					continue
				}
				v = phpJSONEncode(rows)
			}
			if err := writeColumn(out, fld.columnName(), v); err != nil {
				return nil, fmt.Errorf("%w (field %s)", err, fld.path())
			}
			continue
		}
		if err := fld.fill(out, v); err != nil {
			return nil, fmt.Errorf("%w (field %s)", err, fld.path())
		}
	}
	if err := f.mergeEmbedded(out); err != nil {
		return nil, err
	}
	return out, nil
}

// fillRelation writes the relation container fld's clean value v to out: a BelongsTo picker's
// column when the save touched it, a JSON picker's column; nothing for the other kinds.
func (f *Form) fillRelation(out source.Record, fld *Field, v any) error {
	switch fld.relation() {
	case relBelongsTo:
		p := f.relationPlan()
		if p == nil {
			return errors.New("brume: Fill has no relation plan for " + fld.path() + ": run ValidateSave on the form first")
		}
		if c := p.container(fld); c != nil && c.touched {
			return writeColumn(out, fld.belongsTo, c.belongsToValue())
		}
	case relJSON:
		value, err := f.fillPicker(fld, v)
		if err != nil {
			return err
		}
		if !fld.embedded() {
			if stored := decodedColumn(f.record, fld.columnName()); stored != nil && jsonEqual(stored, value) {
				return nil
			}
			if value != nil {
				value = phpJSONEncode(value)
			}
		}
		if err := writeColumn(out, fld.columnName(), value); err != nil {
			return fmt.Errorf("%w (field %s)", err, fld.path())
		}
	}
	return nil
}

// embedded reports whether the field's value sits inside a JSON object column (a dotted column).
func (fld *Field) embedded() bool { return strings.Contains(fld.columnName(), ".") }

// fill writes v to out's columns, over the form's record.
func (fld *Field) fill(out source.Record, v any) error {
	return fld.fillIn(fld.form.record, out, v, false)
}

// fillIn writes v to out's columns. stored is what v replaces: the record, or in a repeater row
// the stored row (rich text and maps compare with it). inRow writes into a JSON row, where lists
// and objects are JSON values, as in an embedded column, not JSON strings.
func (fld *Field) fillIn(stored source.Record, out source.Record, v any, inRow bool) error {
	jsonValues := inRow || fld.embedded()
	if fld.typ == "map" {
		return fld.mapFill(stored, out, v)
	}
	if fld.isPair() {
		bounds, _ := v.(map[string]any)
		for bound, column := range map[string]string{"start": fld.startColumn, "end": fld.endColumn} {
			if err := writeColumn(out, column, fld.storedBound(bounds[bound])); err != nil {
				return err
			}
		}
		return nil
	}
	switch fld.typ {
	case "password":
		s, _ := v.(string)
		if s == "" {
			return nil
		}
		if fld.hash == nil {
			return fmt.Errorf("brume: password field %q needs Hash(...) to store its value", fld.path())
		}
		h, err := fld.hash(s)
		if err != nil {
			return err
		}
		v = h
	case "decimal", "currency", "rate":
		if v != nil {
			d, _ := fld.schema.get("decimals")
			v = phpval.CanonicalDecimal(phpval.String(v), d.(int))
		}
	case "datetime":
		v = fld.storedDate(v)
	case "switch":
		if v != nil {
			v = truthy(v)
		}
	case "multipleSelect", "checkbox", "tags":
		if v != nil && !jsonValues {
			b, err := json.Marshal(v)
			if err != nil {
				return err
			}
			v = string(b)
		}
	case "keyValue", "list", "tree":
		stored, err := storedStructural(fld, v)
		if err != nil {
			return err
		}
		v = stored
		if jsonValues {
			if v, err = decodeOrdered(stored); err != nil {
				return err
			}
		}
	case "color", "tel", "ip", "icon", "slider", "time", "select", "markdown":
		v = fld.canonicalInput(v)
	case "richText":
		clean, write, err := fld.richFill(stored, v)
		if err != nil || !write {
			return err
		}
		v = clean
	}
	return writeColumn(out, fld.columnName(), v)
}

// CanonicalInput is clean, the values Validate returned for a flat form, with each field's value
// in the form it is stored (Field::canonicalInput): what an action form's handler receives
// (Action::validateInput). Only color, tel, ip, icon, month, slider, time, range, time range and
// markdown change; every other value is kept as validated. A value not in clean stays absent.
//
// Plumbing used by package grid; hosts declare forms through the builder methods only.
// These may change before v0.2.
func (f *Form) CanonicalInput(clean map[string]any) map[string]any {
	out := make(map[string]any, len(clean))
	for _, fld := range f.root().fields {
		if v, ok := clean[fld.path()]; ok {
			out[fld.path()] = fld.canonicalInput(v)
		}
	}
	return out
}

// canonicalInput is a validated value as stored (the canonicalInput overrides of brume-laravel's
// fields): a colour, tel, ip or icon as canonicalText says, a month "7" as the int 7, a slider as
// a number (a blank string as null), a time "HH:mm" as "HH:mm:00", each bound a range or time
// range holds as storedBound writes it, and a markdown text as markdownCanonical says. Any other
// value is returned as is.
func (fld *Field) canonicalInput(v any) any {
	switch fld.typ {
	case "markdown":
		return markdownCanonical(v)
	case "color", "tel", "ip", "icon":
		if s, ok := v.(string); ok {
			return fld.canonicalText(s)
		}
	case "slider":
		if phpval.Numeric(v) {
			return numberValue(v)
		}
		if s, ok := v.(string); ok && phpval.PHPTrim(s) == "" {
			return nil
		}
	case "time":
		return timeStorage(v)
	case "select":
		if s, ok := v.(string); ok && fld.variant == "month" {
			return monthInput(s)
		}
	case "range", "timeRange":
		bounds, ok := v.(map[string]any)
		if !ok {
			return v
		}
		out := maps.Clone(bounds)
		for _, b := range []string{"start", "end"} {
			if bv, ok := bounds[b]; ok {
				out[b] = fld.storedBound(bv)
			}
		}
		return out
	}
	return v
}

// timeStorage is a time as stored (Time::storage): "HH:mm" gets ":00", a blank string is null.
func timeStorage(v any) any {
	if s, ok := v.(string); ok {
		switch {
		case phpval.PHPTrim(s) == "":
			return nil
		case len(s) == 5:
			return s + ":00"
		}
	}
	return v
}

// storedBound is a bound of a two-bound field as written (DateRange::fill and storedBound): a
// datetime's "2006-01-02T15:04" as "2006-01-02 15:04:00", a range's as a canonical decimal (nil
// when blank), a time range's as Time stores it; a date as submitted.
func (fld *Field) storedBound(v any) any {
	switch fld.typ {
	case "range":
		if s, ok := v.(string); ok {
			if phpval.PHPTrim(s) == "" {
				return nil
			}
			d, _ := fld.schema.get("decimals")
			return phpval.CanonicalDecimal(s, d.(int))
		}
		return v
	case "timeRange":
		return timeStorage(v)
	}
	return fld.storedDate(v)
}

// monthPattern is a month as a Month field takes it: 1 to 12, unpadded.
var monthPattern = regexp.MustCompile(`^(?:[1-9]|1[0-2])$`)

// monthInput is a month as stored (Month::canonicalInput): "7" is the int 7, "" is nil, anything
// else is kept.
func monthInput(s string) any {
	if monthPattern.MatchString(s) {
		n, _ := strconv.ParseInt(s, 10, 64)
		return n
	}
	if s == "" {
		return nil
	}
	return s
}

// canonicalText is a text-like value as stored (canonicalInput of Color, Tel, Ip and Icon): a
// colour lowercase and in full, a tel number PHP-trimmed, an address JS-trimmed, an icon as is;
// nil for a blank one (and for a colour that does not read).
func (fld *Field) canonicalText(s string) any {
	switch fld.typ {
	case "ip":
		s = phpval.JSTrim(s)
	case "tel":
		s = phpval.PHPTrim(s)
	}
	if phpval.PHPTrim(s) == "" {
		return nil
	}
	if fld.typ == "color" {
		if c, ok := colorCanonical(s, fld.schema.has("alpha"), false); ok {
			return c
		}
		return nil
	}
	return s
}

// colorCanonical is Color::canonical: input PHP-trimmed, its "#" (optional when optionalHash),
// then 3 or 6 hex digits (4 and 8 too with alpha), returned as "#" and the digits in full and
// lowercase ("F00" → "#ff0000").
func colorCanonical(input string, alpha, optionalHash bool) (string, bool) {
	body := phpval.PHPTrim(input)
	if b, ok := strings.CutPrefix(body, "#"); ok {
		body = b
	} else if !optionalHash {
		return "", false
	}
	if body == "" || strings.IndexFunc(body, func(r rune) bool { return !isHexRune(r) }) >= 0 {
		return "", false
	}
	switch len(body) {
	case 3, 6:
	case 4, 8:
		if !alpha {
			return "", false
		}
	default:
		return "", false
	}
	if len(body) <= 4 {
		var b strings.Builder
		for i := 0; i < len(body); i++ {
			b.WriteByte(body[i])
			b.WriteByte(body[i])
		}
		body = b.String()
	}
	return "#" + strings.ToLower(body), true
}

func isHexRune(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F'
}

// storedDate is a datetime value as written: "2006-01-02T15:04" becomes "2006-01-02 15:04:00".
// Dates are written as submitted.
func (fld *Field) storedDate(v any) any {
	if s, ok := v.(string); ok && (fld.typ == "datetime" || fld.typ == "datetimeRange") {
		return strings.Replace(s, "T", " ", 1) + ":00"
	}
	return v
}

// writeColumn writes v to column, or for a dotted column records the write for mergeEmbedded.
func writeColumn(out source.Record, column string, v any) error {
	if strings.Contains(column, ".") {
		return writeEmbedded(out, column, v)
	}
	if _, ok := out[column].(*embedded); ok {
		return fmt.Errorf("brume: the column %q is written both whole and through dotted paths", column)
	}
	out[column] = v
	return nil
}

// present reports whether the dotted path is in m (Arr::has), a nil value included.
func present(m map[string]any, path string) bool {
	_, ok := lookup(m, path)
	return ok
}
