package brume_test

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// The README's ordering and tree snippets. They compile; none needs a database.

func ExampleGrid_Orderable() {
	_ = func(r *http.Request, g *grid.Grid, db *sql.DB) error {
		g.Source(sqlsource.New(db, sqlsource.Postgres, "banners")).
			Orderable("position", false).
			ReorderLabel("title").
			OrderSaved(func(ctx context.Context, changed []string) error {
				// changed holds the normalized keys of the rows whose position changed.
				if len(changed) > 100 {
					return page.Invalid("ids", "Too many banners moved at once.")
				}
				return nil
			})
		g.Column("title", "Title").Primary()
		return nil
	}
}

func ExampleGrid_TreeView() {
	_ = func(r *http.Request, g *grid.Grid, db *sql.DB) error {
		g.Source(sqlsource.New(db, sqlsource.Postgres, "nav_nodes")).
			TreeView("parent_id", "position", grid.TreeOptions{
				MaxDepth: 3,
				Root:     0, // the stored parent of a top-level row (nil is NULL)
				AddChild: func(row source.Record) bool { return row["kind"] != "link" },
			}).
			Deletable()
		g.Column("title", "Title").Primary()
		return nil
	}
}

func ExampleColumn_Tree() {
	_ = func(r *http.Request, g *grid.Grid, db *sql.DB) error {
		// A flat list, already in tree order, with a depth column: the title is indented.
		g.Source(sqlsource.New(db, sqlsource.Postgres, "categories_sorted"))
		g.Column("name", "Name").Primary().Tree("depth")
		return nil
	}
}
