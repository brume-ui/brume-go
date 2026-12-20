// Package dbtest opens the databases the sqlsource tests run against. It is its own module so
// the drivers stay out of the library's go.mod.
//
// SQLite (modernc.org/sqlite, in memory) always runs. PostgreSQL runs when BRUME_TEST_PG_DSN is
// set (pgx, e.g. postgres://postgres:brume@127.0.0.1:55432/postgres?sslmode=disable) and MySQL
// when BRUME_TEST_MYSQL_DSN is set (go-sql-driver, e.g. root:brume@tcp(127.0.0.1:53306)/brume);
// otherwise those subtests are skipped, unless BRUME_TEST_REQUIRE_DBS=1 (as in CI), which makes a
// missing DSN fail. An unreachable database always fails.
package dbtest

import (
	"database/sql"
	"os"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"

	"github.com/brume-ui/brume-go/source/sqlsource"
)

// Dialects lists every dialect, in the order Each runs them.
var Dialects = []sqlsource.Dialect{sqlsource.SQLite, sqlsource.Postgres, sqlsource.MySQL}

var schema = map[sqlsource.Dialect]string{
	sqlsource.Postgres: `CREATE TABLE items (
		id BIGSERIAL PRIMARY KEY, name TEXT, code TEXT, amount INTEGER, created_at TIMESTAMP, tenant INTEGER)`,
	sqlsource.MySQL: "CREATE TABLE items (" +
		"id BIGINT AUTO_INCREMENT PRIMARY KEY, name TEXT, code VARCHAR(191), amount INT, created_at DATETIME, tenant INT)",
	sqlsource.SQLite: `CREATE TABLE items (
		id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, code TEXT, amount INTEGER, created_at TIMESTAMP, tenant INTEGER)`,
}

// Open returns a database for d holding a fresh, empty items table (id auto-increment, name,
// code, amount, created_at, tenant). It skips t when d is not configured.
func Open(t testing.TB, d sqlsource.Dialect) *sql.DB {
	t.Helper()
	db := openDatabase(t, d)
	for _, stmt := range []string{"DROP TABLE IF EXISTS items", schema[d]} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%v: %s: %v", d, stmt, err)
		}
	}
	return db
}

// openDatabase connects without changing any existing tables.
func openDatabase(t testing.TB, d sqlsource.Dialect) *sql.DB {
	t.Helper()
	var driver, dsn string
	switch d {
	case sqlsource.SQLite:
		driver, dsn = "sqlite", ":memory:"
	case sqlsource.Postgres:
		driver, dsn = "pgx", os.Getenv("BRUME_TEST_PG_DSN")
	case sqlsource.MySQL:
		driver, dsn = "mysql", os.Getenv("BRUME_TEST_MYSQL_DSN")
	}
	if dsn == "" {
		if os.Getenv("BRUME_TEST_REQUIRE_DBS") == "1" {
			t.Fatalf("%v: no DSN configured, and BRUME_TEST_REQUIRE_DBS=1 requires every database", d)
		}
		t.Skipf("%v: no DSN configured", d)
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatalf("%v: open: %v", d, err)
	}
	t.Cleanup(func() { db.Close() })
	if d == sqlsource.SQLite {
		db.SetMaxOpenConns(1) // every connection to :memory: is its own database
	}
	if err := db.Ping(); err != nil {
		t.Fatalf("%v: unreachable: %v", d, err)
	}
	return db
}

// Each runs fn as a subtest per dialect, each with a fresh items table.
func Each(t *testing.T, fn func(t *testing.T, db *sql.DB, d sqlsource.Dialect)) {
	t.Helper()
	for _, d := range Dialects {
		t.Run(d.String(), func(t *testing.T) {
			fn(t, Open(t, d), d)
		})
	}
}
