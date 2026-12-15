package dbtest

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

func autoPK(d sqlsource.Dialect) string {
	switch d {
	case sqlsource.Postgres:
		return "BIGSERIAL PRIMARY KEY"
	case sqlsource.MySQL:
		return "BIGINT AUTO_INCREMENT PRIMARY KEY"
	}
	return "INTEGER PRIMARY KEY AUTOINCREMENT"
}

// exec runs statements written with "?" placeholders.
func exec(t *testing.T, db *sql.DB, d sqlsource.Dialect, query string, args ...any) {
	t.Helper()
	if d == sqlsource.Postgres {
		for n := 1; strings.Contains(query, "?"); n++ {
			query = strings.Replace(query, "?", fmt.Sprintf("$%d", n), 1)
		}
	}
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("%v: %s: %v", d, query, err)
	}
}

func childTables(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
	t.Helper()
	for _, name := range []string{"order_lines", "product_components", "linked_products"} {
		exec(t, db, d, "DROP TABLE IF EXISTS "+name)
	}
	exec(t, db, d, "CREATE TABLE order_lines (id "+autoPK(d)+", order_id BIGINT NOT NULL, name VARCHAR(50), qty INTEGER, position INTEGER)")
	exec(t, db, d, "CREATE TABLE product_components (bundle_id BIGINT NOT NULL, component_id BIGINT NOT NULL, quantity INTEGER, note VARCHAR(50), position INTEGER, PRIMARY KEY (bundle_id, component_id))")
	exec(t, db, d, "CREATE TABLE linked_products (id "+autoPK(d)+", name VARCHAR(50), group_id BIGINT NULL)")
}

func childIDs(t *testing.T, store source.ChildStore, parent, order string) []string {
	t.Helper()
	kids, err := store.Children(context.Background(), parent, order)
	if err != nil {
		t.Fatalf("Children(%s): %v", parent, err)
	}
	out := []string{}
	for _, k := range kids {
		out = append(out, k.ID)
	}
	return out
}

func text(v any) string { return fmt.Sprint(v) }

func TestHasManyStore(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		childTables(t, db, d)
		for i, row := range []struct {
			order int
			name  string
			pos   int
		}{{1, "c", 2}, {1, "a", 0}, {1, "b", 1}, {2, "other", 0}} {
			exec(t, db, d, "INSERT INTO order_lines (order_id, name, qty, position) VALUES (?, ?, ?, ?)", row.order, row.name, i+1, row.pos)
		}
		store := sqlsource.HasMany(db, d, "order_lines", "order_id")
		var tx source.Transactor = sqlsource.New(db, d, "order_lines")
		ctx := context.Background()

		if got := childIDs(t, store, "1", "position"); !reflect.DeepEqual(got, []string{"2", "3", "1"}) {
			t.Fatalf("children of 1 by position: %v", got)
		}
		if got := childIDs(t, store, "1", ""); !reflect.DeepEqual(got, []string{"1", "2", "3"}) {
			t.Fatalf("children of 1 by id: %v", got)
		}
		if got := childIDs(t, store, "2", "position"); !reflect.DeepEqual(got, []string{"4"}) {
			t.Fatalf("children of 2: %v", got)
		}
		// Inside a transaction the same read is locked (FOR UPDATE where the database has it).
		if err := tx.InTx(ctx, func(ctx context.Context) error {
			if kids, err := store.Children(ctx, "1", "position"); err != nil || len(kids) != 3 {
				t.Errorf("locked read: %v %v", kids, err)
			}
			return store.Save(ctx, "1", source.ChildDiff{
				Removed: []string{"2"},
				Rows: []source.ChildWrite{
					{ID: "3", Exists: true, Values: source.Record{"name": "b2"}},
					{Values: source.Record{"name": "new", "qty": 9, "position": 3, "order_id": 2}}, // order_id is overridden
				},
			})
		}); err != nil {
			t.Fatal(err)
		}
		kids, err := store.Children(ctx, "1", "position")
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, k := range kids {
			names = append(names, text(k.Values["name"]))
		}
		if !reflect.DeepEqual(names, []string{"b2", "c", "new"}) {
			t.Errorf("after save: %v", names)
		}
		if kids[0].ID != "3" || text(kids[0].Values["qty"]) != "3" {
			t.Errorf("update changed more than name: %+v", kids[0])
		}
		if got := childIDs(t, store, "2", ""); !reflect.DeepEqual(got, []string{"4"}) {
			t.Errorf("parent 2 touched: %v", got)
		}
		// A removed id of another parent deletes nothing.
		if err := store.Save(ctx, "1", source.ChildDiff{Removed: []string{"4"}}); err != nil {
			t.Fatal(err)
		}
		if got := childIDs(t, store, "2", ""); !reflect.DeepEqual(got, []string{"4"}) {
			t.Errorf("foreign removal deleted parent 2's row: %v", got)
		}
		// An update of another parent's row changes nothing.
		if err := store.Save(ctx, "1", source.ChildDiff{Rows: []source.ChildWrite{{ID: "4", Exists: true, Values: source.Record{"name": "hijack"}}}}); err != nil {
			t.Fatal(err)
		}
		kids, _ = store.Children(ctx, "2", "")
		if text(kids[0].Values["name"]) != "other" {
			t.Errorf("foreign update wrote: %v", kids[0].Values)
		}
	})
}

func TestPivotStore(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		childTables(t, db, d)
		for _, r := range [][]any{{1, 10, 1, "keep", 0}, {1, 11, 1, "gone", 1}, {2, 10, 5, "other", 0}} {
			exec(t, db, d, "INSERT INTO product_components (bundle_id, component_id, quantity, note, position) VALUES (?, ?, ?, ?, ?)", r...)
		}
		store := sqlsource.Pivot(db, d, "product_components", "bundle_id", "component_id")
		ctx := context.Background()
		if got := childIDs(t, store, "1", "position"); !reflect.DeepEqual(got, []string{"10", "11"}) {
			t.Fatalf("children: %v", got)
		}
		err := store.Save(ctx, "1", source.ChildDiff{
			Removed: []string{"11"},
			Rows: []source.ChildWrite{
				{ID: "10", Exists: true, Values: source.Record{"quantity": 4, "position": 1}},
				{ID: "12", Values: source.Record{"quantity": 2, "position": 0}},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		kids, _ := store.Children(ctx, "1", "position")
		if len(kids) != 2 || kids[0].ID != "12" || kids[1].ID != "10" {
			t.Fatalf("after save: %+v", kids)
		}
		if text(kids[1].Values["quantity"]) != "4" || text(kids[1].Values["note"]) != "keep" {
			t.Errorf("update lost the undeclared column or the change: %v", kids[1].Values)
		}
		if text(kids[0].Values["quantity"]) != "2" {
			t.Errorf("insert: %v", kids[0].Values)
		}
		other, _ := store.Children(ctx, "2", "")
		if len(other) != 1 || text(other[0].Values["quantity"]) != "5" || text(other[0].Values["note"]) != "other" {
			t.Errorf("parent 2 touched: %+v", other)
		}
	})
}

func TestDirectStore(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		childTables(t, db, d)
		for _, r := range [][]any{{"a", 1}, {"b", 1}, {"c", 2}, {"d", nil}} {
			exec(t, db, d, "INSERT INTO linked_products (name, group_id) VALUES (?, ?)", r...)
		}
		store := sqlsource.Direct(db, d, "linked_products", "group_id")
		ctx := context.Background()
		if got := childIDs(t, store, "1", ""); !reflect.DeepEqual(got, []string{"1", "2"}) {
			t.Fatalf("children: %v", got)
		}
		// Keep 1, deselect 2, select 3 (parent 2's) and 4 (free).
		err := store.Save(ctx, "1", source.ChildDiff{
			Removed: []string{"2"},
			Rows:    []source.ChildWrite{{ID: "1", Exists: true}, {ID: "3"}, {ID: "4"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := childIDs(t, store, "1", ""); !reflect.DeepEqual(got, []string{"1", "3", "4"}) {
			t.Errorf("after save: %v", got)
		}
		var group sql.NullInt64
		if err := db.QueryRow("SELECT group_id FROM linked_products WHERE id = 2").Scan(&group); err != nil || group.Valid {
			t.Errorf("deselected row group_id %v %v", group, err)
		}
		if got := childIDs(t, store, "2", ""); len(got) != 0 {
			t.Errorf("row 3 stayed with parent 2: %v", got)
		}
	})
}

func TestChildStoreOtherDatabase(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		childTables(t, db, d)
		other := Open(t, d)
		childTables(t, other, d)
		exec(t, other, d, "INSERT INTO order_lines (order_id, name) VALUES (1, 'x')")
		store := sqlsource.HasMany(other, d, "order_lines", "order_id")
		var tx source.Transactor = sqlsource.New(db, d, "items")
		err := tx.InTx(context.Background(), func(ctx context.Context) error {
			if _, err := store.Children(ctx, "1", ""); err == nil {
				t.Error("Children on another database was accepted")
			}
			return store.Save(ctx, "1", source.ChildDiff{
				Removed: []string{"1"},
				Rows:    []source.ChildWrite{{Values: source.Record{"name": "y"}}},
			})
		})
		if err == nil {
			t.Fatal("Save on another database was accepted")
		}
		var n int
		if err := other.QueryRow("SELECT COUNT(*) FROM order_lines").Scan(&n); err != nil || n != 1 {
			t.Errorf("rows after the refused save: %d %v", n, err)
		}
		// Without a foreign transaction the same store works.
		if err := store.Save(context.Background(), "1", source.ChildDiff{Rows: []source.ChildWrite{{Values: source.Record{"name": "y"}}}}); err != nil {
			t.Errorf("Save outside a transaction: %v", err)
		}
	})
}
