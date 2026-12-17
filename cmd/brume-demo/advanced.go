package main

import (
	"context"
	"database/sql"
	"net/http"

	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

type promotionResource struct{ db *sql.DB }

func (p promotionResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(p.db, sqlsource.SQLite, "promotions")
}
func (p promotionResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("name", "活動名稱").Primary()
	g.Column("starts_at", "開始日期")
	g.Column("ends_at", "結束日期")
	g.Column("is_enabled", "啟用").Switch("啟用", "停用")
	return nil
}
func productChoices(db *sql.DB) *source.OptionSource {
	return source.Options(func(_ context.Context, oc source.OptionContext) (source.DataSource, error) {
		return sqlsource.New(db, sqlsource.SQLite, "products", sqlsource.Scope(func(s *sqlsource.Select) {
			if oc.Section == "stock" {
				s.Where("stock > ?", 0)
			}
		})), nil
	}, "name").Search("name", "identifier").Column("identifier", "商品編號").Column("price", "價格").Section("all", "全部").Section("stock", "有庫存")
}
func (p promotionResource) Form(_ *http.Request, f *form.Form) error {
	f.Steps()
	f.Section("活動設定", func(f *form.Form) {
		f.Text("name", "活動名稱").Required().MaxLength(120)
		f.DatetimeRange("period", "活動期間", "starts_at", "ends_at").Required()
		f.Switch("is_enabled", "啟用").Default(true)
	})
	f.Section("門檻與贈品", func(f *form.Form) {
		f.Widget(page.Markdown("每個消費門檻可設定多種贈送方式。此示範只儲存活動設定。"))
		f.Repeater("conditions", "消費門檻", func(c *form.Form) {
			c.Currency("amount", "消費滿（NT$）").Decimals(2).Min(0.01).Required()
			c.Repeater("actions", "贈送方式", func(a *form.Form) {
				a.Radio("strategy", "贈送方式").Options(form.Option{Value: "all", Label: "全部送"}, form.Option{Value: "choose", Label: "任選 N 樣"}).Default("all").Required()
				a.Number("choose_count", "任選數量").Min(1).Required().ShowWhen(form.Eq(form.Row("strategy"), "choose"))
				a.RelationPicker("freebies", "贈品", productChoices(p.db)).Pivot(sqlsource.Pivot(p.db, sqlsource.SQLite, "promotion_gifts", "action_id", "product_id").SoftDelete("deleted_at").RestoreRemoved()).OrderColumn("position").Required().Extra(func(g *form.Form) {
					g.Switch("is_limited", "限量").Default(false)
					g.Number("given_limit", "限量數").Min(1).Required().ShowWhen(form.Eq(form.Row("is_limited"), true))
				})
			}).HasMany(sqlsource.HasMany(p.db, sqlsource.SQLite, "promotion_actions", "condition_id")).OrderColumn("position").Min(1)
		}).HasMany(sqlsource.HasMany(p.db, sqlsource.SQLite, "promotion_conditions", "promotion_id")).OrderColumn("position").Distinct("amount").Min(1)
	})
	return nil
}

type compositionResource struct{ db *sql.DB }

func (c compositionResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(c.db, sqlsource.SQLite, "compositions")
}
func (c compositionResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("title", "名稱").Primary()
	g.Column("delivery_note", "配送說明")
	g.Filters(func(fl *grid.Filters) {
		fl.Equal("owner", "單選商品").Column("owner_id").SelectTable(productChoices(c.db), "", "")
		fl.In("owners", "多選商品").Column("owner_id").MultipleSelectTable(productChoices(c.db), "", "")
	})
	return nil
}
func (c compositionResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("title", "名稱").Required()
	f.Switch("delivery", "需要配送").Default(false)
	f.Text("delivery_note", "配送說明").ShowWhen(form.Eq(form.Root("delivery"), true)).Required()
	choices := productChoices(c.db)
	f.RelationPicker("owner", "負責商品", choices).Multiple(false).BelongsTo("owner_id")
	f.RelationPicker("featured", "精選商品", choices).Pivot(sqlsource.Pivot(c.db, sqlsource.SQLite, "composition_featured", "composition_id", "product_id")).OrderColumn("position").Extra(func(e *form.Form) {
		e.Number("quantity", "精選數量").Min(1).Required()
	})
	f.Repeater("tiers", "級距", func(t *form.Form) {
		t.Text("name", "級距名稱").Required()
		t.File("attachment", "級距附件")
		t.Repeater("thresholds", "門檻", func(th *form.Form) {
			th.Number("amount", "消費門檻").Min(1).Required()
			th.Select("gift_id", "商品").Remote(choices, nil).Required()
		}).HasMany(sqlsource.HasMany(c.db, sqlsource.SQLite, "composition_thresholds", "tier_id"))
	}).HasMany(sqlsource.HasMany(c.db, sqlsource.SQLite, "composition_tiers", "composition_id"))
	return nil
}

func registerAdvanced(admin *brume.Admin, db *sql.DB) {
	admin.Resource("/promotions", "滿額贈", promotionResource{db}, brume.PermissionKey("promotions"))
	admin.Resource("/compositions", "關聯組合", compositionResource{db}, brume.PermissionKey("compositions"))
	admin.Grid("/category-board", "分類管理", func(r *http.Request, g *grid.Grid) error {
		g.Source(categoryResource{db}.Source(r))
		g.Column("name", "分類名稱").Primary()
		g.Column("products_count", "商品數").Numeric()
		g.TreeView("parent_id", "position", grid.TreeOptions{MaxDepth: 3})
		return nil
	}, brume.PermissionKey("category-board"), brume.GridLayout(func(r *http.Request) []page.Node {
		metric := page.Ranged("stat", "products", "商品數", []page.Range{{Value: "all", Label: "全部"}, {Value: "published", Label: "已上架"}}, "all", func(value string) (page.Node, error) {
			query := "SELECT COUNT(*) FROM products"
			if value == "published" {
				query += " WHERE is_published = 1"
			}
			var count int
			if err := db.QueryRowContext(r.Context(), query).Scan(&count); err != nil {
				return nil, err
			}
			return page.Stat("products", "商品數", count), nil
		})
		return []page.Node{page.Row(page.Column(8, page.Grid()), page.Column(4, metric, page.Card("分類操作", page.Text("拖曳左側分類可變更排序與層級，最多三層。"), page.DialogForm("新增分類", "/admin/product-categories/create"))))}
	}))
}
