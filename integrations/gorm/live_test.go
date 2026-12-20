//go:build livegorm

package gorm

import (
	"os"
	"testing"

	driver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	orm "gorm.io/gorm"
)

// Run only against isolated disposable databases, once per dialect. A missing
// DSN must not fall back to local driver defaults or the SQLite test suite.
func init() {
	testDialect = func(t *testing.T) orm.Dialector {
		t.Helper()
		switch os.Getenv("BRUME_DIALECT") {
		case "postgres":
			dsn := os.Getenv("BRUME_TEST_PG_DSN")
			if dsn == "" {
				t.Fatal("missing BRUME_TEST_PG_DSN")
			}
			return postgres.Open(dsn)
		case "mysql":
			dsn := os.Getenv("BRUME_TEST_MYSQL_DSN")
			if dsn == "" {
				t.Fatal("missing BRUME_TEST_MYSQL_DSN")
			}
			cfg, err := driver.ParseDSN(dsn)
			if err != nil || cfg.DBName == "" {
				t.Fatal("invalid BRUME_TEST_MYSQL_DSN or missing database")
			}
			cfg.ParseTime = true
			return mysql.Open(cfg.FormatDSN())
		default:
			t.Fatal("BRUME_DIALECT must be mysql or postgres")
			return nil
		}
	}
}
