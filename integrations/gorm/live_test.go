//go:build livegorm

package gorm

import (
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	orm "gorm.io/gorm"
	"os"
)

// Run only in isolated disposable service databases, once per dialect.
func init() {
	testDialect = func() orm.Dialector {
		switch os.Getenv("BRUME_DIALECT") {
		case "postgres":
			return postgres.Open(os.Getenv("BRUME_TEST_PG_DSN"))
		case "mysql":
			return mysql.Open(os.Getenv("BRUME_TEST_MYSQL_DSN") + "?parseTime=true")
		default:
			panic("missing BRUME_DIALECT")
		}
	}
}
