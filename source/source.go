// Package source is the data layer a grid reads and writes through. A DataSource answers
// queries made of conditions, a quick search, a sort and a page; it never receives SQL or
// identifiers from request input, only values.
package source

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
)

// Record is one row, keyed by column name.
type Record = map[string]any

// Key names the field that identifies a row. Field is the record field name (the key's
// entry in each Record), not a qualified column. Integer keys are non-negative int64 values.
type Key struct {
	Field   string
	Integer bool
}

// Op is a condition operator.
type Op string

// The operators a Condition may use.
const (
	Eq          Op = "eq"
	Ne          Op = "ne"
	Like        Op = "like"   // contains, case as the database compares
	ILike       Op = "ilike"  // contains, lowered on both sides
	StartsWith  Op = "starts" // prefix
	EndsWith    Op = "ends"   // suffix
	Gt          Op = "gt"
	Lt          Op = "lt"
	Gte         Op = "gte"
	Lte         Op = "lte"
	In          Op = "in"    // Values; an empty list matches nothing
	NotIn       Op = "notIn" // Values; an empty list is no condition
	Between     Op = "between"
	Day         Op = "day"
	Month       Op = "month"
	Year        Op = "year"
	FindInSet   Op = "findInSet"
	JSONEq      Op = "jsonEq"
	DateEq      Op = "dateEq"
	DateBetween Op = "dateBetween"
)

// Condition is one filter on Field. Value is used by the scalar and like operators, Values by
// In and NotIn, Start and End (either may be nil) by Between and DateBetween. The like
// operators take the raw text; the source escapes its wildcards.
type Condition struct {
	JSONPath   string
	Field      string
	Op         Op
	Value      any
	Values     []any
	Start, End *string
}

// Order sorts by Field, ascending unless Desc. NullsLast puts NULLs after every other value in
// either direction; a DataSource that ignores it still works, with its database's own NULL order.
type Order struct {
	Field     string
	Desc      bool
	NullsLast bool
}

// Search matches Term as a case-insensitive substring of any of Fields.
type Search struct {
	Term   string
	Fields []string
}

// Query selects rows from a DataSource.
type Query struct {
	Conditions []Condition // ANDed together (filters and the chosen scope's conditions)
	Search     *Search
	Sort       []Order  // the grid appends the key tiebreaker itself
	Keys       []string // when non-nil: only these keys (normalized strings)
	Offset     int
	Limit      int  // 0 = no limit
	NoCount    bool // skip the total count
	// Lock asks for the matching rows to be locked until the surrounding transaction ends (the
	// reorder endpoint reads its scope this way). It only means something inside a Transactor's
	// InTx; a DataSource that ignores it, or has no row locks, still works.
	Lock bool
}

// Result is a page of rows and, unless the query set NoCount, the total matching rows.
type Result struct {
	Rows  []Record
	Total int
}

// DataSource is what a grid lists, looks up, creates, updates and deletes. Every method applies
// the source's own base scope: a row outside it does not exist.
type DataSource interface {
	Key() Key
	Query(ctx context.Context, q Query) (Result, error)
	Find(ctx context.Context, key string) (Record, error)        // ErrNotFound when absent or out of scope
	Create(ctx context.Context, values Record) (string, error)   // the new row's normalized key
	Update(ctx context.Context, key string, values Record) error // ErrNotFound when absent or out of scope
	Delete(ctx context.Context, keys []string) (int, error)      // rows removed, in one transaction
}

// Delete may match keys the way the database compares them: sqlsource on MySQL with a string key
// deletes by the column's collation, so "ABC" also removes "abc". A grid looks each key up
// exactly before it deletes; a direct caller should do the same.

// ErrNotFound reports a key that is absent or outside the source's scope.
var ErrNotFound = errors.New("brume: record not found")

// NormalizeKey returns v as the canonical string form of a key of kind k, or false when v
// cannot be such a key.
//
// An integer key takes a Go integer ≥ 0, or a string (or json.Number) of ASCII digits only,
// with leading zeros dropped ("007" is "7") and no overflow past int64. Booleans, floats,
// signs, spaces, decimals and empty strings are refused. Decode JSON ids with UseNumber:
// a float64 is never accepted.
//
// Any other key takes a non-blank string unchanged, or an integer as its decimal string.
func NormalizeKey(k Key, v any) (string, bool) {
	if k.Integer {
		switch x := v.(type) {
		case string:
			return digitsKey(x)
		case json.Number:
			return digitsKey(string(x))
		}
		switch rv := reflect.ValueOf(v); rv.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			if n := rv.Int(); n >= 0 {
				return strconv.FormatInt(n, 10), true
			}
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			if n := rv.Uint(); n <= 1<<63-1 {
				return strconv.FormatUint(n, 10), true
			}
		}
		return "", false
	}
	switch x := v.(type) {
	case string:
		if strings.TrimSpace(x) != "" {
			return x, true
		}
		return "", false
	case json.Number:
		return NormalizeKey(k, string(x))
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(rv.Uint(), 10), true
	}
	return "", false
}

func digitsKey(s string) (string, bool) {
	if s == "" {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return "", false
		}
	}
	s = strings.TrimLeft(s, "0")
	if s == "" {
		return "0", true
	}
	if _, err := strconv.ParseInt(s, 10, 64); err != nil {
		return "", false
	}
	return s, true
}
