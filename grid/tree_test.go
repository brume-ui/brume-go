package grid

import (
	"context"
	"net/url"
	"reflect"
	"strconv"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// node is a tree row: id, parent_id and position.
func node(id int64, parent any, position any) source.Record {
	return source.Record{"id": id, "parent_id": parent, "position": position, "name": "N" + strconv.FormatInt(id, 10)}
}

var intKey = source.Key{Field: "id", Integer: true}

func TestHierarchy(t *testing.T) {
	// Rows are given in sibling order, as treeRows reads them.
	type want struct {
		order   []string
		parents map[string]any // id → parent id, nil for a root
	}
	cases := []struct {
		name string
		rows []source.Record
		root any
		want want
	}{
		{
			// TreeViewTest tree_schema_lists_all_rows_depth_first_with_parent_meta: B(1) A(2),
			// B's children B2(1) B1(2), B2a under B2, A1 under A.
			name: "depth first, siblings in order",
			rows: []source.Record{node(2, nil, 1), node(5, 4, 1), node(4, 2, 1), node(1, nil, 2), node(3, 2, 2), node(6, 1, nil)},
			want: want{
				order:   []string{"2", "4", "5", "3", "1", "6"},
				parents: map[string]any{"2": nil, "4": "2", "5": "4", "3": "2", "1": nil, "6": "1"},
			},
		},
		{
			name: "an orphan is a root",
			rows: []source.Record{node(1, nil, 1), node(2, int64(999), 2), node(3, 1, 1)},
			want: want{
				order:   []string{"1", "3", "2"},
				parents: map[string]any{"1": nil, "2": nil, "3": "1"},
			},
		},
		{
			// orphans_are_shown_as_roots: P and Q point at each other, S at itself; Qc under Q.
			name: "cycles become roots",
			rows: []source.Record{node(1, int64(999), 1), node(3, int64(4), 3), node(4, int64(3), 4), node(5, int64(4), 1), node(6, int64(6), 5)},
			want: want{
				order:   []string{"1", "3", "4", "5", "6"},
				parents: map[string]any{"1": nil, "3": nil, "4": nil, "5": "4", "6": nil},
			},
		},
		{
			name: "a 3-cycle makes all three roots",
			rows: []source.Record{node(1, int64(3), 1), node(2, int64(1), 2), node(3, int64(2), 3), node(4, int64(2), 1)},
			want: want{
				order:   []string{"1", "2", "4", "3"},
				parents: map[string]any{"1": nil, "2": nil, "3": nil, "4": "2"},
			},
		},
		{
			name: "Root 0 matches a stored int64(0)",
			rows: []source.Record{node(1, int64(0), 1), node(2, int64(1), 1), node(3, int64(0), 2)},
			root: 0,
			want: want{order: []string{"1", "2", "3"}, parents: map[string]any{"1": nil, "2": "1", "3": nil}},
		},
		{
			name: "Root \"0\" matches a stored int64(0)",
			rows: []source.Record{node(1, int64(0), 1), node(2, int64(1), 1)},
			root: "0",
			want: want{order: []string{"1", "2"}, parents: map[string]any{"1": nil, "2": "1"}},
		},
		{
			name: "a repeated key is kept once, the first time",
			rows: []source.Record{node(1, nil, 1), node(2, int64(1), 1), node(2, nil, 9), node(1, nil, 1)},
			want: want{order: []string{"1", "2"}, parents: map[string]any{"1": nil, "2": "1"}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHierarchy(c.rows, intKey, "parent_id", "position", c.root)
			if got := h.order(); !reflect.DeepEqual(got, c.want.order) {
				t.Errorf("order %v, want %v", got, c.want.order)
			}
			for id, wp := range c.want.parents {
				p, ok := h.parent(id)
				if wp == nil && ok || wp != nil && (!ok || p != wp) {
					t.Errorf("parent(%s) = %q %v, want %v", id, p, ok, wp)
				}
			}
		})
	}

	// B(2) ─ B2(4) ─ B2a(5); B ─ B1(3); A(1) ─ A1(6)
	h := newHierarchy(cases[0].rows, intKey, "parent_id", "position", nil)
	if got := h.children(""); !reflect.DeepEqual(got, []string{"2", "1"}) {
		t.Errorf("roots %v", got)
	}
	if got := h.children("2"); !reflect.DeepEqual(got, []string{"4", "3"}) {
		t.Errorf("children(2) %v", got)
	}
	if got := h.children("5"); len(got) != 0 {
		t.Errorf("children of a leaf %v", got)
	}
	for id, d := range map[string]int{"2": 1, "4": 2, "5": 3, "3": 2, "1": 1, "6": 2} {
		if got := h.depth(id); got != d {
			t.Errorf("depth(%s) = %d, want %d", id, got, d)
		}
	}
	for id, ht := range map[string]int{"2": 3, "4": 2, "5": 1, "3": 1, "1": 2, "6": 1} {
		if got := h.height(id); got != ht {
			t.Errorf("height(%s) = %d, want %d", id, got, ht)
		}
	}
	for _, c := range []struct {
		id, ancestor string
		want         bool
	}{{"5", "2", true}, {"5", "4", true}, {"5", "5", true}, {"2", "5", false}, {"6", "2", false}, {"3", "4", false}} {
		if got := h.within(c.id, c.ancestor); got != c.want {
			t.Errorf("within(%s, %s) = %v", c.id, c.ancestor, got)
		}
	}
	if !h.has("5") || h.has("99") {
		t.Error("has")
	}
	if got := h.row("5")["name"]; got != "N5" {
		t.Errorf("row(5) %v", got)
	}
	if h.value("3") != 2 || h.value("6") != nil {
		t.Errorf("value(3) %v, value(6) %v", h.value("3"), h.value("6"))
	}

	// String keys: "007" stays "007".
	sk := source.Key{Field: "code"}
	hs := newHierarchy([]source.Record{
		{"code": "r", "parent_code": nil, "sort": int64(1)},
		{"code": "007", "parent_code": "r", "sort": int64(1)},
		{"code": "b", "parent_code": "r", "sort": int64(2)},
		{"code": "s", "parent_code": nil, "sort": int64(2)},
	}, sk, "parent_code", "sort", nil)
	if got := hs.order(); !reflect.DeepEqual(got, []string{"r", "007", "b", "s"}) {
		t.Errorf("string keys: order %v", got)
	}
	if p, _ := hs.parent("007"); p != "r" {
		t.Errorf("string keys: parent %q", p)
	}

	// Ruling G5c-P5 (testdata/laravel/README.md): on an integer key a stored parent "007" (a
	// string column) is row 7, where Laravel compares the text "007" with "7" and shows an orphan.
	hz := newHierarchy([]source.Record{
		{"id": int64(7), "parent_id": nil, "position": int64(1)},
		{"id": int64(8), "parent_id": "007", "position": int64(1)},
	}, intKey, "parent_id", "position", nil)
	if p, ok := hz.parent("8"); !ok || p != "7" {
		t.Errorf("zero-padded parent: parent(8) = %q, %v", p, ok)
	}
}

// treeGrid is a TreeView grid over rows, keyed by id, with a name column.
func treeGrid(src *fakeSource, opts TreeOptions) *Grid {
	g := New("Tree").Source(src)
	g.Column("name", "Name").Primary()
	g.TreeView("parent_id", "position", opts)
	return g
}

func envelopeWith(t *testing.T, g *Grid, env Env, rawQuery string) map[string]any {
	t.Helper()
	v, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	page, _, err := g.Envelope(context.Background(), env, g.ParseState(v))
	if err != nil {
		t.Fatalf("Envelope: %v", err)
	}
	contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": page}, "PageEnvelope")
	return decode(t, page)
}

func parentsOf(rows []map[string]any) []any {
	out := []any{}
	for _, r := range rows {
		out = append(out, r["_meta"].(map[string]any)["parent"])
	}
	return out
}

func namesOf(rows []map[string]any) []any {
	out := []any{}
	for _, r := range rows {
		out = append(out, r["name"])
	}
	return out
}

func TestTreeEnvelope(t *testing.T) {
	src := newFake(
		source.Record{"id": int64(2), "parent_id": nil, "position": int64(1), "name": "B"},
		source.Record{"id": int64(5), "parent_id": int64(4), "position": int64(1), "name": "B2a"},
		source.Record{"id": int64(4), "parent_id": int64(2), "position": int64(1), "name": "B2"},
		source.Record{"id": int64(1), "parent_id": nil, "position": int64(2), "name": "A"},
		source.Record{"id": int64(3), "parent_id": int64(2), "position": int64(2), "name": "B1"},
		source.Record{"id": int64(6), "parent_id": int64(1), "position": nil, "name": "A1"},
	)
	g := treeGrid(src, TreeOptions{MaxDepth: 3}).PerPage(2)
	page := envelopeWith(t, g, testEnv, "q=B&sort=-name&filter[x]=1&page=3&per_page=2")

	rows := rowsOf(page)
	if got, want := namesOf(rows), []any{"B", "B2", "B2a", "B1", "A", "A1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("names %v, want %v", got, want)
	}
	if got, want := parentsOf(rows), []any{nil, 2.0, 4.0, 2.0, nil, 1.0}; !reflect.DeepEqual(got, want) {
		t.Errorf("parents %v, want %v", got, want)
	}
	if got, want := page["pagination"], map[string]any{"page": 1.0, "perPage": 6.0, "total": 6.0, "lastPage": 1.0}; !reflect.DeepEqual(got, want) {
		t.Errorf("pagination %v", got)
	}
	if got, want := page["ordering"], map[string]any{"mode": "tree", "column": "position", "direction": "asc", "maxDepth": 3.0}; !reflect.DeepEqual(got, want) {
		t.Errorf("ordering %v", got)
	}
	if got := page["endpoints"].(map[string]any)["reorder"]; got != "/admin/orders/_brume/reorder" {
		t.Errorf("endpoints.reorder %v", got)
	}
	if got := page["actions"].(map[string]any)["batch"]; !reflect.DeepEqual(got, []any{}) {
		t.Errorf("batch actions %v", got)
	}
	// One query: the whole Source in sibling order, no search, filter, paging or count.
	if len(src.queries) != 1 {
		t.Fatalf("%d queries", len(src.queries))
	}
	want := source.Query{Sort: []source.Order{{Field: "position", NullsLast: true}, {Field: "id"}}, NoCount: true}
	if got := src.last(); !reflect.DeepEqual(got, want) {
		t.Errorf("query %+v, want %+v", got, want)
	}

	// Without update: no reorder endpoint, but the tree keeps its ordering.
	page = envelopeWith(t, treeGrid(src, TreeOptions{MaxDepth: 3}), Env{Locale: "en", BaseURL: "/admin/orders", Can: canOnly("view")}, "")
	if _, ok := page["endpoints"].(map[string]any)["reorder"]; ok {
		t.Errorf("reorder without update: %v", page["endpoints"])
	}
	if got := page["ordering"].(map[string]any)["mode"]; got != "tree" {
		t.Errorf("ordering without update %v", page["ordering"])
	}
	// Without a page URL there are no endpoints, and no ordering.
	page = envelopeWith(t, treeGrid(src, TreeOptions{}), Env{Locale: "en"}, "")
	if _, ok := page["ordering"]; ok {
		t.Errorf("ordering without endpoints: %v", page["ordering"])
	}

	// Without MaxDepth the key is left out; an empty tree is still one page.
	page = envelopeWith(t, treeGrid(newFake(), TreeOptions{}), testEnv, "")
	if got, want := page["ordering"], map[string]any{"mode": "tree", "column": "position", "direction": "asc"}; !reflect.DeepEqual(got, want) {
		t.Errorf("plain ordering %v", got)
	}
	if got, want := page["pagination"], map[string]any{"page": 1.0, "perPage": 1.0, "total": 0.0, "lastPage": 1.0}; !reflect.DeepEqual(got, want) {
		t.Errorf("empty pagination %v", got)
	}
	if got := page["rows"]; !reflect.DeepEqual(got, []any{}) {
		t.Errorf("empty rows %v", got)
	}
}

func TestTreeEnvelopeStringKeys(t *testing.T) {
	src := &fakeSource{key: source.Key{Field: "code"}, deleteN: -1, rows: []source.Record{
		{"code": "r", "parent_code": nil, "sort": int64(1), "name": "R"},
		{"code": "007", "parent_code": "r", "sort": int64(1), "name": "007"},
		{"code": "b", "parent_code": "r", "sort": int64(2), "name": "B"},
		{"code": "s", "parent_code": nil, "sort": int64(2), "name": "S"},
	}}
	g := New("Codes").Source(src)
	g.Column("name", "Name")
	g.TreeView("parent_code", "sort", TreeOptions{})
	rows := rowsOf(envelopeWith(t, g, testEnv, ""))
	ids := []any{}
	for _, r := range rows {
		ids = append(ids, r["id"])
	}
	if want := []any{"r", "007", "b", "s"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids %v", ids)
	}
	if got, want := parentsOf(rows), []any{nil, "r", "r", nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("parents %v", got)
	}
}

// TestTreeRootValueEnvelope is the envelope half of Review Focus 2: with Root 0, a root stored as
// 0, an orphan (parent 99) and a two-row cycle all show as roots with _meta.parent null.
func TestTreeRootValueEnvelope(t *testing.T) {
	src := newFake(
		source.Record{"id": int64(1), "parent_id": int64(0), "position": int64(1), "name": "R"},
		source.Record{"id": int64(2), "parent_id": int64(1), "position": int64(1), "name": "C"},
		source.Record{"id": int64(3), "parent_id": int64(99), "position": int64(2), "name": "Orphan"},
		source.Record{"id": int64(4), "parent_id": int64(5), "position": int64(3), "name": "P"},
		source.Record{"id": int64(5), "parent_id": int64(4), "position": int64(4), "name": "Q"},
	)
	rows := rowsOf(envelopeWith(t, treeGrid(src, TreeOptions{Root: 0}), testEnv, ""))
	if got, want := namesOf(rows), []any{"R", "C", "Orphan", "P", "Q"}; !reflect.DeepEqual(got, want) {
		t.Errorf("names %v", got)
	}
	if got, want := parentsOf(rows), []any{nil, 1.0, nil, nil, nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("parents %v", got)
	}
	// Without Root, a stored 0 is an orphan: still a root.
	rows = rowsOf(envelopeWith(t, treeGrid(src, TreeOptions{}), testEnv, ""))
	if got, want := parentsOf(rows), []any{nil, 1.0, nil, nil, nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("no Root: parents %v", got)
	}
}

func TestTreeRowsCached(t *testing.T) {
	src := newFake(node(1, nil, 1))
	g := treeGrid(src, TreeOptions{})
	ctx := context.Background()
	h1, err := g.treeRows(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	h2, _ := g.treeRows(ctx, false)
	if h1 != h2 || len(src.queries) != 1 {
		t.Errorf("unlocked reads are cached per grid: %d queries", len(src.queries))
	}
	// A locked read always goes to the Source.
	if _, err := g.treeRows(ctx, true); err != nil {
		t.Fatal(err)
	}
	if len(src.queries) != 2 || !src.last().Lock || !src.last().NoCount {
		t.Errorf("locked read %+v", src.last())
	}
	// A row whose key cannot be a row id is an error.
	bad := treeGrid(newFake(source.Record{"id": "x", "parent_id": nil}), TreeOptions{})
	if _, err := bad.treeRows(ctx, false); err == nil {
		t.Error("a bad key reads without error")
	}
}
