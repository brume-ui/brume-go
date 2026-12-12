package grid

import (
	"context"
	"strings"

	"github.com/brume-ui/brume-go/source"
)

// fakeSource is a source.DataSource that records every Query it receives and answers it from
// canned rows: Total is len(rows), Rows the [Offset, Offset+Limit) slice of them. A Query with
// Keys returns the rows whose normalized key is among them (ignoring case when foldKeys, as a
// case-insensitive collation would), minus those outScope hides. Delete records its keys and
// removes deleteN rows (all of them when deleteN < 0). Update records its key and values and
// writes them into the row, or answers updateErr (ErrNotFound for a key outside the rows).
type fakeSource struct {
	key       source.Key
	rows      []source.Record
	queries   []source.Query
	outScope  map[string]bool
	foldKeys  bool
	deleted   [][]string
	deleteN   int
	updates   []update
	updateErr error
	queryErr  func(q source.Query) error // when set, an error it returns answers the Query
}

type update struct {
	key    string
	values source.Record
}

func newFake(rows ...source.Record) *fakeSource {
	return &fakeSource{key: source.Key{Field: "id", Integer: true}, rows: rows, deleteN: -1}
}

func (f *fakeSource) Key() source.Key { return f.key }

func (f *fakeSource) Query(_ context.Context, q source.Query) (source.Result, error) {
	f.queries = append(f.queries, q)
	if f.queryErr != nil {
		if err := f.queryErr(q); err != nil {
			return source.Result{}, err
		}
	}
	if q.Keys != nil {
		var out []source.Record
		for _, r := range f.rows {
			k, _ := source.NormalizeKey(f.key, r[f.key.Field])
			if f.outScope[k] {
				continue
			}
			for _, want := range q.Keys {
				if k == want || f.foldKeys && strings.EqualFold(k, want) {
					out = append(out, r)
					break
				}
			}
		}
		return source.Result{Rows: out}, nil
	}
	start := min(q.Offset, len(f.rows))
	end := len(f.rows)
	if q.Limit > 0 {
		end = min(start+q.Limit, end)
	}
	return source.Result{Rows: f.rows[start:end], Total: len(f.rows)}, nil
}

func (f *fakeSource) last() source.Query { return f.queries[len(f.queries)-1] }

func (f *fakeSource) Find(context.Context, string) (source.Record, error) {
	return nil, source.ErrNotFound
}

func (f *fakeSource) Create(context.Context, source.Record) (string, error) { return "", nil }

func (f *fakeSource) Update(_ context.Context, key string, values source.Record) error {
	f.updates = append(f.updates, update{key, values})
	if f.updateErr != nil {
		return f.updateErr
	}
	for _, r := range f.rows {
		if k, _ := source.NormalizeKey(f.key, r[f.key.Field]); k == key && !f.outScope[k] {
			for field, v := range values {
				r[field] = v
			}
			return nil
		}
	}
	return source.ErrNotFound
}

func (f *fakeSource) Delete(_ context.Context, keys []string) (int, error) {
	f.deleted = append(f.deleted, keys)
	if f.deleteN < 0 {
		return len(keys), nil
	}
	return f.deleteN, nil
}
