package dbtest

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

type item struct {
	name, code string
	amount     int
	createdAt  string
	tenant     int
}

// seed inserts items in order; their ids are 1, 2, 3, …
func seed(t *testing.T, db *sql.DB, d sqlsource.Dialect, items ...item) {
	t.Helper()
	q := "INSERT INTO items (name, code, amount, created_at, tenant) VALUES (?, ?, ?, ?, ?)"
	if d == sqlsource.Postgres {
		q = "INSERT INTO items (name, code, amount, created_at, tenant) VALUES ($1, $2, $3, $4, $5)"
	}
	for _, it := range items {
		if it.createdAt == "" {
			it.createdAt = "2026-01-01 12:00:00"
		}
		if _, err := db.Exec(q, it.name, it.code, it.amount, it.createdAt, it.tenant); err != nil {
			t.Fatalf("seed %v: %v", it, err)
		}
	}
}

// ids returns the rows' keys, normalized, in row order.
func ids(t *testing.T, rows []source.Record) []string {
	t.Helper()
	out := []string{}
	for _, r := range rows {
		k, ok := source.NormalizeKey(source.Key{Field: "id", Integer: true}, r["id"])
		if !ok {
			t.Fatalf("row id %#v is not a key", r["id"])
		}
		out = append(out, k)
	}
	return out
}

func query(t *testing.T, s source.DataSource, q source.Query) source.Result {
	t.Helper()
	res, err := s.Query(context.Background(), q)
	if err != nil {
		t.Fatalf("Query(%+v): %v", q, err)
	}
	return res
}

func TestQueryPagingCountSort(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		seed(t, db, d,
			item{name: "a", amount: 30}, item{name: "b", amount: 10}, item{name: "c", amount: 50},
			item{name: "d", amount: 20}, item{name: "e", amount: 40})
		s := sqlsource.New(db, d, "items")

		res := query(t, s, source.Query{Sort: []source.Order{{Field: "amount", Desc: true}}, Offset: 1, Limit: 2})
		if got := ids(t, res.Rows); !slices.Equal(got, []string{"5", "1"}) || res.Total != 5 {
			t.Errorf("page = %v total %d; want [5 1] total 5", got, res.Total)
		}
		res = query(t, s, source.Query{
			Conditions: []source.Condition{{Field: "amount", Op: source.Gte, Value: 20}},
			Sort:       []source.Order{{Field: "amount"}},
			Limit:      2,
		})
		if got := ids(t, res.Rows); !slices.Equal(got, []string{"4", "1"}) || res.Total != 4 {
			t.Errorf("filtered page = %v total %d; want [4 1] total 4", got, res.Total)
		}
		res = query(t, s, source.Query{Sort: []source.Order{{Field: "name"}}, NoCount: true})
		if got := ids(t, res.Rows); !slices.Equal(got, []string{"1", "2", "3", "4", "5"}) || res.Total != 0 {
			t.Errorf("all = %v total %d; want 5 rows, total 0 (NoCount)", got, res.Total)
		}
		res = query(t, s, source.Query{Keys: []string{"03", "1", "nope"}, Sort: []source.Order{{Field: "id"}}})
		if got := ids(t, res.Rows); !slices.Equal(got, []string{"1", "3"}) || res.Total != 2 {
			t.Errorf("keys = %v total %d; want [1 3] total 2", got, res.Total)
		}
		res = query(t, s, source.Query{Keys: []string{}})
		if len(res.Rows) != 0 || res.Total != 0 || res.Rows == nil {
			t.Errorf("empty keys = %#v; want no rows", res)
		}
	})
}

func TestSearchEscapesWildcards(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		seed(t, db, d, item{name: "a%b"}, item{name: "a_b"}, item{name: "a!b"}, item{name: "axb"})
		s := sqlsource.New(db, d, "items")
		for term, want := range map[string][]string{
			"%":   {"1"},
			"_":   {"2"},
			"!":   {"3"},
			"A":   {"1", "2", "3", "4"},
			"x":   {"4"},
			"a%":  {"1"},
			"!b":  {"3"},
			"zzz": {},
		} {
			res := query(t, s, source.Query{
				Search: &source.Search{Term: term, Fields: []string{"name", "code"}},
				Sort:   []source.Order{{Field: "id"}},
			})
			if got := ids(t, res.Rows); !slices.Equal(got, want) || res.Total != len(want) {
				t.Errorf("search %q = %v total %d; want %v", term, got, res.Total, want)
			}
		}
	})
}

func str(s string) *string { return &s }

func TestEveryOpAgainstDB(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		seed(t, db, d,
			item{name: "Apple pie", code: "A-1", amount: 10, createdAt: "2026-01-01 08:00:00"},
			item{name: "banana", code: "B_2", amount: 20, createdAt: "2026-01-02 23:59:59"},
			item{name: "cherry 50%", code: "C-3", amount: 30, createdAt: "2026-01-03 00:00:00"},
			item{name: "apple", code: "A-4", amount: 40, createdAt: "2026-01-04 12:00:00"},
		)
		s := sqlsource.New(db, d, "items")
		cases := []struct {
			c    source.Condition
			want []string
		}{
			{source.Condition{Field: "amount", Op: source.Eq, Value: 20}, []string{"2"}},
			{source.Condition{Field: "code", Op: source.Eq, Value: "C-3"}, []string{"3"}},
			{source.Condition{Field: "amount", Op: source.Ne, Value: 20}, []string{"1", "3", "4"}},
			{source.Condition{Field: "name", Op: source.Like, Value: "pple"}, []string{"1", "4"}},
			{source.Condition{Field: "name", Op: source.Like, Value: "50%"}, []string{"3"}},
			{source.Condition{Field: "code", Op: source.Like, Value: "_"}, []string{"2"}},
			{source.Condition{Field: "name", Op: source.ILike, Value: "APPLE"}, []string{"1", "4"}},
			{source.Condition{Field: "name", Op: source.StartsWith, Value: "ban"}, []string{"2"}}, // LIKE case follows the database
			{source.Condition{Field: "code", Op: source.StartsWith, Value: "A-"}, []string{"1", "4"}},
			{source.Condition{Field: "name", Op: source.EndsWith, Value: "%"}, []string{"3"}},
			{source.Condition{Field: "amount", Op: source.Gt, Value: 20}, []string{"3", "4"}},
			{source.Condition{Field: "amount", Op: source.Lt, Value: 20}, []string{"1"}},
			{source.Condition{Field: "amount", Op: source.Gte, Value: 20}, []string{"2", "3", "4"}},
			{source.Condition{Field: "amount", Op: source.Lte, Value: 20}, []string{"1", "2"}},
			{source.Condition{Field: "code", Op: source.In, Values: []any{"A-1", "C-3", "Z"}}, []string{"1", "3"}},
			{source.Condition{Field: "code", Op: source.In}, []string{}},
			{source.Condition{Field: "amount", Op: source.NotIn, Values: []any{10, 40}}, []string{"2", "3"}},
			{source.Condition{Field: "amount", Op: source.NotIn}, []string{"1", "2", "3", "4"}},
			{source.Condition{Field: "amount", Op: source.Between, Start: str("15"), End: str("30")}, []string{"2", "3"}},
			{source.Condition{Field: "amount", Op: source.Between, Start: str("30")}, []string{"3", "4"}},
			{source.Condition{Field: "amount", Op: source.Between, End: str("10")}, []string{"1"}},
			{source.Condition{Field: "created_at", Op: source.DateEq, Value: "2026-01-02"}, []string{"2"}},
			{source.Condition{Field: "created_at", Op: source.DateBetween, Start: str("2026-01-02"), End: str("2026-01-03")}, []string{"2", "3"}},
			{source.Condition{Field: "created_at", Op: source.DateBetween, Start: str("2026-01-03")}, []string{"3", "4"}},
			{source.Condition{Field: "created_at", Op: source.DateBetween, End: str("2026-01-01")}, []string{"1"}},
		}
		ops := map[source.Op]bool{}
		for _, c := range cases {
			ops[c.c.Op] = true
			res := query(t, s, source.Query{Conditions: []source.Condition{c.c}, Sort: []source.Order{{Field: "id"}}})
			if got := ids(t, res.Rows); !slices.Equal(got, c.want) || res.Total != len(c.want) {
				t.Errorf("%+v = %v total %d; want %v", c.c, got, res.Total, c.want)
			}
		}
		if len(ops) != 15 {
			t.Errorf("covered %d ops; want 15", len(ops))
		}
	})
}

func tenantScope(s *sqlsource.Select) { s.Where("tenant = ?", 1) }

func TestScopeAppliesToKeysLookup(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		ctx := context.Background()
		seed(t, db, d,
			item{name: "one", tenant: 1}, item{name: "two", tenant: 2},
			item{name: "three", tenant: 1}, item{name: "four", tenant: 2})
		s := sqlsource.New(db, d, "items", sqlsource.Scope(tenantScope))

		if res := query(t, s, source.Query{Sort: []source.Order{{Field: "id"}}}); !slices.Equal(ids(t, res.Rows), []string{"1", "3"}) || res.Total != 2 {
			t.Errorf("scoped query = %v total %d", ids(t, res.Rows), res.Total)
		}
		if res := query(t, s, source.Query{Keys: []string{"1", "2"}}); !slices.Equal(ids(t, res.Rows), []string{"1"}) {
			t.Errorf("scoped keys = %v; want [1]", ids(t, res.Rows))
		}
		if _, err := s.Find(ctx, "2"); !errors.Is(err, source.ErrNotFound) {
			t.Errorf("Find(tenant 2) err = %v; want ErrNotFound", err)
		}
		if _, err := s.Find(ctx, "99"); !errors.Is(err, source.ErrNotFound) {
			t.Errorf("Find(absent) err = %v; want ErrNotFound", err)
		}
		if _, err := s.Find(ctx, "x"); !errors.Is(err, source.ErrNotFound) {
			t.Errorf("Find(malformed) err = %v; want ErrNotFound", err)
		}
		row, err := s.Find(ctx, "01")
		if err != nil || row["name"] != "one" {
			t.Errorf("Find(01) = %v, %v; want row one", row, err)
		}

		if err := s.Update(ctx, "2", source.Record{"name": "hacked"}); !errors.Is(err, source.ErrNotFound) {
			t.Errorf("Update(tenant 2) err = %v; want ErrNotFound", err)
		}
		if err := s.Update(ctx, "3", source.Record{"name": "THREE", "amount": 7}); err != nil {
			t.Errorf("Update(3): %v", err)
		}
		// Unchanged values still succeed (MySQL reports 0 affected rows for them).
		if err := s.Update(ctx, "3", source.Record{"name": "THREE"}); err != nil {
			t.Errorf("Update(3) unchanged: %v", err)
		}
		if row, _ := s.Find(ctx, "3"); row["name"] != "THREE" {
			t.Errorf("after update row 3 = %v", row)
		}

		n, err := s.Delete(ctx, []string{"1", "2", "3", "4", "bad"})
		if err != nil || n != 2 {
			t.Errorf("Delete(mix) = %d, %v; want 2", n, err)
		}
		all := sqlsource.New(db, d, "items")
		if res := query(t, all, source.Query{Sort: []source.Order{{Field: "id"}}}); !slices.Equal(ids(t, res.Rows), []string{"2", "4"}) {
			t.Errorf("left after delete = %v; want [2 4]", ids(t, res.Rows))
		}
		var name string
		if err := db.QueryRow("SELECT name FROM items WHERE id = 2").Scan(&name); err != nil || name != "two" {
			t.Errorf("tenant-2 row 2 name = %q, %v; want untouched", name, err)
		}
		if n, err := s.Delete(ctx, nil); err != nil || n != 0 {
			t.Errorf("Delete(nil) = %d, %v", n, err)
		}
	})
}

func TestCreateReturnsKey(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		ctx := context.Background()
		s := sqlsource.New(db, d, "items")
		for i, want := range []string{"1", "2"} {
			key, err := s.Create(ctx, source.Record{"name": "n", "amount": i, "tenant": 1})
			if err != nil || key != want {
				t.Fatalf("Create #%d = %q, %v; want %q", i, key, err, want)
			}
		}
		key, err := s.Create(ctx, source.Record{})
		if err != nil || key != "3" {
			t.Fatalf("Create(empty) = %q, %v; want 3", key, err)
		}
		row, err := s.Find(ctx, "2")
		if err != nil || row["name"] != "n" {
			t.Errorf("Find(2) = %v, %v", row, err)
		}

		sk := sqlsource.New(db, d, "items", sqlsource.StringKey("code"))
		key, err = sk.Create(ctx, source.Record{"code": "X-9", "name": "coded"})
		if err != nil || key != "X-9" {
			t.Fatalf("Create(string key) = %q, %v; want X-9", key, err)
		}
		row, err = sk.Find(ctx, "X-9")
		if err != nil || row["name"] != "coded" {
			t.Errorf("Find(X-9) = %v, %v", row, err)
		}
		// String keys match exactly, even under MySQL's case-insensitive collation.
		if _, err := sk.Find(ctx, "x-9"); !errors.Is(err, source.ErrNotFound) {
			t.Errorf("Find(x-9) err = %v; want ErrNotFound", err)
		}
		if res := query(t, sk, source.Query{Keys: []string{"x-9"}}); len(res.Rows) != 0 {
			t.Errorf("Query(keys x-9) = %v; want none", res.Rows)
		}
		if err := sk.Update(ctx, "x-9", source.Record{"name": "no"}); !errors.Is(err, source.ErrNotFound) {
			t.Errorf("Update(x-9) err = %v; want ErrNotFound", err)
		}
	})
}

func TestBytesBecomeStrings(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		seed(t, db, d, item{name: "héllo", code: "C1", amount: 5})
		s := sqlsource.New(db, d, "items", sqlsource.Columns("name", "code", "amount"))
		row, err := s.Find(context.Background(), "1")
		if err != nil {
			t.Fatal(err)
		}
		for _, col := range []string{"name", "code"} {
			if _, ok := row[col].(string); !ok {
				t.Errorf("%s is %T (%#v); want string", col, row[col], row[col])
			}
		}
		if row["name"] != "héllo" || row["code"] != "C1" {
			t.Errorf("row = %#v", row)
		}
		if k, ok := source.NormalizeKey(s.Key(), row["id"]); !ok || k != "1" {
			t.Errorf("id %#v reads back as %q, %v", row["id"], k, ok)
		}
		if _, ok := row["created_at"]; ok {
			t.Errorf("Columns not applied: %#v", row)
		}
	})
}

// A panic while Update or Delete builds its statement (a bad column, a Scope func that panics)
// leaves no transaction open: the connection is free for the next query.
func TestPanicLeavesNoTxOpen(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		seed(t, db, d, item{name: "one", tenant: 1})
		db.SetMaxOpenConns(1) // a leaked transaction would hold the only connection
		ctx := context.Background()
		boom := sqlsource.New(db, d, "items", sqlsource.Scope(func(*sqlsource.Select) { panic("scope") }))
		for name, fn := range map[string]func(){
			"update bad column": func() { _ = sqlsource.New(db, d, "items").Update(ctx, "1", source.Record{"x=1": 1}) },
			"update scope":      func() { _ = boom.Update(ctx, "1", source.Record{"name": "x"}) },
			"delete scope":      func() { _, _ = boom.Delete(ctx, []string{"1"}) },
		} {
			func() {
				defer func() {
					if recover() == nil {
						t.Errorf("%s: no panic", name)
					}
				}()
				fn()
			}()
			if in := db.Stats().InUse; in != 0 {
				t.Fatalf("%s: %d connections still in use", name, in)
			}
		}
		qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var n int
		if err := db.QueryRowContext(qctx, "SELECT COUNT(*) FROM items").Scan(&n); err != nil || n != 1 {
			t.Errorf("count = %d, %v", n, err)
		}
	})
}

// On MySQL, Create with a string key the values leave out is an error and inserts nothing.
func TestCreateStringKeyMissingOnMySQL(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		if d != sqlsource.MySQL {
			t.Skip("MySQL only: PostgreSQL and SQLite read the key back with RETURNING")
		}
		sk := sqlsource.New(db, d, "items", sqlsource.StringKey("code"))
		if key, err := sk.Create(context.Background(), source.Record{"name": "no code"}); err == nil {
			t.Errorf("Create = %q, nil; want an error", key)
		}
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM items").Scan(&n); err != nil || n != 0 {
			t.Errorf("rows = %d, %v; want none inserted", n, err)
		}
	})
}
