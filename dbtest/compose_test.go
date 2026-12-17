package dbtest

import (
	"flag"
	"os"
	"testing"
)

// Start compose.yaml with docker compose up --abort-on-container-exit.
// The fixture is ephemeral. Never use an application database for this suite.
var composePG = flag.Bool("brume-local-pg", false, "use only the local disposable Compose PostgreSQL fixture for PostgreSQL tests")
var composeMySQL = flag.Bool("brume-local-mysql", false, "use only the local disposable Compose MySQL fixture for MySQL tests")

func TestMain(m *testing.M) {
	flag.Parse()
	if *composePG || *composeMySQL {
		os.Unsetenv("BRUME_TEST_PG_DSN")
		os.Unsetenv("BRUME_TEST_MYSQL_DSN")
		if *composePG {
			os.Setenv("BRUME_TEST_PG_DSN", "postgres://brume_parity:local-parity@127.0.0.1:55467/brume_parity?sslmode=disable")
		}
		if *composeMySQL {
			os.Setenv("BRUME_TEST_MYSQL_DSN", "brume_parity:local-parity@tcp(127.0.0.1:53367)/brume_parity?parseTime=true")
		}
	}
	os.Exit(m.Run())
}
