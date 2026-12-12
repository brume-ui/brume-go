package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"

	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// productsGrid is the 商品 list: brume-laravel's workbench ProductController grid. Its 分類
// filter offers the rows of product_categories.
func productsGrid(db *sql.DB) func(*http.Request, *grid.Grid) error {
	return func(r *http.Request, g *grid.Grid) error {
		categories, err := categoryFilterOptions(r.Context(), db)
		if err != nil {
			return err
		}

		src := sqlsource.New(db, sqlsource.SQLite, "products")
		g.Description("商品資料、上下架與限購設定。ERP 同步的商品，基本資料唯讀。").
			Source(src).
			QuickSearch("搜尋貨號或商品名稱", "identifier", "name").
			Deletable().
			Exportable("products")

		g.Column("identifier", "貨號").Primary().Hideable(false)
		g.Column("name", "商品名稱")
		g.Column("is_published", "上架").Switch("", "")
		g.Column("price", "價格（NT$）").Numeric().
			Display(func(v any, _ source.Record) any { return numberFormat(v) })
		g.Column("stock", "庫存").Numeric()
		g.Column("is_bundle", "組合商品").Label("accent",
			grid.LabelOption{Value: "0", Label: "單品"}, grid.LabelOption{Value: "1", Label: "組合"})
		g.Column("barcode", "條碼").Hidden()
		g.Column("updated_at", "更新時間").Hidden().
			Display(func(v any, _ source.Record) any { return minutes(v) })

		g.Filters(func(f *grid.Filters) {
			f.Equal("is_published", "上架狀態").Select(grid.Option{Value: "1", Label: "已上架"}, grid.Option{Value: "0", Label: "未上架"})
			f.Equal("category_id", "分類").Select(categories...)
			f.Equal("is_bundle", "商品類型").Select(grid.Option{Value: "0", Label: "單品"}, grid.Option{Value: "1", Label: "組合商品"})
		})

		// products.ship decides who may hand products to the warehouse.
		g.BatchAction("ship", "出貨").Icon("truck").Permission("ship").
			Confirm("將 {count} 件商品交給倉庫出貨？", "", "").
			Handle(func(_ context.Context, c *grid.ActionCall) (*grid.Feedback, error) {
				return grid.Toast("success", fmt.Sprintf("已通知倉庫出貨 %d 件商品", len(c.Rows))), nil
			})
		publish := func(on bool) func(context.Context, *grid.ActionCall) (*grid.Feedback, error) {
			return func(ctx context.Context, c *grid.ActionCall) (*grid.Feedback, error) {
				for _, row := range c.Rows {
					if err := src.Update(ctx, rowKey(row), source.Record{"is_published": on, "updated_at": now()}); err != nil {
						return nil, err
					}
				}
				done := "下架"
				if on {
					done = "上架"
				}
				return grid.Toast("success", fmt.Sprintf("%d 件商品已%s", len(c.Rows), done)).Refresh(), nil
			}
		}
		g.BatchAction("publish", "上架").Confirm("將 {count} 件商品上架？", "", "").Handle(publish(true))
		g.BatchAction("unpublish", "下架").Confirm("將 {count} 件商品下架？", "", "").Handle(publish(false))
		return nil
	}
}

// categoryFilterOptions are the 商品分類 rows by id, as the 分類 filter's options.
func categoryFilterOptions(ctx context.Context, db *sql.DB) ([]grid.Option, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, name FROM product_categories ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var opts []grid.Option
	for rows.Next() {
		var (
			id   int64
			name string
		)
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		opts = append(opts, grid.Option{Value: fmt.Sprint(id), Label: name})
	}
	return opts, rows.Err()
}
