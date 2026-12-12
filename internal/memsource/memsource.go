// Package memsource is an in-memory source.DataSource for the tests of several packages. It
// answers Keys, the Eq and In conditions, Search (a case-insensitive substring of any field),
// Sort, Offset and Limit the way sqlsource does, and records every Query it receives.
package memsource

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/source"
)

// Source holds rows keyed by the integer field "id".
type Source struct {
	Rows    []source.Record
	Queries []source.Query
	Err     error // when set, Query answers it
}

// New returns a Source over rows (used as given).
func New(rows ...source.Record) *Source { return &Source{Rows: rows} }

// Key is the integer key "id".
func (s *Source) Key() source.Key { return source.Key{Field: "id", Integer: true} }

// Query answers q over the rows.
func (s *Source) Query(_ context.Context, q source.Query) (source.Result, error) {
	s.Queries = append(s.Queries, q)
	if s.Err != nil {
		return source.Result{}, s.Err
	}
	var rows []source.Record
	for _, r := range s.Rows {
		if s.matches(r, q) {
			rows = append(rows, maps.Clone(r))
		}
	}
	slices.SortStableFunc(rows, func(a, b source.Record) int {
		for _, o := range q.Sort {
			c := compare(a[o.Field], b[o.Field])
			if o.Desc {
				c = -c
			}
			if c != 0 {
				return c
			}
		}
		return 0
	})
	total := len(rows)
	start := min(q.Offset, len(rows))
	end := len(rows)
	if q.Limit > 0 {
		end = min(start+q.Limit, end)
	}
	rows = rows[start:end]
	if rows == nil {
		rows = []source.Record{}
	}
	res := source.Result{Rows: rows}
	if !q.NoCount {
		res.Total = total
	}
	return res, nil
}

func (s *Source) matches(r source.Record, q source.Query) bool {
	if q.Keys != nil {
		k, _ := source.NormalizeKey(s.Key(), r["id"])
		if !slices.Contains(q.Keys, k) {
			return false
		}
	}
	for _, c := range q.Conditions {
		v := phpval.String(r[c.Field])
		switch c.Op {
		case source.Eq:
			if v != phpval.String(c.Value) {
				return false
			}
		case source.In:
			if !slices.ContainsFunc(c.Values, func(x any) bool { return phpval.String(x) == v }) {
				return false
			}
		default:
			panic("memsource: unsupported op " + string(c.Op))
		}
	}
	if q.Search != nil && q.Search.Term != "" && len(q.Search.Fields) > 0 {
		term := strings.ToLower(q.Search.Term)
		if !slices.ContainsFunc(q.Search.Fields, func(f string) bool {
			return strings.Contains(strings.ToLower(phpval.String(r[f])), term)
		}) {
			return false
		}
	}
	return true
}

// compare orders numbers as numbers and anything else as strings.
func compare(a, b any) int {
	x, errA := strconv.ParseFloat(phpval.String(a), 64)
	y, errB := strconv.ParseFloat(phpval.String(b), 64)
	if errA == nil && errB == nil {
		return cmp.Compare(x, y)
	}
	return strings.Compare(phpval.String(a), phpval.String(b))
}

// Find returns the row with key.
func (s *Source) Find(_ context.Context, key string) (source.Record, error) {
	for _, r := range s.Rows {
		if k, _ := source.NormalizeKey(s.Key(), r["id"]); k == key {
			return maps.Clone(r), nil
		}
	}
	return nil, source.ErrNotFound
}

var errReadOnly = errors.New("memsource: read only")

// Create is not supported.
func (s *Source) Create(context.Context, source.Record) (string, error) { return "", errReadOnly }

// Update is not supported.
func (s *Source) Update(context.Context, string, source.Record) error { return errReadOnly }

// Delete is not supported.
func (s *Source) Delete(context.Context, []string) (int, error) { return 0, errReadOnly }
