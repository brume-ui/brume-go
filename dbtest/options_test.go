package dbtest

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// An option source's search goes through sqlsource's ILike search: LIKE wildcards in the term
// are matched literally on every dialect, the order is label then key, and a lookup answers in
// the requested order.
func TestOptionsSearchEscapesWildcards(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		seed(t, db, d, item{name: "a%b", code: "x"}, item{name: "a_b"}, item{name: "a!b"}, item{name: "axb", code: "%"}, item{name: "AXB"})
		s := sqlsource.New(db, d, "items")
		opts := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) { return s, nil }, "name").
			Search("name", "code")
		set, err := opts.Open(context.Background(), source.OptionContext{})
		if err != nil {
			t.Fatal(err)
		}
		for term, want := range map[string][]string{
			"%":  {"1:a%b", "4:axb"},
			"_":  {"2:a_b"},
			"!":  {"3:a!b"},
			"a%": {"1:a%b"},
		} {
			items, more, err := set.Page(context.Background(), term, 1, 20)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, it := range items {
				got = append(got, it.Value+":"+it.Label)
			}
			if !slices.Equal(got, want) || more {
				t.Errorf("search %q = %v (more %v); want %v", term, got, more, want)
			}
		}
		items, err := set.Lookup(context.Background(), []string{"4", "9", "2"})
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 2 || items[0].Value != "4" || items[1].Value != "2" {
			t.Errorf("lookup %v", items)
		}
	})
}
