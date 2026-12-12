package grid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// filterGrid is a grid over one row with the filters fn declares.
func filterGrid(fn func(f *Filters)) (*Grid, *fakeSource) {
	src := newFake(source.Record{"id": int64(1), "number": "A1"})
	g := New("Orders").Source(src).Filters(fn)
	g.Column("number", "Number")
	return g, src
}

// envelopeIn is envelope with the request's locale.
func envelopeIn(t *testing.T, g *Grid, locale, rawQuery string) map[string]any {
	t.Helper()
	v, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	env := testEnv
	env.Locale = locale
	page, _, err := g.Envelope(context.Background(), env, g.ParseState(v))
	if err != nil {
		t.Fatalf("Envelope: %v", err)
	}
	contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": page}, "PageEnvelope")
	return decode(t, page)
}

func strp(s string) *string { return &s }

func queryFilters(page map[string]any) map[string]any {
	return page["query"].(map[string]any)["filters"].(map[string]any)
}

var abOptions = []Option{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Beta"}}

func TestFilterQueryMapping(t *testing.T) {
	cases := []struct {
		name  string
		build func(f *Filters)
		query string
		want  source.Condition
		echo  any
	}{
		{"equal", func(f *Filters) { f.Equal("status", "Status") }, "filter[status]=paid",
			source.Condition{Field: "status", Op: source.Eq, Value: "paid"}, "paid"},
		{"equal column", func(f *Filters) { f.Equal("stage", "Stage").Column("status") }, "filter[stage]=%20paid%20",
			source.Condition{Field: "status", Op: source.Eq, Value: "paid"}, "paid"},
		{"equal select", func(f *Filters) { f.Equal("s", "S").Select(abOptions...) }, "filter[s]=b",
			source.Condition{Field: "s", Op: source.Eq, Value: "b"}, "b"},
		{"equal multipleSelect", func(f *Filters) { f.Equal("s", "S").MultipleSelect(abOptions...) }, "filter[s][]=a&filter[s][]=b&filter[s][]=a",
			source.Condition{Field: "s", Op: source.In, Values: []any{"a", "b"}}, []any{"a", "b"}},
		{"equal datetime", func(f *Filters) { f.Equal("at", "At").DateInput(true) }, "filter[at]=2026-01-02T09:30",
			source.Condition{Field: "at", Op: source.Eq, Value: "2026-01-02 09:30:00"}, "2026-01-02T09:30"},
		{"notEqual", func(f *Filters) { f.NotEqual("s", "S") }, "filter[s]=x",
			source.Condition{Field: "s", Op: source.Ne, Value: "x"}, "x"},
		{"notEqual checkbox", func(f *Filters) { f.NotEqual("s", "S").Checkbox(abOptions...) }, "filter[s]=a",
			source.Condition{Field: "s", Op: source.NotIn, Values: []any{"a"}}, []any{"a"}},
		{"like", func(f *Filters) { f.Like("n", "N") }, "filter[n]=ab",
			source.Condition{Field: "n", Op: source.Like, Value: "ab"}, "ab"},
		{"ilike", func(f *Filters) { f.ILike("n", "N") }, "filter[n]=ab",
			source.Condition{Field: "n", Op: source.ILike, Value: "ab"}, "ab"},
		{"startsWith", func(f *Filters) { f.StartsWith("n", "N") }, "filter[n]=ab",
			source.Condition{Field: "n", Op: source.StartsWith, Value: "ab"}, "ab"},
		{"endsWith", func(f *Filters) { f.EndsWith("n", "N") }, "filter[n]=ab",
			source.Condition{Field: "n", Op: source.EndsWith, Value: "ab"}, "ab"},
		{"gt", func(f *Filters) { f.Gt("a", "A").Number() }, "filter[a]=10",
			source.Condition{Field: "a", Op: source.Gt, Value: "10"}, "10"},
		{"lt", func(f *Filters) { f.Lt("a", "A") }, "filter[a]=10",
			source.Condition{Field: "a", Op: source.Lt, Value: "10"}, "10"},
		{"ngt", func(f *Filters) { f.Ngt("a", "A") }, "filter[a]=10",
			source.Condition{Field: "a", Op: source.Lte, Value: "10"}, "10"},
		{"nlt", func(f *Filters) { f.Nlt("a", "A") }, "filter[a]=10",
			source.Condition{Field: "a", Op: source.Gte, Value: "10"}, "10"},
		{"in", func(f *Filters) { f.In("c", "C", abOptions...) }, "filter[c]=a",
			source.Condition{Field: "c", Op: source.In, Values: []any{"a"}}, []any{"a"}},
		{"notIn", func(f *Filters) { f.NotIn("c", "C", abOptions...) }, "filter[c][]=b&filter[c][]=a",
			source.Condition{Field: "c", Op: source.NotIn, Values: []any{"b", "a"}}, []any{"b", "a"}},
		{"between", func(f *Filters) { f.Between("a", "A") }, "filter[a][start]=1&filter[a][end]=5",
			source.Condition{Field: "a", Op: source.Between, Start: strp("1"), End: strp("5")}, map[string]any{"start": "1", "end": "5"}},
		{"between number", func(f *Filters) { f.Between("a", "A").Number() }, "filter[a][start]=abc&filter[a][end]=1e3",
			source.Condition{Field: "a", Op: source.Between, End: strp("1e3")}, map[string]any{"end": "1e3"}},
		{"between date", func(f *Filters) { f.Between("d", "D").DateInput(false) }, "filter[d][start]=2026-01-01&filter[d][end]=2026-01-31",
			source.Condition{Field: "d", Op: source.DateBetween, Start: strp("2026-01-01"), End: strp("2026-01-31")},
			map[string]any{"start": "2026-01-01", "end": "2026-01-31"}},
		{"between datetime", func(f *Filters) { f.Between("d", "D").DateInput(true) }, "filter[d][start]=2026-01-02T09:30&filter[d][end]=2026-01-03T18:00",
			source.Condition{Field: "d", Op: source.Between, Start: strp("2026-01-02 09:30:00"), End: strp("2026-01-03 18:00:59")},
			map[string]any{"start": "2026-01-02T09:30", "end": "2026-01-03T18:00"}},
		{"date", func(f *Filters) { f.Date("d", "D") }, "filter[d]=2026-01-02",
			source.Condition{Field: "d", Op: source.DateEq, Value: "2026-01-02"}, "2026-01-02"},
		{"date with time", func(f *Filters) { f.Date("d", "D").DateInput(true) }, "filter[d]=2026-01-02T09:30",
			source.Condition{Field: "d", Op: source.DateEq, Value: "2026-01-02"}, "2026-01-02T09:30"},
		{"group", func(f *Filters) { f.Group("a", "A") }, "filter[a][op]=gt&filter[a][value]=100",
			source.Condition{Field: "a", Op: source.Gt, Value: "100"}, map[string]any{"op": "gt", "value": "100"}},
		{"group ngt", func(f *Filters) { f.Group("a", "A").Number() }, "filter[a][op]=ngt&filter[a][value]=7",
			source.Condition{Field: "a", Op: source.Lte, Value: "7"}, map[string]any{"op": "ngt", "value": "7"}},
		{"group like", func(f *Filters) { f.Group("n", "N", "like", "startWith") }, "filter[n][op]=startWith&filter[n][value]=ab",
			source.Condition{Field: "n", Op: source.StartsWith, Value: "ab"}, map[string]any{"op": "startWith", "value": "ab"}},
		{"hidden", func(f *Filters) { f.Hidden("customer_id") }, "filter[customer_id]=5",
			source.Condition{Field: "customer_id", Op: source.Eq, Value: "5"}, "5"},
		{"selector", func(f *Filters) { f.Selector("stage", "Stage", false, abOptions...).Column("status") }, "filter[stage]=a",
			source.Condition{Field: "status", Op: source.Eq, Value: "a"}, "a"},
		{"selector multiple", func(f *Filters) { f.Selector("stage", "Stage", true, abOptions...) }, "filter[stage][]=b",
			source.Condition{Field: "stage", Op: source.In, Values: []any{"b"}}, []any{"b"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, src := filterGrid(c.build)
			page, _ := envelope(t, g, c.query)
			if got := src.last().Conditions; !reflect.DeepEqual(got, []source.Condition{c.want}) {
				t.Errorf("conditions %s, want %s", fmtConds(got), fmtConds([]source.Condition{c.want}))
			}
			filters := queryFilters(page)
			if len(filters) != 1 {
				t.Fatalf("query.filters %v", filters)
			}
			for _, v := range filters {
				if !reflect.DeepEqual(v, c.echo) {
					t.Errorf("query.filters %v, want %v", v, c.echo)
				}
			}
		})
	}
}

func fmtConds(cs []source.Condition) string {
	var b strings.Builder
	for _, c := range cs {
		fmt.Fprintf(&b, "{%s %s %#v %#v", c.Field, c.Op, c.Value, c.Values)
		if c.Start != nil {
			fmt.Fprintf(&b, " start=%q", *c.Start)
		}
		if c.End != nil {
			fmt.Fprintf(&b, " end=%q", *c.End)
		}
		b.WriteString("}")
	}
	return b.String()
}

func TestFilterParsingEdgeCases(t *testing.T) {
	g, src := filterGrid(func(f *Filters) {
		f.Equal("s", "S").Select(abOptions...)
		f.In("c", "C", abOptions...)
		f.Between("a", "A").Number()
		f.Date("d", "D")
		f.Between("dr", "DR").DateInput(false)
		f.Between("dt", "DT").DateInput(true)
		f.Group("g", "G", "gt")
		f.Equal("t", "T")
	})
	hundred := strings.Repeat("filter[c][]=a&", 99) + "filter[c][]=b"
	cases := []struct {
		name  string
		query string
		want  []source.Condition
		echo  map[string]any
	}{
		{"not an option", "filter[s]=zzz", nil, map[string]any{}},
		{"some not options", "filter[c][]=zzz&filter[c][]=a&filter[c][]=", []source.Condition{{Field: "c", Op: source.In, Values: []any{"a"}}},
			map[string]any{"c": []any{"a"}}},
		{"100 items", hundred, []source.Condition{{Field: "c", Op: source.In, Values: []any{"a", "b"}}}, map[string]any{"c": []any{"a", "b"}}},
		{"101 items", hundred + "&filter[c][]=a", nil, map[string]any{}},
		{"list for a single input", "filter[s][]=a", nil, map[string]any{}},
		{"range start only", "filter[a][start]=%201.5%20", []source.Condition{{Field: "a", Op: source.Between, Start: strp("1.5")}},
			map[string]any{"a": map[string]any{"start": "1.5"}}},
		{"range end only", "filter[a][end]=-2", []source.Condition{{Field: "a", Op: source.Between, End: strp("-2")}},
			map[string]any{"a": map[string]any{"end": "-2"}}},
		{"range both bad", "filter[a][start]=x&filter[a][end]=", nil, map[string]any{}},
		{"range as a single value", "filter[a]=5", nil, map[string]any{}},
		{"bad date", "filter[d]=2026-02-30", nil, map[string]any{}},
		{"bad date in a range", "filter[dr][start]=2026-02-30&filter[dr][end]=2026-02-28",
			[]source.Condition{{Field: "dr", Op: source.DateBetween, End: strp("2026-02-28")}}, map[string]any{"dr": map[string]any{"end": "2026-02-28"}}},
		{"datetime with seconds", "filter[dt][start]=2026-01-02T09:30:15&filter[dt][end]=2026-01-02%2010:00:05",
			[]source.Condition{{Field: "dt", Op: source.Between, Start: strp("2026-01-02 09:30:15"), End: strp("2026-01-02 10:00:05")}},
			map[string]any{"dt": map[string]any{"start": "2026-01-02T09:30:15", "end": "2026-01-02 10:00:05"}}},
		{"bad datetime", "filter[dt][start]=2026-01-02T24:00", nil, map[string]any{}},
		{"group undeclared op", "filter[g][op]=lt&filter[g][value]=1", nil, map[string]any{}},
		{"group unknown op", "filter[g][op]=drop&filter[g][value]=1", nil, map[string]any{}},
		{"group no value", "filter[g][op]=gt", nil, map[string]any{}},
		{"percent-encoded brackets", "filter%5Bs%5D=a&filter%5Ba%5D%5Bstart%5D=3",
			[]source.Condition{{Field: "s", Op: source.Eq, Value: "a"}, {Field: "a", Op: source.Between, Start: strp("3")}},
			map[string]any{"s": "a", "a": map[string]any{"start": "3"}}},
		{"literal brackets", "filter[s]=a&filter[a][start]=3",
			[]source.Condition{{Field: "s", Op: source.Eq, Value: "a"}, {Field: "a", Op: source.Between, Start: strp("3")}},
			map[string]any{"s": "a", "a": map[string]any{"start": "3"}}},
		{"last single wins", "filter[t]=x&filter[t]=y", []source.Condition{{Field: "t", Op: source.Eq, Value: "y"}}, map[string]any{"t": "y"}},
		{"blank text", "filter[t]=%20%20", nil, map[string]any{}},
		{"undeclared", "filter[zzz]=1&filter[a][x]=1", nil, map[string]any{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			page, _ := envelope(t, g, c.query)
			if got := src.last().Conditions; !reflect.DeepEqual(got, c.want) {
				t.Errorf("conditions %s, want %s", fmtConds(got), fmtConds(c.want))
			}
			if got := queryFilters(page); !reflect.DeepEqual(got, c.echo) {
				t.Errorf("query.filters %v, want %v", got, c.echo)
			}
		})
	}
}

func TestAnyFilterParamDisablesDefaults(t *testing.T) {
	g, src := filterGrid(func(f *Filters) {
		f.Equal("status", "Status").Default("paid")
		f.Between("a", "A").Default(map[string]string{"start": "1"})
		f.In("c", "C", abOptions...).Default([]string{"b", "zzz"})
		f.Equal("t", "T")
	})
	page, _ := envelope(t, g, "")
	want := []source.Condition{
		{Field: "status", Op: source.Eq, Value: "paid"},
		{Field: "a", Op: source.Between, Start: strp("1")},
		{Field: "c", Op: source.In, Values: []any{"b"}},
	}
	if got := src.last().Conditions; !reflect.DeepEqual(got, want) {
		t.Errorf("defaults: conditions %s", fmtConds(got))
	}
	if want := map[string]any{"status": "paid", "a": map[string]any{"start": "1"}, "c": []any{"b"}}; !reflect.DeepEqual(queryFilters(page), want) {
		t.Errorf("defaults echoed %v", queryFilters(page))
	}
	if n := len(page["appliedFilters"].([]any)); n != 3 {
		t.Errorf("%d chips for the defaults", n)
	}
	for _, q := range []string{"filter=", "filter[x]=", "filter[status]=", "filter%5Bx%5D="} {
		page, _ := envelope(t, g, q)
		if got := src.last().Conditions; len(got) != 0 {
			t.Errorf("?%s: conditions %s", q, fmtConds(got))
		}
		if got := queryFilters(page); len(got) != 0 {
			t.Errorf("?%s: query.filters %v", q, got)
		}
		if got := page["appliedFilters"].([]any); len(got) != 0 {
			t.Errorf("?%s: chips %v", q, got)
		}
	}
	envelope(t, g, "filter[t]=x")
	if want := []source.Condition{{Field: "t", Op: source.Eq, Value: "x"}}; !reflect.DeepEqual(src.last().Conditions, want) {
		t.Errorf("another filter: conditions %s", fmtConds(src.last().Conditions))
	}
	if st := g.ParseState(url.Values{"filter": {""}}); !st.FilterParamSeen {
		t.Error("filter= not seen")
	}
	if st := g.ParseState(url.Values{"filters": {"x"}, "filter[x": {"1"}}); st.FilterParamSeen {
		t.Error("filters= or filter[x counted as a filter parameter")
	}
}

func TestChips(t *testing.T) {
	g, src := filterGrid(func(f *Filters) {
		f.Between("amount", "Amount").Number()
		f.Between("low", "Low")
		f.Between("high", "High")
		f.Between("at", "At").DateInput(true)
		f.Group("price", "Price")
		f.In("cat", "Category", abOptions...)
		f.Equal("st", "State").Select(abOptions...)
		f.Hidden("customer_id")
		f.Selector("stage", "Stage", true, Option{Value: "x", Label: "Ex"}, Option{Value: "y", Label: "Why"})
		f.Scope("vip", "VIP only", source.Condition{Field: "vip", Op: source.Eq, Value: true})
		f.Scope("big", "Big", source.Condition{Field: "amount", Op: source.Gt, Value: 1000}, source.Condition{Field: "x", Op: source.Ne, Value: 0})
	})
	g.QuickSearch("", "number")
	query := "q=A1&scope=big&filter[stage][]=y&filter[stage][]=x&filter[amount][start]=1&filter[amount][end]=9" +
		"&filter[low][start]=3&filter[high][end]=7&filter[at][start]=2026-01-02T09:30" +
		"&filter[price][op]=gt&filter[price][value]=100&filter[cat][]=b&filter[cat][]=a&filter[st]=a&filter[customer_id]=5"

	page := envelopeIn(t, g, "zh_TW", query)
	want := []any{
		map[string]any{"key": "q", "label": "搜尋", "display": "A1"},
		map[string]any{"key": "scope", "label": "範圍", "display": "Big"},
		map[string]any{"key": "amount", "label": "Amount", "display": "1 – 9"},
		map[string]any{"key": "low", "label": "Low", "display": "≥ 3"},
		map[string]any{"key": "high", "label": "High", "display": "≤ 7"},
		map[string]any{"key": "at", "label": "At", "display": "≥ 2026-01-02 09:30"},
		map[string]any{"key": "price", "label": "Price", "display": "> 100"},
		map[string]any{"key": "cat", "label": "Category", "display": "Beta、Alpha"},
		map[string]any{"key": "st", "label": "State", "display": "Alpha"},
		map[string]any{"key": "customer_id", "label": "Customer Id", "display": "5"},
		map[string]any{"key": "stage", "label": "Stage", "display": "Why、Ex"},
	}
	if got := page["appliedFilters"]; !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", " ")
		t.Errorf("zh_TW chips\n%s", gotJSON)
	}
	if got := page["query"].(map[string]any)["scope"]; got != "big" {
		t.Errorf("query.scope %v", got)
	}
	conds := src.last().Conditions
	if want := []source.Condition{{Field: "amount", Op: source.Gt, Value: 1000}, {Field: "x", Op: source.Ne, Value: 0}}; !reflect.DeepEqual(conds[:2], want) {
		t.Errorf("scope conditions first: %s", fmtConds(conds))
	}
	if len(conds) != 11 {
		t.Errorf("%d conditions: %s", len(conds), fmtConds(conds))
	}

	page = envelopeIn(t, g, "en", query)
	chips := page["appliedFilters"].([]any)
	if got := chips[0].(map[string]any)["label"]; got != "Search" {
		t.Errorf("en q chip label %v", got)
	}
	if got := chips[1].(map[string]any)["label"]; got != "Scope" {
		t.Errorf("en scope chip label %v", got)
	}
	if got := chips[7].(map[string]any)["display"]; got != "Beta, Alpha" {
		t.Errorf("en options joined %q", got)
	}

	// An unknown scope is ignored, not echoed and adds no condition.
	page = envelopeIn(t, g, "en", "scope=nope")
	if _, ok := page["query"].(map[string]any)["scope"]; ok || len(src.last().Conditions) != 0 || len(page["appliedFilters"].([]any)) != 0 {
		t.Errorf("unknown scope applied: %v %s", page["query"], fmtConds(src.last().Conditions))
	}
}

func TestFilterSchema(t *testing.T) {
	g, _ := filterGrid(func(f *Filters) {
		f.Columns(2)
		f.Equal("st", "State").Select(abOptions...).Span(2)
		f.Gt("amount", "Amount").Number()
		f.Like("name", "Name").Text("Type a name")
		f.NewLine()
		f.Between("at", "At").DateInput(true)
		f.Date("d", "Day")
		f.Group("price", "Price", "equal", "nlt")
		f.In("cat", "Category").Checkbox(Option{Value: "x", Label: "X", Disabled: true})
		f.Equal("r", "R").Radio(abOptions...)
		f.Hidden("customer_id")
		f.Selector("stage", "Stage", false, abOptions...)
		f.Scope("vip", "VIP")
	})
	page := envelopeIn(t, g, "en", "")
	opts := []any{map[string]any{"value": "a", "label": "Alpha"}, map[string]any{"value": "b", "label": "Beta"}}
	want := map[string]any{
		"columns": 2.0,
		"items": []any{
			map[string]any{"key": "st", "label": "State", "placement": "panel", "span": 2.0, "input": map[string]any{"type": "select", "options": opts}},
			map[string]any{"key": "amount", "label": "Amount", "placement": "panel", "input": map[string]any{"type": "text", "inputMode": "numeric"}},
			map[string]any{"key": "name", "label": "Name", "placement": "panel", "input": map[string]any{"type": "text", "placeholder": "Type a name"}},
			map[string]any{"type": "newline"},
			map[string]any{"key": "at", "label": "At", "placement": "panel", "input": map[string]any{"type": "range", "of": "datetime"}},
			map[string]any{"key": "d", "label": "Day", "placement": "panel", "input": map[string]any{"type": "date", "withTime": false}},
			map[string]any{"key": "price", "label": "Price", "placement": "panel", "input": map[string]any{"type": "group", "of": "text",
				"operators": []any{map[string]any{"value": "equal", "label": "="}, map[string]any{"value": "nlt", "label": "≥"}}}},
			map[string]any{"key": "cat", "label": "Category", "placement": "panel", "input": map[string]any{"type": "checkbox",
				"options": []any{map[string]any{"value": "x", "label": "X", "disabled": true}}}},
			map[string]any{"key": "r", "label": "R", "placement": "panel", "input": map[string]any{"type": "radio", "options": opts}},
		},
	}
	if got := page["filters"]; !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", " ")
		t.Errorf("filters\n%s", gotJSON)
	}
	if want := []any{map[string]any{"key": "stage", "label": "Stage", "multiple": false, "options": opts}}; !reflect.DeepEqual(page["selectors"], want) {
		t.Errorf("selectors %v", page["selectors"])
	}
	if want := []any{map[string]any{"key": "vip", "label": "VIP"}}; !reflect.DeepEqual(page["scopes"], want) {
		t.Errorf("scopes %v", page["scopes"])
	}

	// Only hidden filters: no panel.
	g, _ = filterGrid(func(f *Filters) { f.Hidden("customer_id") })
	page = envelopeIn(t, g, "en", "")
	for _, k := range []string{"filters", "selectors", "scopes"} {
		if _, ok := page[k]; ok {
			t.Errorf("%s emitted for a hidden filter only", k)
		}
	}
}

func TestEmptyObjectsEncodeAsObjects(t *testing.T) {
	g := New("Products").Source(newFake()).QuickSearch("", "name")
	g.Column("is_bundle", "Bundle").Label("", LabelOption{Value: "0", Label: "單品"}, LabelOption{Value: "1", Label: "組合"})
	page, _, err := g.Envelope(context.Background(), testEnv, g.ParseState(url.Values{}))
	if err != nil {
		t.Fatal(err)
	}
	contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": page}, "PageEnvelope")
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"filters":{}`, `"quickSearch":{}`, `"options":{"0":`, `"rows":[]`, `"appliedFilters":[]`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("%s not in %s", want, raw)
		}
	}
	// A hand-built state with nil filters too.
	page, _, err = g.Envelope(context.Background(), testEnv, State{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(page); !strings.Contains(string(raw), `"filters":{}`) {
		t.Errorf("hand-built state: %s", raw)
	}
}

func TestHandBuiltStateIsCorrected(t *testing.T) {
	g, src := filterGrid(func(f *Filters) {
		f.Equal("s", "S").Select(abOptions...)
		f.In("c", "C", abOptions...)
		f.Scope("vip", "VIP", source.Condition{Field: "vip", Op: source.Eq, Value: 1})
	})
	st := State{Page: 1, PerPage: 20, Scope: "nope", Filters: map[string]any{
		"s": "zzz", "c": []any{"a", 3, "b"}, "secret": "x",
	}}
	page, _, err := g.Envelope(context.Background(), testEnv, st)
	if err != nil {
		t.Fatal(err)
	}
	page = decode(t, page)
	if want := map[string]any{"c": []any{"a", "b"}}; !reflect.DeepEqual(queryFilters(page), want) {
		t.Errorf("query.filters %v", queryFilters(page))
	}
	if want := []source.Condition{{Field: "c", Op: source.In, Values: []any{"a", "b"}}}; !reflect.DeepEqual(src.last().Conditions, want) {
		t.Errorf("conditions %s", fmtConds(src.last().Conditions))
	}
}

func TestReservedFilterKeyPanics(t *testing.T) {
	cases := map[string]func(f *Filters){
		"__proto__ filter":     func(f *Filters) { f.Equal("__proto__", "P") },
		"constructor hidden":   func(f *Filters) { f.Hidden("constructor") },
		"prototype selector":   func(f *Filters) { f.Selector("prototype", "P", false, abOptions...) },
		"constructor scope":    func(f *Filters) { f.Scope("constructor", "C") },
		"empty key":            func(f *Filters) { f.Like("", "E") },
		"bracket key":          func(f *Filters) { f.Like("a[b]", "E") },
		"duplicate key":        func(f *Filters) { f.Like("a", "A"); f.Selector("a", "A", false, abOptions...) },
		"duplicate scope":      func(f *Filters) { f.Scope("a", "A"); f.Scope("a", "B") },
		"between select":       func(f *Filters) { f.Between("a", "A").Select(abOptions...) },
		"between text":         func(f *Filters) { f.Between("a", "A").Text("") },
		"group text":           func(f *Filters) { f.Group("a", "A").Text("") },
		"group date":           func(f *Filters) { f.Group("a", "A").DateInput(false) },
		"group unknown op":     func(f *Filters) { f.Group("a", "A", "gt", "between") },
		"like multipleSelect":  func(f *Filters) { f.Like("a", "A").MultipleSelect(abOptions...) },
		"gt checkbox":          func(f *Filters) { f.Gt("a", "A").Checkbox(abOptions...) },
		"date number":          func(f *Filters) { f.Date("a", "A").Number() },
		"select number":        func(f *Filters) { f.Equal("a", "A").Select(abOptions...).Number() },
		"select no options":    func(f *Filters) { f.Equal("a", "A").Select() },
		"selector no options":  func(f *Filters) { f.Selector("a", "A", true) },
		"selector default":     func(f *Filters) { f.Selector("a", "A", false, abOptions...).Default("a") },
		"selector input":       func(f *Filters) { f.Selector("a", "A", false, abOptions...).Text("") },
		"default of int":       func(f *Filters) { f.Equal("a", "A").Default(5) },
		"columns 0":            func(f *Filters) { f.Columns(0) },
		"columns 5":            func(f *Filters) { f.Columns(5) },
		"span 3":               func(f *Filters) { f.Equal("a", "A").Span(3) },
		"empty column":         func(f *Filters) { f.Equal("a", "A").Column("") },
		"in without options":   func(f *Filters) { f.In("a", "A") },
		"notIn without option": func(f *Filters) { f.NotIn("a", "A") },
	}
	for name, fn := range cases {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			g, _ := filterGrid(fn)
			// Choice inputs without options are found when the page is built.
			g.Envelope(context.Background(), testEnv, g.ParseState(url.Values{}))
		}()
	}
	// Allowed: an in filter with a text input, an options-less in filter given options later.
	g, _ := filterGrid(func(f *Filters) {
		f.In("a", "A").Text("")
		f.In("b", "B").Checkbox(abOptions...)
		f.Equal("c", "C").DateInput(true)
	})
	envelope(t, g, "filter[a]=x")
}

// A disabled option cannot be picked: its value from the URL is dropped like an unknown one, by
// a single choice, a list choice and a selector.
func TestDisabledOptionValueDropped(t *testing.T) {
	opts := []Option{{Value: "a", Label: "A"}, {Value: "b", Label: "B", Disabled: true}}
	g, _ := filterGrid(func(f *Filters) {
		f.Equal("st", "State").Select(opts...)
		f.In("cat", "Category").Checkbox(opts...)
		f.Selector("stage", "Stage", true, opts...)
		f.Selector("one", "One", false, opts...)
	})
	st := g.ParseState(url.Values{"filter[st]": {"b"}, "filter[cat][]": {"a", "b"}, "filter[stage][]": {"b", "a"}, "filter[one]": {"b"}})
	want := map[string]any{"cat": []string{"a"}, "stage": []string{"a"}}
	if !reflect.DeepEqual(st.Filters, want) {
		t.Errorf("filters %#v, want %#v", st.Filters, want)
	}
	st = g.ParseState(url.Values{"filter[st]": {"a"}, "filter[one]": {"a"}})
	if !reflect.DeepEqual(st.Filters, map[string]any{"st": "a", "one": "a"}) {
		t.Errorf("enabled: %#v", st.Filters)
	}
}
