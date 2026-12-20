package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// The same products, with an editor restricted to merchandising fields.
type materialResource struct {
	db       *sql.DB
	sanitize func(string) string
}

func (m materialResource) Source(r *http.Request) source.DataSource {
	return productResource{db: m.db}.Source(r)
}

func (m materialResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.QuickSearch("搜尋貨號或商品名稱", "identifier", "name").DefaultSort("id", true)
	g.Column("identifier", "貨號／商品名稱").Display(func(v any, row source.Record) any {
		return fmt.Sprintf("%v · %v", v, row["name"])
	})
	return nil
}

func (m materialResource) Form(r *http.Request, f *form.Form) error {
	if f.Record() == nil {
		return productResource{db: m.db}.Form(r, f)
	}
	f.Title("維護商品素材").Layout("stacked")
	categories := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) {
		return sqlsource.New(m.db, sqlsource.SQLite, "product_category_tree"), nil
	}, "name").Search("name").Depth("depth").Sort(source.Order{Field: "tree_path"})
	f.Select("category_id", "分類").Remote(categories, nil)
	f.Image("cover", "封面圖")
	f.Repeater("faqs", "常見問題", func(row *form.Form) {
		row.Text("question", "問題").Required().MaxLength(120).Rules(func(_, _ string, v any) string {
			value, _ := v.(string)
			if utf8.RuneCountInString(strings.TrimSpace(value)) < 2 {
				return "問題至少需要 2 個字。"
			}
			return ""
		})
		// The catalog also reads this column as rich text. Keep its HTML policy.
		row.Textarea("answer", "回答").Required().Rules(func(_, _ string, v any) string {
			value, _ := v.(string)
			if strings.Contains(value, "<") && m.sanitize(value) != value {
				return "請移除回答中不支援的 HTML。"
			}
			return ""
		})
	}).Max(6)
	return nil
}
