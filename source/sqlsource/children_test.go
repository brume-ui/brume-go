package sqlsource_test

import (
	"slices"
	"testing"

	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

func TestChildrenSQL(t *testing.T) {
	const sq, pg, my = sqlsource.SQLite, sqlsource.Postgres, sqlsource.MySQL
	scope := sqlsource.Scope(func(s *sqlsource.Select) { s.Where("tenant = ?", 9) })

	hm := sqlsource.HasMany(nil, sq, "items", "order_id", scope)
	q, a := hm.BuildChildrenSelect(int64(1), "position", false)
	check(t, q, a, `SELECT * FROM "items" WHERE (tenant = ?) AND "order_id" = ? ORDER BY "position" ASC, "id" ASC`, 9, int64(1))
	q, a = hm.BuildChildrenSelect(int64(1), "", false)
	check(t, q, a, `SELECT * FROM "items" WHERE (tenant = ?) AND "order_id" = ? ORDER BY "id" ASC`, 9, int64(1))
	q, a = sqlsource.HasMany(nil, pg, "items", "order_id").BuildChildrenSelect(int64(1), "position", true)
	check(t, q, a, `SELECT * FROM "items" WHERE "order_id" = $1 ORDER BY "position" ASC, "id" ASC FOR UPDATE`, int64(1))
	q, a = sqlsource.HasMany(nil, my, "items", "order_id", sqlsource.Columns("name")).BuildChildrenSelect(int64(1), "", true)
	check(t, q, a, "SELECT `name`, `id` FROM `items` WHERE `order_id` = ? ORDER BY `id` ASC FOR UPDATE", int64(1))
	q, a = sqlsource.HasMany(nil, sq, "items", "order_id").BuildChildrenSelect(int64(1), "", true)
	check(t, q, a, `SELECT * FROM "items" WHERE "order_id" = ? ORDER BY "id" ASC`, int64(1)) // SQLite has no lock

	q, a = hm.BuildChildrenRemove(int64(1), []string{"3", "004"})
	check(t, q, a, `DELETE FROM "items" WHERE (tenant = ?) AND "id" IN (?, ?) AND "order_id" = ?`, 9, int64(3), int64(4), int64(1))
	q, a = hm.BuildChildrenUpdate(int64(1), source.ChildWrite{ID: "3", Exists: true, Values: source.Record{"qty": 2, "order_id": 77, "id": 5}})
	check(t, q, a, `UPDATE "items" SET "qty" = ? WHERE (tenant = ?) AND "id" IN (?) AND "order_id" = ?`, 2, 9, int64(3), int64(1))
	q, a, err := hm.BuildChildrenInsert(int64(1), source.ChildWrite{Values: source.Record{"qty": 2, "order_id": 77}})
	if err != nil {
		t.Fatal(err)
	}
	check(t, q, a, `INSERT INTO "items" ("order_id", "qty") VALUES (?, ?)`, int64(1), 2)

	pv := sqlsource.Pivot(nil, pg, "product_components", "bundle_id", "component_id")
	q, a = pv.BuildChildrenSelect(int64(1), "position", true)
	check(t, q, a, `SELECT * FROM "product_components" WHERE "bundle_id" = $1 ORDER BY "position" ASC, "component_id" ASC FOR UPDATE`, int64(1))
	q, a = pv.BuildChildrenRemove(int64(1), []string{"5"})
	check(t, q, a, `DELETE FROM "product_components" WHERE "component_id" IN ($1) AND "bundle_id" = $2`, int64(5), int64(1))
	q, a = pv.BuildChildrenUpdate(int64(1), source.ChildWrite{ID: "5", Exists: true, Values: source.Record{"quantity": 3}})
	check(t, q, a, `UPDATE "product_components" SET "quantity" = $1 WHERE "component_id" IN ($2) AND "bundle_id" = $3`, 3, int64(5), int64(1))
	if q, _ = pv.BuildChildrenUpdate(int64(1), source.ChildWrite{ID: "5", Exists: true}); q != "" {
		t.Errorf("an update without columns built %q", q)
	}
	q, a, err = pv.BuildChildrenInsert(int64(1), source.ChildWrite{ID: "5", Values: source.Record{"quantity": 3}})
	if err != nil {
		t.Fatal(err)
	}
	check(t, q, a, `INSERT INTO "product_components" ("bundle_id", "component_id", "quantity") VALUES ($1, $2, $3)`, int64(1), int64(5), 3)
	if _, _, err = pv.BuildChildrenInsert(int64(1), source.ChildWrite{}); err == nil {
		t.Error("a pivot insert without a related id built")
	}
	sp := sqlsource.Pivot(nil, my, "tags", "post", "tag", sqlsource.StringKey("tag"), sqlsource.StringParent())
	q, a = sp.BuildChildrenRemove("p1", []string{"x"})
	check(t, q, a, "DELETE FROM `tags` WHERE `tag` IN (?) AND `post` = ?", "x", "p1")

	dr := sqlsource.Direct(nil, my, "products", "category_id", scope)
	q, a = dr.BuildChildrenRemove(int64(1), []string{"3"})
	check(t, q, a, "UPDATE `products` SET `category_id` = NULL WHERE (tenant = ?) AND `id` IN (?) AND `category_id` = ?", 9, int64(3), int64(1))
	q, a = dr.BuildChildrenUpdate(int64(1), source.ChildWrite{ID: "3", Values: source.Record{"category_id": 99}})
	check(t, q, a, "UPDATE `products` SET `category_id` = ? WHERE (tenant = ?) AND `id` IN (?)", int64(1), 9, int64(3))
}

func TestChildrenIdentifiers(t *testing.T) {
	const bad = `sqlsource: invalid identifier "x; drop"`
	mustPanic(t, bad, func() { sqlsource.HasMany(nil, sqlsource.SQLite, "x; drop", "fk") })
	mustPanic(t, bad, func() { sqlsource.HasMany(nil, sqlsource.SQLite, "t", "x; drop") })
	mustPanic(t, bad, func() { sqlsource.Direct(nil, sqlsource.SQLite, "t", "x; drop") })
	mustPanic(t, bad, func() { sqlsource.Pivot(nil, sqlsource.SQLite, "t", "a", "x; drop") })
	mustPanic(t, bad, func() { sqlsource.Pivot(nil, sqlsource.SQLite, "t", "x; drop", "b") })
	// Key replaces the related column as the link row's key: refused (StringKey of it is allowed).
	const key = `sqlsource: a pivot's key must be its related column "component_id" (use StringKey("component_id") for string ids)`
	mustPanic(t, key, func() { sqlsource.Pivot(nil, sqlsource.SQLite, "t", "bundle_id", "component_id", sqlsource.Key("id")) })
	mustPanic(t, key, func() {
		sqlsource.Pivot(nil, sqlsource.SQLite, "t", "bundle_id", "component_id", sqlsource.StringKey("id"))
	})
	sqlsource.Pivot(nil, sqlsource.SQLite, "t", "bundle_id", "component_id", sqlsource.StringKey("component_id"))
	mustPanic(t, bad, func() {
		sqlsource.HasMany(nil, sqlsource.SQLite, "t", "fk").BuildChildrenSelect(int64(1), "x; drop", false)
	})
	mustPanic(t, `sqlsource: invalid identifier "t.fk" (a key or column is a bare column name)`, func() {
		sqlsource.HasMany(nil, sqlsource.SQLite, "t", "t.fk")
	})
}

func TestChildrenIdentityColumns(t *testing.T) {
	var _ source.ChildIdentity = (*sqlsource.Children)(nil)
	for _, tc := range []struct {
		store *sqlsource.Children
		want  []string
	}{
		{sqlsource.Pivot(nil, sqlsource.SQLite, "product_components", "bundle_id", "component_id"), []string{"bundle_id", "component_id"}},
		{sqlsource.HasMany(nil, sqlsource.SQLite, "items", "order_id"), []string{"order_id", "id"}},
		{sqlsource.Direct(nil, sqlsource.SQLite, "products", "category_id", sqlsource.StringKey("code")), []string{"category_id", "code"}},
	} {
		if got := tc.store.IdentityColumns(); !slices.Equal(got, tc.want) {
			t.Errorf("identity = %v, want %v", got, tc.want)
		}
	}
}
