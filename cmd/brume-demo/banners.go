package main

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// bannerResource is 首頁橫幅: brume-laravel's workbench HomeBannerController, a paged list put in
// order by dragging, in the 調整順序 dialog or across pages.
type bannerResource struct{ db *sql.DB }

func (b bannerResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(b.db, sqlsource.SQLite, "home_banners")
}

// bannerStates are the 狀態 labels and the 上架狀態 filter's choices.
var bannerStates = []grid.LabelOption{
	{Value: "1", Label: "上架中", Tone: "success"},
	{Value: "0", Label: "已下架", Tone: "neutral"},
}

// Grid is the 首頁橫幅 list: 20 a page in "sort" order; rows without a sort value come last.
func (b bannerResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Description("拖曳調整順序；沒有排序值的橫幅排在最後，第一次儲存時一起編號。").
		QuickSearch("", "title").
		Orderable("sort", false).
		PerPage(20).
		Deletable()

	g.Column("title", "標題").Primary()
	g.Column("is_active", "狀態").Label("", bannerStates...)
	g.Column("link", "連結")

	g.Filters(func(f *grid.Filters) {
		f.Equal("is_active", "上架狀態").Select(
			grid.Option{Value: "1", Label: "上架中"},
			grid.Option{Value: "0", Label: "已下架"},
		)
	})
	return nil
}

// Form is the 首頁橫幅 form; a save stamps the timestamps, as the workbench model's.
func (b bannerResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("title", "標題").Required().MaxLength(120)
	f.URL("link", "連結").MaxLength(255)
	f.Switch("is_active", "上架").Default(false)
	f.Saving(func(_ context.Context, rec source.Record, _ map[string]any) (*page.Feedback, error) {
		at := now()
		if rec["id"] == nil {
			rec["created_at"] = at
		}
		rec["updated_at"] = at
		return nil, nil
	})
	return nil
}
