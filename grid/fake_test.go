package grid

import (
	"context"

	"github.com/brume-ui/brume-go/source"
)

// fakeSource is a source.DataSource that records every Query it receives and answers it from
// canned rows: Total is len(rows), Rows the [Offset, Offset+Limit) slice of them.
type fakeSource struct {
	key     source.Key
	rows    []source.Record
	queries []source.Query
}

func newFake(rows ...source.Record) *fakeSource {
	return &fakeSource{key: source.Key{Field: "id", Integer: true}, rows: rows}
}

func (f *fakeSource) Key() source.Key { return f.key }

func (f *fakeSource) Query(_ context.Context, q source.Query) (source.Result, error) {
	f.queries = append(f.queries, q)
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

func (f *fakeSource) Update(context.Context, string, source.Record) error { return nil }

func (f *fakeSource) Delete(context.Context, []string) (int, error) { return 0, nil }
