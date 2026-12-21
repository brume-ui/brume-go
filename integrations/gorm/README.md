# GORM model integration

Use a scoped `New[T](db, scope)` for the root, child, selection and link
models. Each model needs one primary key. The examples below use a team,
a member with a nullable `TeamID *uint`, and a link with its own primary
key and a unique pair `(team_id, member_id)`.

```go
// db is a *gorm.DB. Derive tenantID from the authenticated request.
scope := func(q *gorm.DB) *gorm.DB { return q.Where("tenant = ?", tenantID) }
members, err := bridge.New[Member](db, scope)
if err != nil { return err }
links, err := bridge.New[TeamLink](db, scope)
if err != nil { return err }
options := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) {
    return members, nil
}, "name")

// A single foreign key on the team. For editable extras the final
// argument supplies the scoped writable member source.
f.RelationPicker("lead", "Lead", options).Multiple(false).
    BelongsTo("lead_id", members).
    Extra(func(e *form.Form) { e.Text("note", "Note") })

// Independent link attributes, saved through the TeamLink model.
pivot, err := links.Pivot("team_id", "member_id", members)
if err != nil { return err }
f.RelationPicker("reviewers", "Reviewers", options).Pivot(pivot).
    Extra(func(e *form.Form) { e.Text("role", "Role") })

// Attach an existing member by setting its nullable team_id.
direct, err := members.Direct("team_id")
if err != nil { return err }
f.RelationPicker("staff", "Staff", options).Direct(direct)
```

Here `bridge` aliases `github.com/brume-ui/brume-go/integrations/gorm`.
For owned rows, use `children, err := lines.HasMany("team_id")` and pass
`children` to a repeater's `HasMany`. These model stores participate in the
root's transaction and run model hooks. The older
`Relations[T](db).Pivot` and `.Direct` methods return SQL stores and require
explicit SQL scopes. They bypass GORM callbacks.

- Authorize the parent before using a child store. Share one SQL connection
  pool across the sources. During a save, use the transaction context supplied
  to the callback. A GORM source refuses a transaction from another pool.
- Set ownership in a trusted create hook. The adapter checks the scoped row
  after create and update. Use the same tenant policy on options, writable
  targets and links. If an existing pivot target disappears from that scope,
  the read and save fail, preserving the link. The selected ID drives nested
  relations, while link updates and deletes use its private model key.
- Direct requires a nullable pointer foreign key. Detaching sets it to null.
  A write cannot take a member from another team. Explicitly detach from the
  previous authorized team before assigning the new one.
- The core BelongsTo picker accepts the scoped GORM source directly. Use a
  nullable foreign key to allow clearing the selection. Clearing preserves
  the related model.

## Derived columns in update hooks

By default, a partial update selects only submitted columns. A model hook
may still veto the update, but changing another field on the model does not
select it for persistence. To save a derived field, reserve its database
column on a separate source before registering the resource.

```go
func (p *Product) BeforeUpdate(tx *gorm.DB) error {
    p.Slug = slugify(p.Name)
    return nil
}

func products(db *gorm.DB, tenantID int) (*bridge.Source[Product], error) {
    base, err := bridge.New[Product](db, func(q *gorm.DB) *gorm.DB {
        return q.Where("tenant = ?", tenantID)
    })
    if err != nil { return nil, err }
    return base.WithUpdateHookColumns("slug")
}
```

The returned source selects the listed columns on every nonempty update,
including when the hook computes a zero value. Direct update input for a
reserved column is rejected. Use exact readable, updatable database column
names. Primary keys, unknown names and duplicates are rejected. Supply only
trusted derived fields, never tenant or ownership keys. The list replaces
any earlier list on the copy. The original source and create behavior stay
unchanged. Derive initial values separately in a create hook.

## Integration tests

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
- `TestGORMRelationForms` uses core form validation, fill and relation saves
  for BelongsTo, Pivot and Direct. It checks rollback of the parent, model
  writes and callback event records, then retries and removes the selection.
- `TestPickerOwnership` checks cross-tenant and stale parent operations, private
  link keys and hidden targets. `TestCrossPoolChildRollback` rejects a separate
  pool before any child write commits.
- `TestRelationTable` checks Pivot and Direct writes, scoped reparenting and
  detachment.
- `TestSharedTransaction` verifies that the model, HasMany children and SQL
  pivot share one commit or rollback. On PostgreSQL and MySQL a second
  connection also checks that uncommitted rows remain invisible.
