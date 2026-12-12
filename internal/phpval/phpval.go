// Package phpval holds the PHP and Laravel value semantics the grid and form share: string forms,
// is_numeric, the integer and boolean rules, blank and decimal canonicalisation.
package phpval

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// String is PHP's string form of a decoded JSON scalar: true "1", false and nil "".
func String(v any) string {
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
		return Float(x)
	}
	return fmt.Sprint(v)
}

// Float is PHP's string form of a float (precision 14): 1000.0 is "1000", 1e25 "1.0E+25".
func Float(f float64) string {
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

// Numeric is PHP's is_numeric: a number, or a numeric string (spaces around allowed).
func Numeric(v any) bool {
	switch x := v.(type) {
	case int64, float64:
		return true
	case string:
		return numericString.MatchString(x)
	}
	return false
}

var integerString = regexp.MustCompile(`^[+-]?(0|[1-9][0-9]*)$`)

// Integer is Laravel's integer rule, filter_var(FILTER_VALIDATE_INT): an int, a whole float,
// true, or a string of an int without leading zeros (spaces around allowed), within int64.
func Integer(v any) bool {
	s := String(v)
	if _, ok := v.(string); ok {
		s = strings.Trim(s, " \t\n\r\v\x00")
	}
	if !integerString.MatchString(s) {
		return false
	}
	_, err := strconv.ParseInt(s, 10, 64)
	return err == nil
}

// Boolean is Laravel's boolean rule: true, false, 0, 1, "0" or "1".
func Boolean(v any) bool {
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

var decimalParts = regexp.MustCompile(`^([+-]?)([0-9]+)(?:\.([0-9]*))?$`)

// CanonicalDecimal is s with exactly scale digits after the point, rounded half up without going
// through a float, or nil when s is not a decimal (brume-laravel's Decimal::canonical).
func CanonicalDecimal(s string, scale int) any {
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

// Blank is what Laravel's required rule refuses: null, a blank string or an empty list or object.
func Blank(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// ReadJSONBody reads a JSON object body; anything else reads as nil. tooLarge reports a body over
// the server's limit (http.MaxBytesReader), which the endpoints answer with a 413.
func ReadJSONBody(r *http.Request) (body map[string]any, tooLarge bool) {
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		var maxErr *http.MaxBytesError
		return nil, errors.As(err, &maxErr)
	}
	return body, false
}
