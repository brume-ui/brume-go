package grid

import (
	"net/url"
	"reflect"
	"testing"

	"github.com/brume-ui/brume-go/source"
)

func stateGrid() *Grid {
	g := New("Orders").Source(newFake())
	g.Column("number", "Number")
	g.Column("amount", "Amount").Sortable()
	g.QuickSearch("", "number")
	return g
}

func TestStateParsing(t *testing.T) {
	cases := []struct {
		query string
		want  State
	}{
		{"", State{Page: 1, PerPage: 20}},
		{"page=2", State{Page: 2, PerPage: 20}},
		{"page=0", State{Page: 1, PerPage: 20}},
		{"page=-1", State{Page: 1, PerPage: 20}},
		{"page=abc", State{Page: 1, PerPage: 20}},
		{"page=1e3", State{Page: 1, PerPage: 20}},
		{"page=01", State{Page: 1, PerPage: 20}},
		{"page=999999999", State{Page: 999999999, PerPage: 20}},
		{"page=1234567890123", State{Page: 123456789, PerPage: 20}},
		{"page=9999999999", State{Page: 999999999, PerPage: 20}},
		{"page=1&page=3", State{Page: 3, PerPage: 20}},
		{"per_page=50", State{Page: 1, PerPage: 50}},
		{"per_page=30", State{Page: 1, PerPage: 20}},
		{"per_page=050", State{Page: 1, PerPage: 20}},
		{"per_page=abc", State{Page: 1, PerPage: 20}},
		{"sort=amount", State{Page: 1, PerPage: 20, Sort: &source.Order{Field: "amount"}}},
		{"sort=-amount", State{Page: 1, PerPage: 20, Sort: &source.Order{Field: "amount", Desc: true}}},
		{"sort=number", State{Page: 1, PerPage: 20}},
		{"sort=-", State{Page: 1, PerPage: 20}},
		{"sort=", State{Page: 1, PerPage: 20}},
		{"q=%20abc%20", State{Page: 1, PerPage: 20, Q: "abc"}},
		{"q=a%20b", State{Page: 1, PerPage: 20, Q: "a b"}},
		{"q=%E3%80%80%E3%80%80", State{Page: 1, PerPage: 20}},
		{"q=%E3%80%80x%E3%80%80", State{Page: 1, PerPage: 20, Q: "x"}},
	}
	g := stateGrid()
	for _, c := range cases {
		v, err := url.ParseQuery(c.query)
		if err != nil {
			t.Fatal(err)
		}
		got := g.ParseState(v)
		got.Filters = nil
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("?%s: got %+v (sort %+v), want %+v (sort %+v)", c.query, got, got.Sort, c.want, c.want.Sort)
		}
	}
}

func TestQuickSearchReadOnlyWhenDeclared(t *testing.T) {
	g := New("Orders").Source(newFake())
	g.Column("number", "Number")
	if st := g.ParseState(url.Values{"q": {"abc"}}); st.Q != "" {
		t.Errorf("q read without QuickSearch: %q", st.Q)
	}
}

func TestPerPageOptionsMerged(t *testing.T) {
	cases := []struct {
		g    *Grid
		def  int
		want []int
	}{
		{New("x"), 20, []int{10, 20, 50, 100}},
		{New("x").PerPage(15, 50, 100), 15, []int{15, 50, 100}},
		{New("x").PerPage(25), 25, []int{10, 20, 25, 50, 100}},
		{New("x").PerPage(20, 100, 20, 10), 20, []int{10, 20, 100}},
	}
	for i, c := range cases {
		if got := c.g.perPageChoices(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%d: choices %v, want %v", i, got, c.want)
		}
		if c.g.perPage != c.def {
			t.Errorf("%d: default %d, want %d", i, c.g.perPage, c.def)
		}
	}
	g := New("x").PerPage(15, 50, 100)
	if st := g.ParseState(url.Values{"per_page": {"20"}}); st.PerPage != 15 {
		t.Errorf("per_page outside the options: %d, want the default 15", st.PerPage)
	}
	if st := g.ParseState(url.Values{"per_page": {"100"}}); st.PerPage != 100 {
		t.Errorf("per_page 100: %d", st.PerPage)
	}
}
