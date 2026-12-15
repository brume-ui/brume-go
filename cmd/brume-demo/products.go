package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// labelSwatches are the 標籤顏色 swatches of the workbench 商品 form.
var labelSwatches = []string{"#e53935", "#fb8c00", "#fdd835", "#43a047", "#00897b", "#1e88e5", "#8e24aa", "#546e7a"}

// storefrontCSS is the made-up storefront stylesheet (storefront/content.css, served by the demo)
// the 商品 editors render with, as the workbench's ProductController::STOREFRONT_CSS.
const storefrontCSS = "/storefront/content.css"

// productResource is 商品: brume-laravel's workbench ProductController, its list and its page
// form (without the workbench's 滿額贈 gift check: promotions are not in the demo yet).
type productResource struct{ db *sql.DB }

func (p productResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(p.db, sqlsource.SQLite, "products")
}

// Grid is the 商品 list. Its 分類 filter offers the rows of product_categories.
func (p productResource) Grid(r *http.Request, g *grid.Grid) error {
	categories, err := categoryFilterOptions(r.Context(), p.db)
	if err != nil {
		return err
	}

	src := sqlsource.New(p.db, sqlsource.SQLite, "products")
	g.Description("商品資料、上下架與限購設定。ERP 同步的商品，基本資料唯讀。").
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
			for _, key := range c.Keys {
				if err := src.Update(ctx, key, source.Record{"is_published": on, "updated_at": now()}); err != nil {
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
	// One button per row: 下架 on a published product, 上架 on an unpublished one. Each confirm names the
	// row ({label} is its 貨號); posting the hidden one is refused with 403.
	g.RowAction("unpublish_row", "下架").Icon("eye-off").Danger().Exposed().Visible(isPublished).
		Confirm("下架「{label}」？", "", "").Handle(publish(false))
	g.RowAction("publish_row", "上架").Icon("eye").Exposed().Visible(func(row source.Record) bool { return !isPublished(row) }).
		Confirm("上架「{label}」？", "", "").Handle(publish(true))
	return nil
}

// Form is the 商品 page form. A product synced from the ERP (erp_updated_at set) keeps its
// basic data read-only.
func (p productResource) Form(_ *http.Request, f *form.Form) error {
	f.Layout("stacked")
	erpLocked := func(rec source.Record) bool { return rec != nil && rec["erp_updated_at"] != nil }
	isPreorder := form.Eq(form.Root("is_preorder"), true)

	f.Section("基本資料", func(f *form.Form) {
		f.Text("identifier", "貨號").Required().MaxLength(50).Unique().ReadOnlyWhen(erpLocked)
		f.Text("name", "商品名稱").Required().MaxLength(120).ReadOnlyWhen(erpLocked)
		f.Currency("price", "價格（NT$）").Decimals(0).Min(0).Required().Default(0).ReadOnlyWhen(erpLocked)
		f.Number("stock", "庫存").Min(0).Required().Default(0).ReadOnlyWhen(erpLocked)
		f.Text("barcode", "條碼").MaxLength(50)
		f.Switch("is_published", "上架").Default(false)
		f.Color("label_color", "標籤顏色").Swatches(labelSwatches...)
		f.Display("erp_updated_at", "ERP 同步時間").Value(func(rec source.Record) any { return minutesOrNil(rec["erp_updated_at"]) })
		// Written by the ERP sync only: a read-only editor shows the stored HTML (sanitised).
		f.RichText("erp_note", "ERP 備註").ReadOnly().WithoutImages().ContentCSS(storefrontCSS).
			Help("由 ERP 同步，後台唯讀。")
	})
	f.Section("商品介紹", func(f *form.Form) {
		f.HTML(`<p>撰寫商品說明前，請先參考<a href="/admin/product-categories">商品分類</a>的命名規則；圖片與標題請維持與其他商品一致。</p>`, "")
		f.RichText("description", "商品說明").Height(520).ContentCSS(storefrontCSS).MaxSize(2048).
			Help("貼上或拖放的圖片會立即上傳（JPEG、PNG、GIF、WebP，2 MB 以內）。")
		// A JSON repeater whose answers are editors: required, and without image uploads.
		f.Repeater("faqs", "常見問題", func(f *form.Form) {
			f.Text("question", "問題").Required().MaxLength(120)
			f.RichText("answer", "回答").Required().WithoutImages().Height(280).ContentCSS(storefrontCSS)
		}).Max(6)
	})
	f.Section("圖片", func(f *form.Form) {
		f.Image("cover", "封面圖")
		f.MultipleImage("gallery", "相簿").Sortable(true).MaxFiles(8).
			Extra(func(f *form.Form) { f.URL("link", "連結") })
	})
	f.Section("預購", func(f *form.Form) {
		f.Switch("is_preorder", "預購商品").Default(false)
		f.Datetime("preorder_ships_at", "預計出貨時間").Required().ShowWhen(isPreorder)
		f.Text("preorder_note", "預購說明").Required().MaxLength(255).ShowWhen(isPreorder)
	})
	// The categories in tree order (parents before their children), indented by depth: the
	// view product_category_tree computes both.
	categories := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) {
		return sqlsource.New(p.db, sqlsource.SQLite, "product_category_tree"), nil
	}, "name").Depth("depth").Sort(source.Order{Field: "tree_path"})
	f.Section("銷售與限購", func(f *form.Form) {
		f.Select("category_id", "分類").Remote(categories, nil)
		f.Number("per_order_limit", "每單限購").Min(1).Default(nil)
		f.Number("total_limit", "總限購").Min(0).Default(nil).Help("留空表示不限量；不可小於已售出數量。")
		f.Display("remaining_limit", "剩餘可售")
		f.Display("sold_count", "已售出")
	})
	isBundle := form.Eq(form.Root("is_bundle"), true)
	f.Section("組合內容", func(f *form.Form) {
		f.Switch("is_bundle", "組合商品").Default(false)
		f.RelationPicker("components", "組合內容", componentOptions(p.db)).
			Pivot(sqlsource.Pivot(p.db, sqlsource.SQLite, "product_components", "bundle_id", "component_id")).
			OrderColumn("position").ShowWhen(isBundle).
			Extra(func(e *form.Form) { e.Number("quantity", "數量").Min(1).Required() })
	})
	f.Saving(saveProduct)
	f.Deleting(func(ctx context.Context, rec source.Record) (*page.Feedback, error) {
		return productDeletionBlocker(ctx, p.db, rec)
	})
	// The demo's SQLite does not enforce foreign keys: a deleted bundle's components go with it,
	// as the workbench's cascade.
	f.Deleted(func(ctx context.Context, rec source.Record) error {
		_, err := runner(ctx, p.db).ExecContext(ctx, `DELETE FROM product_components WHERE bundle_id = ?`, rec["id"])
		return err
	})
	return nil
}

// componentOptions are the 組合內容 choices: every product but the one being edited, searched by
// name and 貨號.
func componentOptions(db *sql.DB) *source.OptionSource {
	return source.Options(func(_ context.Context, oc source.OptionContext) (source.DataSource, error) {
		if oc.Record == nil {
			return sqlsource.New(db, sqlsource.SQLite, "products"), nil
		}
		self := oc.Record["id"]
		return sqlsource.New(db, sqlsource.SQLite, "products",
			sqlsource.Scope(func(s *sqlsource.Select) { s.Where("id <> ?", self) })), nil
	}, "name").Search("name", "identifier").Column("identifier", "貨號")
}

// productDeletionBlocker keeps a product a bundle still uses (the workbench's deletionBlocker,
// its bundle part): the toast names the first such bundle by id.
func productDeletionBlocker(ctx context.Context, db *sql.DB, rec source.Record) (*page.Feedback, error) {
	var bundle string
	err := runner(ctx, db).QueryRowContext(ctx,
		`SELECT b.name FROM product_components c JOIN products b ON b.id = c.bundle_id
		 WHERE c.component_id = ? ORDER BY b.id LIMIT 1`, rec["id"]).Scan(&bundle)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return page.Toast("error", fmt.Sprintf("「%v」是組合商品「%s」的內容，請先從組合中移除再刪除。", rec["name"], bundle)), nil
}

// dbRunner is what demo hooks run their own statements on.
type dbRunner interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// runner is the transaction the hook runs in, else db. The demo has one connection: a query on
// db while a transaction holds it would wait for ever.
func runner(ctx context.Context, db *sql.DB) dbRunner {
	if tx, ok := sqlsource.Tx(ctx); ok {
		return tx
	}
	return db
}

// saveProduct is the workbench's ProductPurchaseLimits and timestamps: 總限購 may not drop
// below what was sold (the stored sold_count, never a submitted one), and 剩餘可售 follows it.
func saveProduct(_ context.Context, rec source.Record, values map[string]any) (*page.Feedback, error) {
	at := now()
	if rec["id"] == nil {
		rec["created_at"] = at
	}
	rec["updated_at"] = at
	total, limited := intValue(values["total_limit"])
	if !limited {
		rec["remaining_limit"] = nil
		return nil, nil
	}
	sold, _ := intValue(rec["sold_count"])
	if total < sold {
		return nil, page.Invalid("total_limit", "總限購 不可小於已售出數量。")
	}
	rec["remaining_limit"] = total - sold
	return nil, nil
}

// intValue reads a whole number from a form value or a column; false for nil or not a number.
func intValue(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case float64:
		return int64(n), true
	case nil:
		return 0, false
	}
	f, err := strconv.ParseFloat(fmt.Sprint(v), 64)
	return int64(f), err == nil
}

// minutesOrNil is a stored time as "2006-01-02 15:04", or nil when there is none.
func minutesOrNil(v any) any {
	if v == nil {
		return nil
	}
	return minutes(v)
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

// isPublished reads a product's is_published truthily: SQLite hands back 1, a driver may give
// true or "1".
func isPublished(row source.Record) bool {
	switch v := row["is_published"].(type) {
	case bool:
		return v
	case int64:
		return v != 0
	case string:
		return v == "1"
	}
	return false
}
