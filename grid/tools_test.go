package grid

import (
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"testing"
)

func TestGroupedTools(t *testing.T) {
	src := newFake(source.Record{"id": int64(1), "name": "Ada", "age": 20})
	g := New("Members").Source(src)
	g.Column("name", "Name")
	g.Column("age", "Age")
	g.ColumnGroup("Profile", "name", "age").Toolbar(page.Button("Home", "/")).RowTool(RowTool{Key: "details", Label: "Details", Kind: "link", URL: func(source.Record) string { return "/members/1" }})
	g.Filters(func(f *Filters) {
		f.Like("name", "Name").Header("name")
		f.Where("adult", "Adult", func(v any) []source.Condition { return []source.Condition{{Op: source.Gte, Field: "age", Value: 18}} })
	})
	p, _ := envelope(t, g, "filter[name]=Ada&filter[adult]=1")
	for _, k := range []string{"columnGroups", "columnFilters", "toolbar", "rowTools"} {
		if p[k] == nil {
			t.Fatal(k)
		}
	}
	if rowsOf(p)[0]["_meta"].(map[string]any)["tools"].(map[string]any)["details"] != "/members/1" || len(src.last().Conditions) != 2 {
		t.Fatal(p)
	}
}
