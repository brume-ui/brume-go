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

// PHPTrim is PHP's trim(): spaces, tabs, newlines, carriage returns, NUL and vertical tabs, at
// either end.
func PHPTrim(s string) string { return strings.Trim(s, " \t\n\r\x00\x0b") }

// JSTrim is JavaScript's String.prototype.trim (brume-laravel's Field::jsTrim): ECMAScript
// whitespace and line terminators, NBSP, U+3000 and the BOM included, at either end.
func JSTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
			return true
		}
		return r >= 0x2000 && r <= 0x200A
	})
}

// FilterIP is PHP's filter_var($s, FILTER_VALIDATE_IP) with FILTER_FLAG_IPV4 (v4) and/or
// FILTER_FLAG_IPV6 (v6); both false is treated as both true. As PHP it refuses IPv4 octets with a
// leading zero, zone ids, brackets, ports and prefixes, and accepts an IPv6 address ending in an
// IPv4 one ("::ffff:1.2.3.4").
func FilterIP(s string, v4, v6 bool) bool {
	if !v4 && !v6 {
		v4, v6 = true, true
	}
	switch {
	case strings.Contains(s, ":"):
		return v6 && validIPv6(s)
	case strings.Contains(s, "."):
		return v4 && validIPv4(s)
	}
	return false
}

// validIPv4 is ext/filter's _php_filter_validate_ipv4: four decimal octets up to 255, no leading
// zero, nothing else.
func validIPv4(s string) bool {
	i, n := 0, 0
	for i < len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		leadingZero := s[i] == '0'
		digits, num := 1, int(s[i]-'0')
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			num = num*10 + int(s[i]-'0')
			digits++
			if num > 255 || digits > 3 {
				return false
			}
			i++
		}
		if leadingZero && (num != 0 || digits > 1) {
			return false
		}
		n++
		if n == 4 {
			return i == len(s)
		}
		if i >= len(s) || s[i] != '.' {
			return false
		}
		i++
	}
	return false
}

// validIPv6 is ext/filter's _php_filter_validate_ipv6: up to eight groups of 1 to 4 hex digits,
// one "::" at most, and optionally a trailing IPv4 address counting as two groups.
func validIPv6(s string) bool {
	blocks, compressed := 0, false
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		start := dot
		for start > 0 && s[start-1] != ':' {
			start--
		}
		if !validIPv4(s[start:]) {
			return false
		}
		end := start
		if end < 2 {
			return false
		}
		if s[start-2] != ':' { // keep the ':' before the IPv4 part only when it is a "::"
			end--
		}
		s, blocks = s[:end], 2
	}
	i := 0
	for i < len(s) {
		if s[i] == ':' {
			i++
			if i >= len(s) {
				return false // a trailing ':' without another before it
			}
			if s[i] == ':' {
				if compressed {
					return false
				}
				compressed = true
				blocks++
				i++
				if i == len(s) {
					return blocks <= 8
				}
			} else if i-1 == 0 {
				return false // a leading ':' without another after it
			}
		}
		n := 0
		for i < len(s) && isHex(s[i]) {
			n++
			i++
		}
		if n < 1 || n > 4 {
			return false
		}
		blocks++
		if blocks > 8 {
			return false
		}
	}
	return compressed && blocks <= 8 || blocks == 8
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
