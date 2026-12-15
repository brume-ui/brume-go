package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// navMenuResource is 網站選單: brume-laravel's workbench NavMenuController, a two-level tree put in
// order and moved between parents by dragging.
type navMenuResource struct{ db *sql.DB }

func (n navMenuResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(n.db, sqlsource.SQLite, "nav_menus")
}

// Grid is the 網站選單 tree: at most two levels, siblings in "order".
func (n navMenuResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Description("拖曳調整順序，或拖到另一個選單底下成為子項（最多兩層）。")
	g.Column("name", "名稱").Primary()
	g.Column("url", "網址")
	// 停用 only on a switched-off menu; an enabled one shows nothing.
	g.Column("enabled", "狀態").Display(func(v any, _ source.Record) any {
		if on, ok := v.(bool); on || (!ok && v != nil && fmt.Sprint(v) != "0") {
			return nil
		}
		return "停用"
	}).Badge("warning")
	g.TreeView("parent_id", "order", grid.TreeOptions{MaxDepth: 2}).Deletable()
	return nil
}

// Form is the 網站選單 form. Only a root menu can be a parent (two levels), and a menu that has
// sub-menus stays a root.
func (n navMenuResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("name", "名稱").Required().MaxLength(80)
	f.Select("parent_id", "上層選單").Remote(navMenuParentOptions(n.db), nil).Clearable().Placeholder("無（頂層）")
	f.Text("url", "網址").MaxLength(255)
	f.Switch("enabled", "啟用").Default(true)
	f.Deleting(func(ctx context.Context, rec source.Record) (*page.Feedback, error) {
		var child int64
		err := runner(ctx, n.db).QueryRowContext(ctx, `SELECT id FROM nav_menus WHERE parent_id = ? LIMIT 1`, rec["id"]).Scan(&child)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return page.Toast("error", fmt.Sprintf("「%v」底下還有子項，請先刪除或移走子項。", rec["name"])), nil
	})
	return nil
}

// navMenuParentOptions are the 上層選單 choices: the root menus in order, without the edited menu,
// and none at all for a menu that has sub-menus.
func navMenuParentOptions(db *sql.DB) *source.OptionSource {
	return source.Options(func(ctx context.Context, oc source.OptionContext) (source.DataSource, error) {
		var scope func(s *sqlsource.Select)
		if oc.Record == nil {
			scope = func(s *sqlsource.Select) { s.Where("parent_id IS NULL") }
		} else {
			self := oc.Record["id"]
			var child int64
			err := db.QueryRowContext(ctx, `SELECT id FROM nav_menus WHERE parent_id = ? LIMIT 1`, self).Scan(&child)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				scope = func(s *sqlsource.Select) { s.Where("parent_id IS NULL AND id <> ?", self) }
			case err != nil:
				return nil, err
			default:
				scope = func(s *sqlsource.Select) { s.Where("1 = 0") }
			}
		}
		return sqlsource.New(db, sqlsource.SQLite, "nav_menus", sqlsource.Scope(scope)), nil
	}, "name").Sort(source.Order{Field: "order"}, source.Order{Field: "id"})
}
