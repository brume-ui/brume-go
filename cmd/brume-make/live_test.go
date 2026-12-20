package main

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const fixtureDDL = `CREATE TABLE %s (
 uid BIGINT PRIMARY KEY,
 email VARCHAR(80) NOT NULL UNIQUE,
 locale VARCHAR(8) NOT NULL,
 code VARCHAR(20) NOT NULL,
 active BOOLEAN NOT NULL,
 price DECIMAL(12,2) NOT NULL DEFAULT 0,
 starts TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
 slot TIME,
 issued DATE,
 short_name CHAR(6),
 doubled DECIMAL(14,2) GENERATED ALWAYS AS (price*2) STORED,
 access_token VARCHAR(90),
 UNIQUE(locale,code)
)`

var expectedFields = []string{
	"email:email:required:unique:max=80",
	"locale:text:required:max=8",
	"code:text:required:max=20",
	"active:bool",
	"price:number",
	"starts:datetime",
	"slot:time",
	"issued:date",
	"short_name:text:max=6",
}

// TestLiveInspectionParity uses the two disposable Compose fixtures only.
// Each reader is SELECT-only. The fixture owner creates and drops only
// randomly named test objects. No credentials appear in client arguments.
func TestLiveInspectionParity(t *testing.T) {
	if os.Getenv("BRUME_MAKE_COMPOSE") != "1" {
		t.Skip("set BRUME_MAKE_COMPOSE=1 with dbtest/compose.yaml running")
	}
	dir := t.TempDir()
	tool := filepath.Join(dir, "brume-make")
	build := exec.Command("go", "build", "-o", tool, ".")
	build.Env = append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	expected, err := generate("admin", "Orders", expectedFields)
	if err != nil {
		t.Fatal(err)
	}
	for _, driver := range []string{"postgres", "mysql"} {
		t.Run(driver, func(t *testing.T) {
			suffix := strings.ToLower(rand.Text()[:12])
			table := "orders_" + suffix
			schema := "brume_inspect"
			reader := "brume_inspector"
			t.Setenv("LC_ALL", "C")
			if driver == "postgres" {
				schema = "public"
				reader += "_" + suffix
				t.Setenv("PGHOST", "127.0.0.1")
				t.Setenv("PGHOSTADDR", "127.0.0.1")
				t.Setenv("PGPORT", "55467")
				t.Setenv("PGDATABASE", "brume_parity")
				t.Setenv("PGSSLMODE", "disable")
				t.Setenv("PGUSER", reader)
				t.Setenv("PGPASSWORD", "local-readonly")
			}
			defaults := func(user, password string) string {
				file := filepath.Join(dir, user+".cnf")
				data := fmt.Sprintf("[client]\nprotocol=TCP\nhost=127.0.0.1\nport=53367\nuser=%s\npassword=%s\n", user, password)
				if err := os.WriteFile(file, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
				return file
			}
			var ownerFile, readerFile string
			if driver == "mysql" {
				ownerFile = defaults("brume_parity", "local-parity")
				readerFile = defaults(reader, "local-readonly")
				t.Setenv("BRUME_MYSQL_DEFAULTS_FILE", readerFile)
			}
			query := func(owner bool, q string) *exec.Cmd {
				if driver == "postgres" {
					cmd := exec.Command("psql", "-X", "-w", "-qAt", "-v", "ON_ERROR_STOP=1", "-f", "-")
					cmd.Stdin = strings.NewReader(q + ";\n")
					if owner {
						cmd.Env = append(os.Environ(), "PGUSER=brume_parity", "PGPASSWORD=local-parity")
					}
					return cmd
				}
				config := readerFile
				if owner {
					config = ownerFile
				}
				return exec.Command("mysql", "--defaults-file="+config, "--no-login-paths", "--batch", "--skip-column-names", "-e", q)
			}
			setup := func(q string) {
				t.Helper()
				if out, err := query(true, q).CombinedOutput(); err != nil {
					t.Fatal(err, string(out))
				}
			}
			full := schema + "." + table
			if driver == "postgres" {
				setup("CREATE ROLE " + reader + " LOGIN PASSWORD 'local-readonly'")
				t.Cleanup(func() { setup("DROP ROLE " + reader) })
			}
			setup(fmt.Sprintf(fixtureDDL, full))
			t.Cleanup(func() { setup("DROP TABLE " + full) })
			if driver == "postgres" {
				setup("GRANT SELECT ON " + full + " TO " + reader)
			}
			if out, err := query(false, "SELECT COUNT(*) FROM "+full).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "0" {
				t.Fatal("reader cannot see fixture", err, string(out))
			}
			if out, err := query(false, "DELETE FROM "+full+" WHERE 1=0").CombinedOutput(); err == nil || (!bytes.Contains(out, []byte("permission denied")) && !bytes.Contains(out, []byte("1142"))) {
				t.Fatal("expected a failed DELETE due to SELECT-only credentials", err, string(out))
			}
			mode := "-live-" + driver
			metadata, err := liveColumns(mode, schema, table)
			if err != nil {
				t.Fatal(err)
			}
			snapshot := filepath.Join(dir, driver+".json")
			if err := os.WriteFile(snapshot, metadata, 0600); err != nil {
				t.Fatal(err)
			}
			run := func(mode, input string) []byte {
				t.Helper()
				data, err := exec.Command(tool, "admin", "Orders", mode, input, table).CombinedOutput()
				if err != nil {
					t.Fatal(mode, err, string(data))
				}
				return data
			}
			live, offline := run(mode, schema), run("-"+driver, snapshot)
			if !bytes.Equal(live, offline) || !bytes.Equal(live, expected) {
				t.Fatalf("expected:\n%s\nlive:\n%s\noffline:\n%s\nmetadata: %s", expected, live, offline, metadata)
			}
			t.Logf("SELECT-only %s: live, offline and expected resource match (%d bytes)", driver, len(live))
		})
	}
}
