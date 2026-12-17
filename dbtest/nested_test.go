package dbtest

import (
	"context"
	"database/sql"
	"errors"
	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/gormsource"
	"github.com/brume-ui/brume-go/source/sqlsource"
	"testing"
	"time"
)

func TestChildLifecycle(t *testing.T) {
	ctx := context.Background()
	d := sqlsource.SQLite
	db := Open(t, d)
	childTables(t, db, d)
	exec(t, db, d, "ALTER TABLE product_components ADD deleted_at DATETIME")
	store := sqlsource.Pivot(db, d, "product_components", "bundle_id", "component_id").SoftDelete("deleted_at").RestoreRemoved()
	exec(t, db, d, "INSERT INTO product_components (bundle_id,component_id,note) VALUES (1,2,'a'),(3,2,'b')")
	if err := store.Save(ctx, "1", source.ChildDiff{Removed: []string{"2"}}); err != nil {
		t.Fatal(err)
	}
	if len(childIDs(t, store, "1", "")) != 0 || len(childIDs(t, store, "3", "")) != 1 {
		t.Fatal("bad scope")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM product_components WHERE deleted_at IS NOT NULL").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if err := store.Save(ctx, "1", source.ChildDiff{Rows: []source.ChildWrite{{ID: "2", Values: source.Record{"note": "restored"}}}}); err != nil {
		t.Fatal(err)
	}
	rows, err := store.Children(ctx, "1", "")
	if err != nil || len(rows) != 1 || rows[0].Values["note"] != "restored" {
		t.Fatal(rows, err)
	}
	lines := sqlsource.HasMany(db, d, "order_lines", "order_id")
	stop := errors.New("abort")
	err = sqlsource.New(db, d, "items").InTx(ctx, func(ctx context.Context) error {
		ids, err := lines.SaveIDs(ctx, "5", source.ChildDiff{Rows: []source.ChildWrite{{Values: source.Record{"name": "A"}}, {Values: source.Record{"name": "B"}}}})
		if err != nil || len(ids) != 2 || ids[0] == ids[1] {
			t.Fatal(ids, err)
		}
		return stop
	})
	if !errors.Is(err, stop) || len(childIDs(t, lines, "5", "")) != 0 {
		t.Fatal("failed to roll back", err)
	}
}

type pool struct{ db *sql.DB }

func (p pool) DB() (*sql.DB, error) { return p.db, nil }
func TestPoolBridge(t *testing.T) {
	db := Open(t, sqlsource.SQLite)
	src, err := gormsource.New(pool{db}, sqlsource.SQLite, "items", sqlsource.Scope(func(s *sqlsource.Select) { s.Where("tenant = ?", 2) }))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id, err := src.Create(ctx, source.Record{"name": "Ada", "tenant": 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.Find(ctx, id); !errors.Is(err, source.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestSQLSpecialFilters(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		exec(t, db, d, "DROP TABLE IF EXISTS special_filters")
		exec(t, db, d, "CREATE TABLE special_filters (id INTEGER PRIMARY KEY, stamp DATE, tags VARCHAR(80), doc TEXT)")
		exec(t, db, d, `INSERT INTO special_filters VALUES (1,'2026-12-07','ab,c','{"user":{"name":"Ada"}}')`)
		src := sqlsource.New(db, d, "special_filters")
		for _, c := range []source.Condition{{Field: "stamp", Op: source.Year, Value: "2026"}, {Field: "stamp", Op: source.Month, Value: "12"}, {Field: "stamp", Op: source.Day, Value: "07"}, {Field: "tags", Op: source.FindInSet, Value: "c"}, {Field: "doc", Op: source.JSONEq, JSONPath: "user.name", Value: "Ada"}} {
			r, err := src.Query(context.Background(), source.Query{Conditions: []source.Condition{c}, Limit: 2})
			if err != nil || len(r.Rows) != 1 {
				t.Fatal(c, err, r)
			}
		}
	})
}

func TestSharedDraftStore(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		store := brume.SQLDraftStore{DB: db, Dialect: d}
		ctx := context.Background()
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		for _, val := range []string{"first", "second"} {
			if err := store.Put(ctx, "key", []byte(val), now.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
		other := brume.SQLDraftStore{DB: db, Dialect: d}
		b, err := other.Read(ctx, "key")
		if err != nil || string(b) != "second" {
			t.Fatal(err, string(b))
		}
		if err := store.Prune(ctx, now.Add(2*time.Hour)); err != nil {
			t.Fatal(err)
		}
		b, err = other.Read(ctx, "key")
		if err != nil || b != nil {
			t.Fatal(err, b)
		}
	})
}
