package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// categoryResource is 商品分類: brume-laravel's workbench ProductCategoryController, its 分類名稱 and
// 商品數 list in tree order with the indent (the row tools are a later feature) and its form.
type categoryResource struct{ db *sql.DB }

// categoryTreeResource is 分類排序: brume-laravel's workbench ProductCategoryTreeController, the same
// categories as 商品分類 (its Source, form and delete), put in order and moved between parents by
// dragging. The product_category_tree view computes tree_path, so the 商品分類 list follows a move
// without the workbench's orderSaved refresh.
type categoryTreeResource struct{ categoryResource }

// Grid is the 分類排序 tree: at most three levels, siblings in position.
func (c categoryTreeResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Description("拖曳調整分類的順序與層級（最多三層）。")
	g.Column("name", "分類名稱").Primary()
	g.Column("products_count", "商品數").Numeric()
	g.TreeView("parent_id", "position", grid.TreeOptions{MaxDepth: 3}).Deletable()
	return nil
}

func (c categoryResource) Source(*http.Request) source.DataSource {
	return productCounts{Source: sqlsource.New(c.db, sqlsource.SQLite, "product_categories"), db: c.db}
}

// Grid is the 商品分類 list: the rows in tree order (each parent right before its children), from
// the product_category_tree view, which also gives each row's depth for the indent. Find, save and
// delete keep using product_categories, the Resource's Source.
func (c categoryResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Source(productCounts{Source: sqlsource.New(c.db, sqlsource.SQLite, "product_category_tree"), db: c.db}).
		Description("分類以樹狀顯示層級；在編輯頁指定分類底下的商品。要調整順序請到「分類排序」。").
		DefaultSort("tree_path", false).
		Deletable()
	g.Column("name", "分類名稱").Primary().Tree("depth")
	g.Column("products_count", "商品數").Numeric()
	return nil
}

// Form is the 商品分類 form: its name, its parent (any category but itself and its descendants)
// and its products, which a save moves into it.
func (c categoryResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("name", "分類名稱").Required().MaxLength(80)
	f.Select("parent_id", "上層分類").Remote(categoryParentOptions(c.db), nil).Clearable().Placeholder("無（頂層）")
	products := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) {
		return sqlsource.New(c.db, sqlsource.SQLite, "products"), nil
	}, "name").Search("identifier", "name").Column("identifier", "商品編號")
	f.RelationPicker("products", "商品", products).
		Direct(sqlsource.Direct(c.db, sqlsource.SQLite, "products", "category_id")).
		Help("選入的商品會從原本的分類移過來；取消選取的商品會變成未分類，不會被刪除。")
	// A new category goes after its siblings, as the workbench model's creating hook.
	f.Saving(func(ctx context.Context, rec source.Record, values map[string]any) (*page.Feedback, error) {
		if rec["id"] != nil {
			return nil, nil
		}
		var last sql.NullInt64
		if err := runner(ctx, c.db).QueryRowContext(ctx,
			`SELECT MAX(position) FROM product_categories WHERE parent_id IS ?`, values["parent_id"]).Scan(&last); err != nil {
			return nil, err
		}
		rec["position"] = last.Int64 + 1
		return nil, nil
	})
	// Deleting a category leaves its products uncategorised; sub-categories must go first.
	f.Deleting(func(ctx context.Context, rec source.Record) (*page.Feedback, error) {
		var child int64
		err := runner(ctx, c.db).QueryRowContext(ctx, `SELECT id FROM product_categories WHERE parent_id = ? LIMIT 1`, rec["id"]).Scan(&child)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return page.Toast("error", fmt.Sprintf("「%v」底下還有子分類，請先刪除或移走子分類。", rec["name"])), nil
	})
	// The demo's SQLite does not enforce foreign keys: the products of a deleted category become
	// uncategorised, as the workbench's nullOnDelete.
	f.Deleted(func(ctx context.Context, rec source.Record) error {
		_, err := runner(ctx, c.db).ExecContext(ctx, `UPDATE products SET category_id = NULL WHERE category_id = ?`, rec["id"])
		return err
	})
	return nil
}

// categoryParentOptions are the 上層分類 choices: the categories in tree order, indented by depth,
// without the edited category and its descendants.
func categoryParentOptions(db *sql.DB) *source.OptionSource {
	return source.Options(func(_ context.Context, oc source.OptionContext) (source.DataSource, error) {
		if oc.Record == nil {
			return sqlsource.New(db, sqlsource.SQLite, "product_category_tree"), nil
		}
		self := oc.Record["id"]
		return sqlsource.New(db, sqlsource.SQLite, "product_category_tree",
			sqlsource.Scope(func(s *sqlsource.Select) { s.Where("id NOT IN ("+categorySubtree+")", self) })), nil
	}, "name").Depth("depth").Sort(source.Order{Field: "tree_path"})
}

// categorySubtree selects a category's id (the one argument) and the ids of all its descendants.
const categorySubtree = `WITH RECURSIVE subtree (id) AS (
	SELECT ? UNION ALL SELECT c.id FROM product_categories c JOIN subtree s ON c.parent_id = s.id
) SELECT id FROM subtree`

// productCounts is the categories source with each listed row's 商品數 (products_count) added: one
// grouped query per page of rows, never one per row. Find, and so the form, reads the plain row.
type productCounts struct {
	*sqlsource.Source
	db *sql.DB
}

func (p productCounts) Query(ctx context.Context, q source.Query) (source.Result, error) {
	res, err := p.Source.Query(ctx, q)
	if err != nil || len(res.Rows) == 0 {
		return res, err
	}
	ids := make([]any, len(res.Rows))
	for i, row := range res.Rows {
		ids[i] = row["id"]
		row["products_count"] = int64(0)
	}
	rows, err := runner(ctx, p.db).QueryContext(ctx,
		`SELECT category_id, COUNT(*) FROM products WHERE category_id IN (?`+strings.Repeat(", ?", len(ids)-1)+`) GROUP BY category_id`, ids...)
	if err != nil {
		return res, err
	}
	defer rows.Close()
	counts := map[int64]int64{}
	for rows.Next() {
		var id, n int64
		if err := rows.Scan(&id, &n); err != nil {
			return res, err
		}
		counts[id] = n
	}
	if err := rows.Err(); err != nil {
		return res, err
	}
	for _, row := range res.Rows {
		if id, ok := row["id"].(int64); ok {
			row["products_count"] = counts[id]
		}
	}
	return res, nil
}
