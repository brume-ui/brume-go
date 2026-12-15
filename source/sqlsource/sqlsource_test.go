package sqlsource_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

func mustPanic(t *testing.T, want string, fn func()) {
	t.Helper()
	defer func() {
		t.Helper()
		r := recover()
		if r == nil {
			t.Fatalf("no panic; want %q", want)
		}
		if got := fmt.Sprint(r); got != want {
			t.Fatalf("panic %q; want %q", got, want)
		}
	}()
	fn()
}

func check(t *testing.T, gotSQL string, gotArgs []any, wantSQL string, wantArgs ...any) {
	t.Helper()
	if gotSQL != wantSQL {
		t.Errorf("sql\n got: %s\nwant: %s", gotSQL, wantSQL)
	}
	if len(gotArgs) == 0 && len(wantArgs) == 0 {
		return
	}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Errorf("args\n got: %#v\nwant: %#v", gotArgs, wantArgs)
	}
}

func TestIdentifierValidation(t *testing.T) {
	mustPanic(t, `sqlsource: invalid identifier "orders; drop"`, func() {
		sqlsource.New(nil, sqlsource.Postgres, "orders; drop")
	})
	mustPanic(t, `sqlsource: invalid identifier "a b"`, func() {
		sqlsource.New(nil, sqlsource.Postgres, "orders", sqlsource.Columns("a b"))
	})
	mustPanic(t, `sqlsource: invalid identifier "x)"`, func() {
		s := sqlsource.New(nil, sqlsource.Postgres, "orders")
		s.Build(source.Query{Search: &source.Search{Term: "a", Fields: []string{"x)"}}})
	})
	mustPanic(t, `sqlsource: invalid identifier "1id"`, func() {
		sqlsource.New(nil, sqlsource.Postgres, "orders", sqlsource.Key("1id"))
	})
	mustPanic(t, `sqlsource: invalid identifier "a.b.c"`, func() {
		s := sqlsource.New(nil, sqlsource.Postgres, "orders")
		s.Build(source.Query{Conditions: []source.Condition{{Field: "a.b.c", Op: source.Eq, Value: 1}}})
	})
	mustPanic(t, `sqlsource: invalid identifier "name desc"`, func() {
		s := sqlsource.New(nil, sqlsource.Postgres, "orders")
		s.Build(source.Query{Sort: []source.Order{{Field: "name desc"}}})
	})
	mustPanic(t, `sqlsource: invalid identifier "x=1"`, func() {
		s := sqlsource.New(nil, sqlsource.Postgres, "orders")
		s.BuildUpdate("1", source.Record{"x=1": 1})
	})
}

func TestAcceptedIdentifiers(t *testing.T) {
	s := sqlsource.New(nil, sqlsource.Postgres, "orders", sqlsource.Columns("amount", "_x9"))
	sql, _ := s.Build(source.Query{})
	check(t, sql, nil, `SELECT "amount", "_x9", "id" FROM "orders"`)
}

// Records are keyed by bare column name, so the key and the SELECT list refuse dotted names;
// conditions, search and sort fields (SQL only) still take table.name.
func TestKeyAndColumnsRefuseDottedNames(t *testing.T) {
	const why = ` (a key or column is a bare column name)`
	mustPanic(t, `sqlsource: invalid identifier "o.id"`+why, func() {
		sqlsource.New(nil, sqlsource.Postgres, "orders", sqlsource.Key("o.id"))
	})
	mustPanic(t, `sqlsource: invalid identifier "o.code"`+why, func() {
		sqlsource.New(nil, sqlsource.Postgres, "orders", sqlsource.StringKey("o.code"))
	})
	mustPanic(t, `sqlsource: invalid identifier "o.amount"`+why, func() {
		sqlsource.New(nil, sqlsource.Postgres, "orders", sqlsource.Columns("amount", "o.amount"))
	})
}

func TestPlaceholdersPerDialect(t *testing.T) {
	q := source.Query{Conditions: []source.Condition{
		{Field: "a", Op: source.Eq, Value: 1},
		{Field: "b", Op: source.Gt, Value: 2},
	}}
	for d, want := range map[sqlsource.Dialect]string{
		sqlsource.Postgres: `SELECT * FROM "t" WHERE "a" = $1 AND "b" > $2`,
		sqlsource.MySQL:    "SELECT * FROM `t` WHERE `a` = ? AND `b` > ?",
		sqlsource.SQLite:   `SELECT * FROM "t" WHERE "a" = ? AND "b" > ?`,
	} {
		sql, args := sqlsource.New(nil, d, "t").Build(q)
		check(t, sql, args, want, 1, 2)
	}
}

func TestScopePlaceholdersRewritten(t *testing.T) {
	s := sqlsource.New(nil, sqlsource.Postgres, "t", sqlsource.Scope(func(s *sqlsource.Select) {
		s.Where("tenant = ? AND note <> '?'", 7)
	}))
	sql, args := s.Build(source.Query{Conditions: []source.Condition{{Field: "a", Op: source.Eq, Value: "x"}}})
	check(t, sql, args, `SELECT * FROM "t" WHERE (tenant = $1 AND note <> '?') AND "a" = $2`, 7, "x")
}

func TestQuotingPerDialect(t *testing.T) {
	q := source.Query{
		Conditions: []source.Condition{{Field: "o.amount", Op: source.Gte, Value: 5}},
		Sort:       []source.Order{{Field: "name", Desc: true}, {Field: "id"}},
		Offset:     20, Limit: 10,
	}
	for d, want := range map[sqlsource.Dialect]string{
		sqlsource.Postgres: `SELECT "oid", "amount", "name" FROM "orders" WHERE "o"."amount" >= $1 ORDER BY "name" DESC, "id" ASC LIMIT 10 OFFSET 20`,
		sqlsource.MySQL:    "SELECT `oid`, `amount`, `name` FROM `orders` WHERE `o`.`amount` >= ? ORDER BY `name` DESC, `id` ASC LIMIT 10 OFFSET 20",
		sqlsource.SQLite:   `SELECT "oid", "amount", "name" FROM "orders" WHERE "o"."amount" >= ? ORDER BY "name" DESC, "id" ASC LIMIT 10 OFFSET 20`,
	} {
		s := sqlsource.New(nil, d, "orders", sqlsource.Key("oid"), sqlsource.Columns("oid", "amount", "name"))
		sql, args := s.Build(q)
		check(t, sql, args, want, 5)
	}
}

func TestSearchSQL(t *testing.T) {
	q := source.Query{Search: &source.Search{Term: "50%_off!", Fields: []string{"name", "code"}}}
	const pat = "%50!%!_off!!%"
	for d, want := range map[sqlsource.Dialect]string{
		sqlsource.Postgres: `SELECT * FROM "t" WHERE (lower("name") LIKE lower($1) ESCAPE '!' OR lower("code") LIKE lower($2) ESCAPE '!')`,
		sqlsource.MySQL:    "SELECT * FROM `t` WHERE (lower(`name`) LIKE lower(?) ESCAPE '!' OR lower(`code`) LIKE lower(?) ESCAPE '!')",
		sqlsource.SQLite:   `SELECT * FROM "t" WHERE (lower("name") LIKE lower(?) ESCAPE '!' OR lower("code") LIKE lower(?) ESCAPE '!')`,
	} {
		sql, args := sqlsource.New(nil, d, "t").Build(q)
		check(t, sql, args, want, pat, pat)
	}
	// An empty term or no fields searches nothing.
	sql, _ := sqlsource.New(nil, sqlsource.SQLite, "t").Build(source.Query{Search: &source.Search{Term: "", Fields: []string{"a"}}})
	check(t, sql, nil, `SELECT * FROM "t"`)
	sql, _ = sqlsource.New(nil, sqlsource.SQLite, "t").Build(source.Query{Search: &source.Search{Term: "x"}})
	check(t, sql, nil, `SELECT * FROM "t"`)
}

func str(s string) *string { return &s }

func TestEveryOpSQL(t *testing.T) {
	cases := []struct {
		c     source.Condition
		where string // "" = no WHERE clause
		args  []any
	}{
		{source.Condition{Field: "f", Op: source.Eq, Value: 1}, `"f" = ?`, []any{1}},
		{source.Condition{Field: "f", Op: source.Ne, Value: "x"}, `"f" <> ?`, []any{"x"}},
		{source.Condition{Field: "f", Op: source.Like, Value: "a%b"}, `"f" LIKE ? ESCAPE '!'`, []any{"%a!%b%"}},
		{source.Condition{Field: "f", Op: source.ILike, Value: "A_b"}, `lower("f") LIKE lower(?) ESCAPE '!'`, []any{"%A!_b%"}},
		{source.Condition{Field: "f", Op: source.StartsWith, Value: "ab!"}, `"f" LIKE ? ESCAPE '!'`, []any{"ab!!%"}},
		{source.Condition{Field: "f", Op: source.EndsWith, Value: "ab"}, `"f" LIKE ? ESCAPE '!'`, []any{"%ab"}},
		{source.Condition{Field: "f", Op: source.Gt, Value: 3}, `"f" > ?`, []any{3}},
		{source.Condition{Field: "f", Op: source.Lt, Value: 3}, `"f" < ?`, []any{3}},
		{source.Condition{Field: "f", Op: source.Gte, Value: 3}, `"f" >= ?`, []any{3}},
		{source.Condition{Field: "f", Op: source.Lte, Value: 3}, `"f" <= ?`, []any{3}},
		{source.Condition{Field: "f", Op: source.In, Values: []any{1, "2"}}, `"f" IN (?, ?)`, []any{1, "2"}},
		{source.Condition{Field: "f", Op: source.In}, `1=0`, nil},
		{source.Condition{Field: "f", Op: source.NotIn, Values: []any{1}}, `"f" NOT IN (?)`, []any{1}},
		{source.Condition{Field: "f", Op: source.NotIn}, ``, nil},
		{source.Condition{Field: "f", Op: source.Between, Start: str("1"), End: str("9")}, `("f" >= ? AND "f" <= ?)`, []any{"1", "9"}},
		{source.Condition{Field: "f", Op: source.Between, Start: str("1")}, `"f" >= ?`, []any{"1"}},
		{source.Condition{Field: "f", Op: source.Between, End: str("9")}, `"f" <= ?`, []any{"9"}},
		{source.Condition{Field: "f", Op: source.Between}, ``, nil},
		{source.Condition{Field: "f", Op: source.DateEq, Value: "2026-01-02"}, `date("f") = ?`, []any{"2026-01-02"}},
		{source.Condition{Field: "f", Op: source.DateBetween, Start: str("2026-01-01"), End: str("2026-01-31")}, `(date("f") >= ? AND date("f") <= ?)`, []any{"2026-01-01", "2026-01-31"}},
		{source.Condition{Field: "f", Op: source.DateBetween, Start: str("2026-01-01")}, `date("f") >= ?`, []any{"2026-01-01"}},
		{source.Condition{Field: "f", Op: source.DateBetween, End: str("2026-01-31")}, `date("f") <= ?`, []any{"2026-01-31"}},
	}
	ops := map[source.Op]bool{}
	for _, c := range cases {
		ops[c.c.Op] = true
		sql, args := sqlsource.New(nil, sqlsource.SQLite, "t").Build(source.Query{Conditions: []source.Condition{c.c}})
		want := `SELECT * FROM "t"`
		if c.where != "" {
			want += " WHERE " + c.where
		}
		check(t, sql, args, want, c.args...)
	}
	if len(ops) != 15 {
		t.Errorf("covered %d ops; want 15", len(ops))
	}
	mustPanic(t, `sqlsource: unknown op "regex"`, func() {
		sqlsource.New(nil, sqlsource.SQLite, "t").Build(source.Query{Conditions: []source.Condition{{Field: "f", Op: "regex"}}})
	})
}

func TestKeysAndCount(t *testing.T) {
	s := sqlsource.New(nil, sqlsource.Postgres, "t")
	q := source.Query{Keys: []string{"3", "07", "x"}, Sort: []source.Order{{Field: "id"}}, Limit: 5}
	sql, args := s.Build(q)
	check(t, sql, args, `SELECT * FROM "t" WHERE "id" IN ($1, $2) ORDER BY "id" ASC LIMIT 5`, int64(3), int64(7))
	sql, args = s.BuildCount(q)
	check(t, sql, args, `SELECT COUNT(*) FROM "t" WHERE "id" IN ($1, $2)`, int64(3), int64(7))
	sql, _ = s.Build(source.Query{Keys: []string{}})
	check(t, sql, nil, `SELECT * FROM "t" WHERE 1=0`)

	ss := sqlsource.New(nil, sqlsource.SQLite, "t", sqlsource.StringKey("code"))
	sql, args = ss.Build(source.Query{Keys: []string{"007", "A"}})
	check(t, sql, args, `SELECT * FROM "t" WHERE "code" IN (?, ?)`, "007", "A")
}

func TestScopeAppliesEverywhere(t *testing.T) {
	for _, d := range []sqlsource.Dialect{sqlsource.Postgres, sqlsource.MySQL, sqlsource.SQLite} {
		s := sqlsource.New(nil, d, "items", sqlsource.Scope(func(s *sqlsource.Select) {
			s.Where("tenant = ?", 1)
		}))
		q := source.Query{Conditions: []source.Condition{{Field: "amount", Op: source.Gt, Value: 2}}}
		stmts := map[string]func() (string, []any){
			"query":  func() (string, []any) { return s.Build(q) },
			"count":  func() (string, []any) { return s.BuildCount(q) },
			"find":   func() (string, []any) { return s.BuildFind("5") },
			"update": func() (string, []any) { return s.BuildUpdate("5", source.Record{"name": "n"}) },
			"delete": func() (string, []any) { return s.BuildDelete([]string{"5", "6"}) },
		}
		for name, fn := range stmts {
			sql, args := fn()
			if !strings.Contains(sql, "(tenant = ") {
				t.Errorf("%v %s: scope missing in %s", d, name, sql)
			}
			found := false
			for _, a := range args {
				if a == 1 {
					found = true
				}
			}
			if !found {
				t.Errorf("%v %s: scope arg missing in %#v", d, name, args)
			}
		}
	}

	s := sqlsource.New(nil, sqlsource.Postgres, "items", sqlsource.Scope(func(s *sqlsource.Select) {
		s.Where("tenant = ?", 1)
	}))
	sql, args := s.BuildFind("05")
	check(t, sql, args, `SELECT * FROM "items" WHERE (tenant = $1) AND "id" IN ($2)`, 1, int64(5))
	sql, args = s.BuildUpdate("5", source.Record{"name": "n", "amount": 3})
	check(t, sql, args, `UPDATE "items" SET "amount" = $1, "name" = $2 WHERE (tenant = $3) AND "id" IN ($4)`, 3, "n", 1, int64(5))
	sql, args = s.BuildDelete([]string{"5", "6"})
	check(t, sql, args, `DELETE FROM "items" WHERE (tenant = $1) AND "id" IN ($2, $3)`, 1, int64(5), int64(6))
	sql, args = s.BuildCount(source.Query{})
	check(t, sql, args, `SELECT COUNT(*) FROM "items" WHERE (tenant = $1)`, 1)
}

func TestKeyDefaultsAndOptions(t *testing.T) {
	if k := sqlsource.New(nil, sqlsource.SQLite, "t").Key(); k != (source.Key{Field: "id", Integer: true}) {
		t.Errorf("default key = %#v", k)
	}
	if k := sqlsource.New(nil, sqlsource.SQLite, "t", sqlsource.StringKey("code")).Key(); k != (source.Key{Field: "code"}) {
		t.Errorf("string key = %#v", k)
	}
	if k := sqlsource.New(nil, sqlsource.SQLite, "t", sqlsource.Key("num")).Key(); k != (source.Key{Field: "num", Integer: true}) {
		t.Errorf("int key = %#v", k)
	}
	var _ source.DataSource = sqlsource.New(nil, sqlsource.SQLite, "t")
}

// On MySQL a string key the values leave out cannot be read back (no RETURNING, and
// LastInsertId is not that key), so Create refuses before inserting.
func TestCreateMySQLStringKeyMissing(t *testing.T) {
	s := sqlsource.New(nil, sqlsource.MySQL, "items", sqlsource.StringKey("code"))
	_, err := s.Create(context.Background(), source.Record{"name": "x"})
	if err == nil || err.Error() != `sqlsource: Create on MySQL needs the string key "code" in values` {
		t.Errorf("err %v", err)
	}
}

// Update builds its statement before it opens a transaction: an invalid column panics with no
// transaction left open (here there is no database to open one on at all).
func TestUpdatePanicsBeforeTx(t *testing.T) {
	s := sqlsource.New(nil, sqlsource.Postgres, "items")
	mustPanic(t, `sqlsource: invalid identifier "x=1"`, func() {
		_ = s.Update(context.Background(), "1", source.Record{"x=1": 1})
	})
}

func TestBuildNullsLast(t *testing.T) {
	asc := source.Query{Sort: []source.Order{{Field: "sort", NullsLast: true}, {Field: "id"}}}
	desc := source.Query{Sort: []source.Order{{Field: "sort", Desc: true, NullsLast: true}}}
	for d, want := range map[sqlsource.Dialect][2]string{
		sqlsource.Postgres: {`SELECT * FROM "t" ORDER BY "sort" IS NULL, "sort" ASC, "id" ASC`, `SELECT * FROM "t" ORDER BY "sort" IS NULL, "sort" DESC`},
		sqlsource.MySQL:    {"SELECT * FROM `t` ORDER BY `sort` IS NULL, `sort` ASC, `id` ASC", "SELECT * FROM `t` ORDER BY `sort` IS NULL, `sort` DESC"},
		sqlsource.SQLite:   {`SELECT * FROM "t" ORDER BY "sort" IS NULL, "sort" ASC, "id" ASC`, `SELECT * FROM "t" ORDER BY "sort" IS NULL, "sort" DESC`},
	} {
		s := sqlsource.New(nil, d, "t")
		sql, args := s.Build(asc)
		check(t, sql, args, want[0])
		sql, args = s.Build(desc)
		check(t, sql, args, want[1])
	}
}

func TestBuildLock(t *testing.T) {
	q := source.Query{Lock: true, Limit: 5}
	for d, want := range map[sqlsource.Dialect]string{
		sqlsource.Postgres: `SELECT * FROM "t" LIMIT 5 FOR UPDATE`,
		sqlsource.MySQL:    "SELECT * FROM `t` LIMIT 5 FOR UPDATE",
		sqlsource.SQLite:   `SELECT * FROM "t" LIMIT 5`,
	} {
		s := sqlsource.New(nil, d, "t")
		sql, args := s.BuildIn(q, true)
		check(t, sql, args, want)
		// Outside a transaction, or without Lock, nothing is appended.
		sql, args = s.BuildIn(q, false)
		check(t, sql, args, strings.TrimSuffix(want, " FOR UPDATE"))
		sql, args = s.BuildIn(source.Query{Limit: 5}, true)
		check(t, sql, args, strings.TrimSuffix(want, " FOR UPDATE"))
	}
}
