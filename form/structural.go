package form

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/phpval"
)

// The keyValue and list limits (Structural.php). Lengths count code points.
const (
	keyValueMaxPairs = 200
	keyMaxLength     = 255
	valueMaxLength   = 65535
	listMaxItems     = 500
	listItemMaxLen   = 255
)

// textCell is Structural::text8: a string in valid UTF-8, or nil (an empty cell).
func textCell(v any) bool {
	s, ok := v.(string)
	return v == nil || ok && utf8.ValidString(s)
}

// pair is Structural::pair: a row's key and value, nil read as "", or ok false when the row is not
// an object with both a key and a value, each a textCell.
func pair(row any) (key, value string, ok bool) {
	m, isMap := row.(map[string]any)
	if !isMap {
		return "", "", false
	}
	k, hasKey := m["key"]
	v, hasValue := m["value"]
	if !hasKey || !hasValue || !textCell(k) || !textCell(v) {
		return "", "", false
	}
	key, _ = k.(string)
	value, _ = v.(string)
	return key, value, true
}

// structuralItems is v as a list, ok false when v is not one (an object, even an empty one, is not).
func structuralItems(v any) ([]any, bool) {
	switch x := v.(type) {
	case []any:
		return x, true
	case []string:
		items := make([]any, len(x))
		for i, s := range x {
			items[i] = s
		}
		return items, true
	}
	return nil, false
}

// hasShape is Structural::hasShape: whether a non-nil value has the wire shape of a keyValue
// (a list of {key, value} rows), a list (a list of strings or nulls) or a tree (a list of strings).
func hasShape(typ string, v any) bool {
	items, ok := structuralItems(v)
	if !ok {
		return false
	}
	for _, item := range items {
		switch typ {
		case "keyValue":
			if _, _, ok := pair(item); !ok {
				return false
			}
		case "tree":
			if _, ok := item.(string); !ok {
				return false
			}
		default:
			if !textCell(item) {
				return false
			}
		}
	}
	return true
}

// normalizeStructural is Structural::normalize, the value as validated and stored: a keyValue's
// keys JS-trimmed and its rows with neither key nor value dropped (values are never trimmed), a
// list's blank and null items dropped, a tree's ids made canonical in its mode with unknown ids
// dropped (Tree::normalizeBlank keeps them instead: treeNormalizeBlank). A value of the wrong
// shape comes back unchanged.
func normalizeStructural(fld *Field, v any) any {
	typ := fld.typ
	if v == nil || !hasShape(typ, v) {
		return v
	}
	items, _ := structuralItems(v)
	if typ == "tree" {
		return fld.treeCanonicalOf(items)
	}
	out := []any{}
	for _, item := range items {
		if typ == "keyValue" {
			key, value, _ := pair(item)
			if key = phpval.JSTrim(key); key != "" || value != "" {
				out = append(out, map[string]any{"key": key, "value": value})
			}
		} else if s, ok := item.(string); ok && phpval.JSTrim(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// structuralError is one message of structuralErrors, at a path relative to the field ("" is the
// field itself).
type structuralError struct {
	suffix, message string
}

// structuralErrors is Structural::errors for a normalized value: the count error first (at most
// one), then each row's key or value error, or each item's length error.
func structuralErrors(fld *Field, locale string, rows []any) []structuralError {
	var out []structuralError
	add := func(suffix, key string, args map[string]string) {
		out = append(out, structuralError{suffix, i18n.T(locale, key, args)})
	}
	limit := func(key string, cap int) int {
		if n, ok := fld.schema.get(key); ok {
			return min(n.(int), cap)
		}
		return cap
	}
	label := fld.label
	if fld.typ == "tree" {
		// The tree's only check: every id is a node (the value kept them, treeNormalizeBlank).
		if len(treeUnknown(fld.knownTreeOptions(), rows)) > 0 {
			add("", "form.tree.unknown", map[string]string{"attribute": label})
		}
		return out
	}
	if fld.typ == "list" {
		maxItems := limit("max", listMaxItems)
		if lo, ok := fld.schema.get("min"); ok && len(rows) < lo.(int) {
			add("", "form.list.min", map[string]string{"attribute": label, "min": strconv.Itoa(lo.(int))})
		} else if len(rows) > maxItems {
			add("", "form.list.max", map[string]string{"attribute": label, "max": strconv.Itoa(maxItems)})
		}
		itemMax := listItemMaxLen
		if n, ok := fld.schema.get("maxLength"); ok {
			itemMax = n.(int)
		}
		for i, item := range rows {
			if s, _ := item.(string); utf8.RuneCountInString(s) > itemMax {
				add(strconv.Itoa(i), "form.list.item_length", map[string]string{"attribute": label, "max": strconv.Itoa(itemMax)})
			}
		}
		return out
	}
	maxPairs := limit("max", keyValueMaxPairs)
	if len(rows) > maxPairs {
		add("", "form.key_value.max", map[string]string{"attribute": label, "max": strconv.Itoa(maxPairs)})
	}
	seen := map[string]bool{}
	for i, row := range rows {
		key, value, _ := pair(row)
		at := strconv.Itoa(i)
		switch {
		case key == "":
			add(at+".key", "form.key_value.key_required", map[string]string{"attribute": label})
		case utf8.RuneCountInString(key) > keyMaxLength:
			add(at+".key", "form.key_value.key_length", map[string]string{"attribute": label, "max": strconv.Itoa(keyMaxLength)})
		case seen[key]:
			add(at+".key", "form.key_value.key_duplicate", map[string]string{"attribute": label})
		case key[0] == 0:
			// PHP cannot hold such a property name in an object.
			add(at+".key", "form.key_value.key_invalid", map[string]string{"attribute": label})
		}
		seen[key] = true
		if utf8.RuneCountInString(value) > valueMaxLength {
			add(at+".value", "form.key_value.value_length", map[string]string{"attribute": label, "max": strconv.Itoa(valueMaxLength)})
		}
	}
	return out
}

// storedStructural is a keyValue, list or tree value as written (KeyValue::fill, ListField::fill,
// Tree::fill): a JSON object string with the keys in order ("{}" when empty), or a JSON array
// string ("[]"); a tree's holds its canonical ids, as PHP's json_encode writes them (ruling
// G5a-R4). A value of the wrong shape is written empty.
func storedStructural(fld *Field, v any) (string, error) {
	typ := fld.typ
	if typ == "tree" {
		if _, err := fld.treeOptions(); err != nil {
			return "", err
		}
	}
	var rows []any
	if v != nil && hasShape(typ, v) {
		rows = normalizeStructural(fld, v).([]any)
	}
	if typ == "tree" {
		return phpJSONEncode(append([]any{}, rows...)), nil
	}
	var out any = append([]any{}, rows...)
	if typ == "keyValue" {
		o := newObj()
		for _, row := range rows {
			key, value, _ := pair(row)
			o.set(key, value)
		}
		out = o
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// keyValuePairs is a stored keyValue value as the wire pairs (KeyValue::normalizeValue): a JSON
// string is decoded, an object gives its keys in order (a Go map, which has none, in sorted
// order), a list its indexes; each value as Structural::text. Anything else is no pairs.
func keyValuePairs(v any) []any {
	out := []any{}
	for _, e := range storedEntries(v) {
		out = append(out, map[string]any{"key": e.key, "value": structuralText(e.value)})
	}
	return out
}

// listItems is a stored list value as the wire items (ListField::normalizeValue): each item, or
// each value of an object, as Structural::text.
func listItems(v any) []string {
	out := []string{}
	for _, e := range storedEntries(v) {
		out = append(out, structuralText(e.value))
	}
	return out
}

type entry struct {
	key   string
	value any
}

// storedEntries are the keys and values of a stored keyValue or list value, in order.
func storedEntries(v any) []entry {
	if s, ok := v.(string); ok {
		decoded, err := decodeOrdered(s)
		if err != nil {
			return nil
		}
		v = decoded
	}
	var out []entry
	switch x := v.(type) {
	case *obj:
		for _, k := range x.keys {
			out = append(out, entry{k, x.vals[k]})
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			out = append(out, entry{k, x[k]})
		}
	default:
		if items, ok := structuralItems(v); ok {
			for i, item := range items {
				out = append(out, entry{strconv.Itoa(i), item})
			}
		}
	}
	return out
}

// structuralText is Structural::text: a stored item as the text a pair value or list item shows.
// A string as is, nil "", a bool "true" or "false", a number as PHP prints it, a container as PHP's
// json_encode writes it.
func structuralText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	case bool:
		return strconv.FormatBool(x)
	case []any, []string, map[string]any, *obj:
		return phpJSONEncode(v)
	}
	return phpval.String(normalizeValue(v))
}

// phpJSONEncode is PHP's json_encode with its default flags: "/" escaped, non-ASCII as \u escapes, HTML
// characters as is. A json.Number keeps its literal; "" on failure.
func phpJSONEncode(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	var out strings.Builder
	for _, r := range strings.TrimSuffix(buf.String(), "\n") {
		switch {
		case r == '/':
			out.WriteString(`\/`)
		case r < utf8.RuneSelf:
			out.WriteRune(r)
		case r > 0xFFFF:
			r -= 0x10000
			fmt.Fprintf(&out, `\u%04x\u%04x`, 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.String()
}

// decodeOrdered decodes one JSON value keeping object key order: an object is an *obj (a repeated
// key keeps its first place and its last value, as PHP's json_decode), a list []any, a number a
// json.Number.
func decodeOrdered(s string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("brume: trailing data after JSON value")
	}
	return v, nil
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch delim {
	case '{':
		o := newObj()
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			o.set(k.(string), v)
		}
		_, err = dec.Token()
		return o, err
	case '[':
		list := []any{}
		for dec.More() {
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err = dec.Token()
		return list, err
	}
	return nil, fmt.Errorf("brume: unexpected JSON delimiter %v", delim)
}
