package grid

import (
	"github.com/brume-ui/brume-go/internal/contract"
	"reflect"
	"testing"
)

func TestAdvancedCellWrites(t *testing.T) {
	src := cellRows()
	g := New("Cells").Source(src)
	g.Column("flags", "Flags").SwitchGroup(SwitchKey{"active", "Active"}, SwitchKey{"public", "Public"})
	g.Column("tags", "Tags").Editable(TagsEditor())
	g.Column("items", "Items").Editable(CheckboxEditor(Option{Value: "1", Label: "One"}))
	g.Column("custom", "Custom").Editable(CustomEditor("Name", nil, Required))
	for _, c := range g.columns {
		contract.Assert(t, c.editor.schema(), "InlineEditor")
	}
	for _, tc := range []struct {
		col    string
		v      any
		status int
	}{
		{"flags", map[string]any{"active": true, "id": false}, 422},
		{"flags", map[string]any{"active": true}, 422},
		{"flags", map[string]any{"active": 1, "public": "0"}, 200},
		{"items", []any{"2"}, 422}, {"items", []any{1}, 200},
		{"tags", []any{false}, 422}, {"tags", []any{"a", "b"}, 200},
		{"custom", "", 422}, {"custom", "OK", 200},
	} {
		status, body := patch(t, g, testEnv, "1", map[string]any{"column": tc.col, "value": tc.v})
		if status != tc.status {
			t.Fatalf("%s: %d %v", tc.col, status, body)
		}
	}
	r := src.rows[0]
	if len(src.updates) != 4 || r["active"] != true || r["public"] != false || r["flags"] != nil || r["items"] != `["1"]` || r["tags"] != `["a","b"]` {
		t.Fatal(r)
	}
	if !reflect.DeepEqual(g.columns[1].fieldValue(r), []string{"a", "b"}) {
		t.Fatal(r)
	}
}
func TestTableFilters(t *testing.T) {
	src, _ := customerOptions()
	g, _ := filterGrid(func(f *Filters) {
		f.Equal("customer", "Customer").SelectTable(src, "", "")
		f.In("customers", "Customers").MultipleSelectTable(src, "", "")
	})
	for _, fl := range g.filters.all {
		contract.Assert(t, fl.in.schema("en"), "FilterInput")
	}
	page := envelopeIn(t, g, "en", "filter[customer]=2&filter[customers][]=1&filter[customers][]=3")
	if !reflect.DeepEqual(queryFilters(page), map[string]any{"customer": "2", "customers": []any{"1", "3"}}) {
		t.Fatal(queryFilters(page))
	}
	if status, _ := serveOptions(t, g, "customers", "q=Bob"); status != 200 {
		t.Fatal(status)
	}
}
