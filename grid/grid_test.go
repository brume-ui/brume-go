package grid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

var testEnv = Env{Locale: "en", BaseURL: "/admin/orders"}

// envelope parses rawQuery, builds the envelope and returns it as decoded JSON, after checking
// it against the schema.
func envelope(t *testing.T, g *Grid, rawQuery string) (map[string]any, int) {
	t.Helper()
	v, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	page, lastPage, err := g.Envelope(context.Background(), testEnv, g.ParseState(v))
	if err != nil {
		t.Fatalf("Envelope: %v", err)
	}
	contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": page}, "PageEnvelope")
	return decode(t, page), lastPage
}

func decode(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func rowsOf(page map[string]any) []map[string]any {
	var out []map[string]any
	for _, r := range page["rows"].([]any) {
		out = append(out, r.(map[string]any))
	}
	return out
}

func TestUnknownSortAndFilterNeverReachQuery(t *testing.T) {
	src := newFake(source.Record{"id": int64(1), "number": "A1"})
	g := New("Orders").Source(src)
	g.Column("number", "Number")
	g.Column("amount", "Amount").Sortable()
	for _, q := range []string{"sort=password", "sort=-id%3Bdrop", "sort=id%3Bdrop", "sort=-password", "q=x", "filter[secret]=1", "sort=number"} {
		page, _ := envelope(t, g, q)
		got := src.last()
		if got.Search != nil || len(got.Conditions) != 0 {
			t.Errorf("?%s reached the query: %+v", q, got)
		}
		if want := []source.Order{{Field: "id"}}; !reflect.DeepEqual(got.Sort, want) {
			t.Errorf("?%s: sort %+v, want %+v", q, got.Sort, want)
		}
		query := page["query"].(map[string]any)
		if _, ok := query["sort"]; ok {
			t.Errorf("?%s: query.sort echoed %v", q, query["sort"])
		}
		if _, ok := query["q"]; ok {
			t.Errorf("?%s: query.q echoed", q)
		}
	}
}

func TestQuickSearchReachesQuery(t *testing.T) {
	src := newFake(source.Record{"id": int64(1), "number": "A1"})
	g := New("Orders").Source(src)
	g.Column("number", "Number")
	g.QuickSearch("Number or customer", "number", "customer")
	page, _ := envelope(t, g, "q=%E3%80%80A%201%20")
	if want := (&source.Search{Term: "A 1", Fields: []string{"number", "customer"}}); !reflect.DeepEqual(src.last().Search, want) {
		t.Errorf("search %+v, want %+v", src.last().Search, want)
	}
	if got := page["query"].(map[string]any)["q"]; got != "A 1" {
		t.Errorf("query.q %v", got)
	}
	if got := page["quickSearch"]; !reflect.DeepEqual(got, map[string]any{"placeholder": "Number or customer"}) {
		t.Errorf("quickSearch %v", got)
	}
	chips := page["appliedFilters"].([]any)
	if want := []any{map[string]any{"key": "q", "label": "Search", "display": "A 1"}}; !reflect.DeepEqual(chips, want) {
		t.Errorf("chips %v, want %v", chips, want)
	}
}

func TestDefaultSortAppliedNotEchoed(t *testing.T) {
	src := newFake(source.Record{"id": int64(1), "created_at": "x"})
	g := New("Orders").Source(src).DefaultSort("created_at", true)
	g.Column("created_at", "Created").Sortable()
	g.Column("amount", "Amount").Sortable()

	page, _ := envelope(t, g, "")
	if want := []source.Order{{Field: "created_at", Desc: true}, {Field: "id"}}; !reflect.DeepEqual(src.last().Sort, want) {
		t.Errorf("sort %+v, want %+v", src.last().Sort, want)
	}
	if _, ok := page["query"].(map[string]any)["sort"]; ok {
		t.Errorf("defaultSort echoed: %v", page["query"])
	}

	page, _ = envelope(t, g, "sort=amount")
	if want := []source.Order{{Field: "amount"}, {Field: "id"}}; !reflect.DeepEqual(src.last().Sort, want) {
		t.Errorf("asked sort %+v, want %+v", src.last().Sort, want)
	}
	if got := page["query"].(map[string]any)["sort"]; !reflect.DeepEqual(got, map[string]any{"key": "amount", "direction": "asc"}) {
		t.Errorf("query.sort %v", got)
	}
}

func TestSortAddsKeyTiebreaker(t *testing.T) {
	src := newFake(source.Record{"id": int64(1)})
	g := New("Orders").Source(src)
	g.Column("id", "ID").Sortable()
	g.Column("amount", "Amount").Sortable()

	envelope(t, g, "sort=-amount")
	if want := []source.Order{{Field: "amount", Desc: true}, {Field: "id"}}; !reflect.DeepEqual(src.last().Sort, want) {
		t.Errorf("sort %+v, want %+v", src.last().Sort, want)
	}
	page, _ := envelope(t, g, "sort=-id")
	if want := []source.Order{{Field: "id", Desc: true}}; !reflect.DeepEqual(src.last().Sort, want) {
		t.Errorf("sort by key %+v, want %+v", src.last().Sort, want)
	}
	if got := page["query"].(map[string]any)["sort"]; !reflect.DeepEqual(got, map[string]any{"key": "id", "direction": "desc"}) {
		t.Errorf("query.sort %v", got)
	}
}

func TestPagingAndLastPage(t *testing.T) {
	var rows []source.Record
	for i := 1; i <= 45; i++ {
		rows = append(rows, source.Record{"id": int64(i)})
	}
	src := newFake(rows...)
	g := New("Orders").Source(src)
	g.Column("id", "ID")

	page, last := envelope(t, g, "page=2")
	if got := src.last(); got.Offset != 20 || got.Limit != 20 || got.NoCount {
		t.Errorf("query %+v", got)
	}
	if want := map[string]any{"page": 2.0, "perPage": 20.0, "total": 45.0, "lastPage": 3.0}; !reflect.DeepEqual(page["pagination"], want) || last != 3 {
		t.Errorf("pagination %v (last %d)", page["pagination"], last)
	}
	if n := len(rowsOf(page)); n != 20 {
		t.Errorf("%d rows", n)
	}

	// Past the end: the last page is answered and reported.
	page, last = envelope(t, g, "page=9")
	if last != 3 || page["pagination"].(map[string]any)["page"] != 3.0 || len(rowsOf(page)) != 5 {
		t.Errorf("past the end: last %d, pagination %v, %d rows", last, page["pagination"], len(rowsOf(page)))
	}

	// No rows: lastPage is 1.
	g = New("Empty").Source(newFake())
	g.Column("id", "ID")
	page, last = envelope(t, g, "page=4")
	if want := map[string]any{"page": 1.0, "perPage": 20.0, "total": 0.0, "lastPage": 1.0}; !reflect.DeepEqual(page["pagination"], want) || last != 1 {
		t.Errorf("empty pagination %v (last %d)", page["pagination"], last)
	}
	if rows, ok := page["rows"].([]any); !ok || len(rows) != 0 {
		t.Errorf("empty rows %#v", page["rows"])
	}
}

func TestEnvelopeShape(t *testing.T) {
	g := New("Orders").ID("admin/orders").Source(newFake(source.Record{"id": int64(7), "number": "A7"}))
	g.Column("number", "Number")
	page, _ := envelope(t, g, "")
	want := map[string]any{
		"type":           "list",
		"title":          "Orders",
		"gridId":         "admin/orders",
		"columns":        []any{map[string]any{"key": "number", "label": "Number"}},
		"rows":           []any{map[string]any{"id": 7.0, "number": "A7"}},
		"pagination":     map[string]any{"page": 1.0, "perPage": 20.0, "total": 1.0, "lastPage": 1.0},
		"query":          map[string]any{"perPage": 20.0, "filters": map[string]any{}},
		"perPageOptions": []any{10.0, 20.0, 50.0, 100.0},
		"appliedFilters": []any{},
		"actions":        map[string]any{"row": []any{}, "batch": []any{}, "tools": []any{}},
		"endpoints": map[string]any{"action": "/admin/orders/_brume/actions/{action}", "cell": "/admin/orders/_brume/cells/{id}",
			"options": "/admin/orders/_brume/options/{source}"},
	}
	if !reflect.DeepEqual(page, want) {
		got, _ := json.Marshal(page)
		exp, _ := json.Marshal(want)
		t.Errorf("envelope\n got %s\nwant %s", got, exp)
	}
}

func TestValueNormalization(t *testing.T) {
	taipei := time.FixedZone("Asia/Taipei", 8*3600)
	src := newFake(source.Record{
		"id":       int64(1),
		"at":       time.Date(2026, 12, 12, 10, 0, 0, 0, taipei),
		"utc":      time.Date(2026, 12, 1, 2, 3, 4, 0, time.UTC),
		"blob":     []byte("bytes"),
		"flag":     true,
		"plain":    false,
		"stringer": stringer("S"),
		"tags":     []any{true, false, "x"},
	})
	g := New("Orders").Source(src)
	g.Column("at", "At")
	g.Column("utc", "UTC")
	g.Column("blob", "Blob")
	g.Column("flag", "Flag").Label("success", LabelOption{Value: "1", Label: "Yes"}, LabelOption{Value: "0", Label: "No", Tone: "neutral"})
	g.Column("plain", "Plain")
	g.Column("stringer", "Stringer")
	g.Column("tags", "Tags").Label("info")
	row := rowsOf(decodeEnvelope(t, g))[0]
	want := map[string]any{
		"id": 1.0, "at": "2026-12-12T10:00:00+08:00", "utc": "2026-12-01T02:03:04+00:00", "blob": "bytes",
		"flag": 1.0, "plain": false, "stringer": "S", "tags": []any{1.0, 0.0, "x"},
	}
	if !reflect.DeepEqual(row, want) {
		t.Errorf("row\n got %v\nwant %v", row, want)
	}
}

type stringer string

func (s stringer) String() string { return string(s) }

func decodeEnvelope(t *testing.T, g *Grid) map[string]any {
	t.Helper()
	page, _ := envelope(t, g, "")
	return page
}

func TestRowIdLastAndNotOverridable(t *testing.T) {
	// The id column's raw "005" is replaced by row.id, written last from NormalizeKey.
	src := newFake(source.Record{"id": "005", "name": "A"})
	g := New("Orders").Source(src)
	g.Column("id", "ID").Badge("info")
	g.Column("name", "Name")
	row := rowsOf(decodeEnvelope(t, g))[0]
	if row["id"] != 5.0 {
		t.Errorf("row.id %#v, want the number 5", row["id"])
	}

	// A string key stays a string; the raw scanned value is normalized.
	src = newFake(source.Record{"code": "P-1", "name": "A"})
	src.key = source.Key{Field: "code"}
	g = New("Products").Source(src)
	g.Column("name", "Name")
	if row := rowsOf(decodeEnvelope(t, g))[0]; row["id"] != "P-1" {
		t.Errorf("string row.id %#v", row["id"])
	}

	// A row without a usable key is an error, not a row without an id.
	src = newFake(source.Record{"name": "A"})
	g = New("Orders").Source(src)
	g.Column("name", "Name")
	if _, _, err := g.Envelope(context.Background(), testEnv, g.ParseState(nil)); err == nil {
		t.Error("a row without a key built an envelope")
	}
}

func TestIdColumnKeepsRowId(t *testing.T) {
	// As Laravel's Column::assertKeepsRowId: these would replace the id every action and edit
	// sends back, so they panic on the column keyed "id".
	cases := map[string]func(c *Column){
		"Display":      func(c *Column) { c.Display(func(v any, _ source.Record) any { return "#99" }) },
		"Label":        func(c *Column) { c.Label("info") },
		"Image":        func(c *Column) { c.Image(0, 0) },
		"Downloadable": func(c *Column) { c.Downloadable() },
		"Table":        func(c *Column) { c.Table(TableColumn{Key: "a", Label: "A"}) },
	}
	for name, fn := range cases {
		func() {
			defer func() {
				r := recover()
				if r == nil || !strings.Contains(fmt.Sprint(r), "row.id") {
					t.Errorf("%s on the id column: recovered %v", name, r)
				}
			}()
			fn(New("x").Column("id", "ID"))
		}()
	}
	// Other columns, and displays that keep the value, are fine.
	New("x").Column("no", "No").Display(func(v any, _ source.Record) any { return v })
	New("x").Column("id", "ID").Copyable()
}

func TestLabelOptionsAlwaysObject(t *testing.T) {
	g := New("Products").Source(newFake(source.Record{"id": int64(1), "is_bundle": false}))
	g.Column("is_bundle", "Bundle").Label("accent", LabelOption{Value: "0", Label: "單品"}, LabelOption{Value: "1", Label: "組合"})
	g.Column("plain", "Plain").Label("")
	page, _ := envelope(t, g, "")
	raw, _ := json.Marshal(page["columns"])
	if want := `"display":{"options":{"0":{"label":"單品","tone":"accent"},"1":{"label":"組合","tone":"accent"}},"type":"label"}`; !strings.Contains(string(raw), want) {
		t.Errorf("columns %s\nwant %s", raw, want)
	}
	if want := `"display":{"tone":"neutral","type":"label"}`; !strings.Contains(string(raw), want) {
		t.Errorf("columns %s\nwant %s", raw, want)
	}
	if got := rowsOf(page)[0]["is_bundle"]; got != 0.0 {
		t.Errorf("bool under a label: %#v", got)
	}
}

func TestGridEnvelopeValidates(t *testing.T) {
	src := newFake(source.Record{
		"id": int64(1), "number": "A1", "status": "paid", "count": int64(3), "site": "https://example.com",
		"pic": []any{"https://example.com/a.png", "javascript:alert(1)"}, "note": "long text", "done": 40,
		"code": "QR", "token": "abc", "file": map[string]any{"url": "/f.pdf", "name": "F"}, "detail": "d", "more": "m",
		"items": []source.Record{{"sku": "S1", "qty": int64(2), "secret": "x"}}, "custom": "c", "amount": 12.5,
	})
	g := New("Orders").ID("admin/orders").Description("All orders").Source(src).
		PerPage(15, 50, 100).DefaultSort("number", false).QuickSearch("", "number").Empty("No orders", "Create one.")
	g.Column("number", "Number").Primary().Hideable(false).Sortable().Width("12rem").Fixed("left")
	g.Column("status", "Status").Label("neutral", LabelOption{Value: "paid", Label: "Paid", Tone: "success"})
	g.Column("count", "Count").Badge("info").Numeric()
	g.Column("site", "Site").Link(func(r source.Record) string { return r["site"].(string) }, true)
	g.Column("button", "Open").Button(func(source.Record) string { return "javascript:alert(1)" })
	g.Column("pic", "Picture").Image(40, 40)
	g.Column("note", "Note").Limit(5).Hidden()
	g.Column("done", "Done").Progress(100)
	g.Column("code", "Code").QRCode(120)
	g.Column("token", "Token").Copyable()
	g.Column("file", "File").Downloadable()
	g.Column("detail", "Detail").Expand("Show", func(source.Record) Content { return TextContent("hello") })
	g.Column("more", "More").Modal("Details", "Open", func(source.Record) Content {
		return TableContent([]TableColumn{{Key: "a", Label: "A"}}, []source.Record{{"a": 1, "b": 2}})
	})
	g.Column("items", "Items").Table(TableColumn{Key: "sku", Label: "SKU"}, TableColumn{Key: "qty", Label: "Qty"})
	g.Column("custom", "Custom").Component("my-cell", map[string]any{"tone": "success"})
	g.Column("amount", "Amount").Display(func(v any, _ source.Record) any { return "$12.50" }).Fixed("right")

	page, _ := envelope(t, g, "q=A")
	row := rowsOf(page)[0]
	meta := row["_meta"].(map[string]any)
	if want := map[string]any{"site": "https://example.com"}; !reflect.DeepEqual(meta["href"], want) {
		t.Errorf("_meta.href %v (the javascript: button must have none)", meta["href"])
	}
	content := meta["content"].(map[string]any)
	if !reflect.DeepEqual(content["detail"], map[string]any{"type": "text", "text": "hello"}) {
		t.Errorf("expand content %v", content["detail"])
	}
	if want := map[string]any{"type": "table", "columns": []any{map[string]any{"key": "a", "label": "A"}}, "rows": []any{map[string]any{"a": 1.0}}}; !reflect.DeepEqual(content["more"], want) {
		t.Errorf("modal content %v", content["more"])
	}
	if want := []any{"https://example.com/a.png"}; !reflect.DeepEqual(row["pic"], want) {
		t.Errorf("image list %v", row["pic"])
	}
	if want := []any{map[string]any{"sku": "S1", "qty": 2.0}}; !reflect.DeepEqual(row["items"], want) {
		t.Errorf("table rows %v", row["items"])
	}
	if row["amount"] != "$12.50" {
		t.Errorf("display closure %v", row["amount"])
	}
	if page["description"] != "All orders" || !reflect.DeepEqual(page["empty"], map[string]any{"title": "No orders", "description": "Create one."}) {
		t.Errorf("description/empty %v %v", page["description"], page["empty"])
	}
	if !reflect.DeepEqual(page["quickSearch"], map[string]any{}) {
		t.Errorf("quickSearch without placeholder %v", page["quickSearch"])
	}
	first := page["columns"].([]any)[0].(map[string]any)
	if want := map[string]any{"key": "number", "label": "Number", "width": "12rem", "sortable": true, "hideable": false, "primary": true, "fixed": "left"}; !reflect.DeepEqual(first, want) {
		t.Errorf("column %v", first)
	}
}

func TestNoMetaWhenEmpty(t *testing.T) {
	g := New("Orders").Source(newFake(source.Record{"id": int64(1), "site": ""}))
	g.Column("site", "Site").Link(func(source.Record) string { return "" }, false)
	g.Column("detail", "Detail").Expand("", func(source.Record) Content { return Content{} })
	if row := rowsOf(decodeEnvelope(t, g))[0]; row["_meta"] != nil {
		t.Errorf("_meta %v", row["_meta"])
	}
}

func TestDeclarationMistakesPanic(t *testing.T) {
	cases := map[string]func(){
		"two displays":  func() { New("x").Column("a", "A").Badge("info").Copyable() },
		"unknown tone":  func() { New("x").Column("a", "A").Badge("pink") },
		"_meta key":     func() { New("x").Column("_meta", "M") },
		"duplicate key": func() { g := New("x"); g.Column("a", "A"); g.Column("a", "B") },
		"limit 0":       func() { New("x").Column("a", "A").Limit(0) },
		"bad fixed":     func() { New("x").Column("a", "A").Fixed("middle") },
		"no fields":     func() { New("x").QuickSearch("") },
		"per page 0":    func() { New("x").PerPage(10, 0) },
	}
	for name, fn := range cases {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			fn()
		}()
	}
}
