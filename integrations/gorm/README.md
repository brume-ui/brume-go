# GORM integration tests

Run these commands from `brume-go/integrations/gorm`. This module has its own
test suite. The default uses SQLite in memory.

```sh
GOPROXY=off go test -race -shuffle=on -count=2 ./...
```

## PostgreSQL and MySQL

Use disposable databases with permission to create and drop tables. Set
`BRUME_TEST_PG_DSN` to a PostgreSQL connection URL and
`BRUME_TEST_MYSQL_DSN` to a Go MySQL driver DSN naming the test database.
The MySQL test enables time parsing and preserves existing DSN options.

The live tests use the official GORM drivers. To use a populated module
cache without changing the default module files, run the following in a
POSIX shell. Missing dependencies, missing connection settings and database
errors fail the test run.

```sh
(
  set -eu
  export GOPROXY=off
  scratch=$(mktemp -d)
  trap 'rm -f "$scratch/live.mod" "$scratch/live.sum"; rmdir "$scratch"' EXIT
  cp go.mod "$scratch/live.mod"
  cp go.sum "$scratch/live.sum"
  go get -modfile="$scratch/live.mod" gorm.io/driver/mysql@v1.6.0 gorm.io/driver/postgres@v1.6.0
  for dialect in postgres mysql; do
    BRUME_DIALECT="$dialect" go test -modfile="$scratch/live.mod" \
      -tags livegorm -race -shuffle=on -count=2 -v ./...
  done
)
```

Each test logs the server version, creates tables under a fresh random
prefix and drops its own tables during cleanup. Repeated runs exercise the
same database without sharing test rows.

- `TestModel` checks model hooks, filtering, zero-value updates, scope
  changes, soft deletion and rollback.
- `TestChildren` and `TestTenantAndParentIsolation` verify HasMany IDs,
  ownership and tenant filtering, including rollback after a child hook fails.
- `TestRelationTable` checks Pivot and Direct writes, scoped reparenting and
  detachment.
- `TestSharedTransaction` verifies that the model, HasMany children and SQL
  pivot share one commit or rollback. On PostgreSQL and MySQL a second
  connection also checks that uncommitted rows remain invisible.
