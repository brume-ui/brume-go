package form

import (
	"encoding/json"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode"
)

// Normalize is the submitted values as Laravel's default host middleware hands them to a form
// (ruling G3-R5): every string trimmed (passwords too), then "" made nil, all the way down lists
// and objects. json.Number (from a UseNumber decoder) becomes what PHP's json_decode gives: an
// int64 for an integer literal within its range, else a float64. Go numbers (a Saving hook's) are
// made int64 or float64 the same way, so the rules see what PHP would. values is not changed.
//
// Validate normalizes by itself; the Resource normalizes the raw values the Submitted hook gets.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func Normalize(values map[string]any) map[string]any {
	if values == nil {
		return nil
	}
	return normalizeValue(values).(map[string]any)
}

func normalizeValue(v any) any {
	switch x := v.(type) {
	case string:
		if s := trimString(x); s != "" {
			return s
		}
		return nil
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
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = normalizeValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = normalizeValue(item)
		}
		return out
	case float32:
		return float64(x)
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if n := rv.Uint(); n <= math.MaxInt64 {
			return int64(n)
		}
		return float64(rv.Uint())
	}
	return v
}

// trimString is Laravel's Str::trim: whitespace and the invisible characters Laravel lists, at
// either end.
func trimString(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || invisible[r] || r == 0 })
}

// invisible is Str::INVISIBLE_CHARACTERS.
var invisible = func() map[rune]bool {
	m := map[rune]bool{}
	for _, r := range []rune{0x0009, 0x0020, 0x00A0, 0x00AD, 0x034F, 0x061C, 0x115F, 0x1160, 0x17B4, 0x17B5, 0x180E,
		0x2000, 0x2001, 0x2002, 0x2003, 0x2004, 0x2005, 0x2006, 0x2007, 0x2008, 0x2009, 0x200A, 0x200B, 0x200C, 0x200D,
		0x200E, 0x200F, 0x202F, 0x205F, 0x2060, 0x2061, 0x2062, 0x2063, 0x2064, 0x2065, 0x206A, 0x206B, 0x206C, 0x206D,
		0x206E, 0x206F, 0x3000, 0x2800, 0x3164, 0xFEFF, 0xFFA0, 0x1D159, 0x1D173, 0x1D174, 0x1D175, 0x1D176, 0x1D177,
		0x1D178, 0x1D179, 0x1D17A, 0xE0020} {
		m[r] = true
	}
	return m
}()
