// Package sqlsource is a source.DataSource over one database/sql table, for PostgreSQL, MySQL
// and SQLite. It imports no driver: open the *sql.DB with the driver of your choice.
//
// Table, key, column, sort, search and condition field names are identifiers written by the
// application, never taken from a request. Each must match
// ^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$ or New, or the call that uses it, panics.
// The key (Key, StringKey) and the Columns list must be bare column names, without a table
// qualifier, since rows are read back keyed by bare column name. Every value is bound as a
// placeholder.
//
// The Scope option is the security boundary: its WHERE fragments are ANDed into every Query,
// Find, Update and Delete, so a row outside the scope does not exist for this source. Create is
// not scoped; set the scoping columns in the values.
//
// Update first looks the row up inside its transaction and answers source.ErrNotFound when it
// is absent or out of scope; it does not rely on RowsAffected, which MySQL reports as 0 when the
// values are unchanged (unless the DSN sets clientFoundRows=true). Any MySQL DSN works.
//
// With a string key, Find and Query{Keys} compare the keys read back with the requested ones
// exactly, so MySQL's case-insensitive collations do not turn "ABC" into the row "abc". Delete
// does not: on MySQL it matches by the column's collation, so Delete("ABC") also removes "abc".
// Look the keys up first (as a grid does) when that matters.
package sqlsource

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/brume-ui/brume-go/source"
)

// Source is a source.DataSource over one table.
type Source struct {
	db           *sql.DB
	dialect      Dialect
	table        string // quoted
	key          source.Key
	columns      []string // as given; nil = "*"
	selectList   string
	scope        func(*Select)
	stringParent bool // children helpers: the parent column holds strings
}

var _ source.DataSource = (*Source)(nil)

// Option configures a Source.
type Option func(*Source)

// Key makes field, a bare column name, the integer key (the default is Key("id")). New panics
// on a dotted name.
func Key(field string) Option {
	return func(s *Source) { s.key = source.Key{Field: field, Integer: true} }
}

// StringKey makes field, a bare column name, a string key. New panics on a dotted name.
func StringKey(field string) Option {
	return func(s *Source) { s.key = source.Key{Field: field} }
}

// Scope adds the base filter (a tenant, soft deletes, …) applied to every Query, Find, Update
// and Delete. fn is called each time a statement is built.
func Scope(fn func(s *Select)) Option {
	return func(s *Source) { s.scope = fn }
}

// Columns sets the SELECT list (the default is "*"), bare column names only: New panics on a
// dotted name. The key column is added when missing.
func Columns(cols ...string) Option {
	return func(s *Source) { s.columns = append([]string(nil), cols...) }
}

// New returns a Source over table. It panics on an invalid identifier.
func New(db *sql.DB, d Dialect, table string, opts ...Option) *Source {
	s := &Source{db: db, dialect: d, key: source.Key{Field: "id", Integer: true}}
	for _, o := range opts {
		o(s)
	}
	s.table = d.quote(table)
	checkColumn(s.key.Field)
	for _, c := range s.columns {
		checkColumn(c)
	}
	s.selectList = "*"
	if s.columns != nil {
		cols := s.columns
		hasKey := false
		for _, c := range cols {
			hasKey = hasKey || c == s.key.Field
		}
		if !hasKey {
			cols = append(cols, s.key.Field)
		}
		quoted := make([]string, len(cols))
		for i, c := range cols {
			quoted[i] = d.quote(c)
		}
		s.selectList = strings.Join(quoted, ", ")
	}
	return s
}

// Key returns the source's key.
func (s *Source) Key() source.Key { return s.key }

// Query returns the rows matching q and, unless q.NoCount, their total.
func (s *Source) Query(ctx context.Context, q source.Query) (source.Result, error) {
	var res source.Result
	db, inTx := s.runner(ctx)
	if !q.NoCount {
		query, args := s.buildCount(q)
		var total int64
		if err := db.QueryRowContext(ctx, query, args...).Scan(&total); err != nil {
			return res, err
		}
		res.Total = int(total)
	}
	query, args := s.buildIn(q, inTx)
	rows, err := s.scan(ctx, db, query, args)
	if err != nil {
		return res, err
	}
	if q.Keys != nil && !s.key.Integer {
		want := map[string]bool{}
		for _, k := range q.Keys {
			want[k] = true
		}
		rows = s.keep(rows, func(k string) bool { return want[k] })
	}
	res.Rows = rows
	if res.Rows == nil {
		res.Rows = []source.Record{}
	}
	return res, nil
}

// Find returns the row with key, or source.ErrNotFound. Inside InTx it joins the transaction and,
// on PostgreSQL and MySQL, locks the row (FOR UPDATE) until the transaction ends.
func (s *Source) Find(ctx context.Context, key string) (source.Record, error) {
	db, inTx := s.runner(ctx)
	return s.find(ctx, db, key, inTx)
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Source) find(ctx context.Context, db queryer, key string, lock bool) (source.Record, error) {
	want, ok := source.NormalizeKey(s.key, key)
	if !ok {
		return nil, source.ErrNotFound
	}
	query, args := s.buildFind(want)
	return s.findBuilt(ctx, db, want, s.lock(query, lock), args)
}

// findBuilt runs the built lookup of the normalized key want.
func (s *Source) findBuilt(ctx context.Context, db queryer, want, query string, args []any) (source.Record, error) {
	rows, err := s.scan(ctx, db, query, args)
	if err != nil {
		return nil, err
	}
	rows = s.keep(rows, func(k string) bool { return k == want })
	if len(rows) == 0 {
		return nil, source.ErrNotFound
	}
	return rows[0], nil
}

// Create inserts values and returns the new row's normalized key: read with RETURNING on
// PostgreSQL and SQLite, from LastInsertId on MySQL (or values[key] when given). On MySQL a
// string key must be in values: Create returns an error, inserting nothing, without it.
func (s *Source) Create(ctx context.Context, values source.Record) (string, error) {
	db, _ := s.runner(ctx)
	if s.dialect == MySQL {
		if _, ok := values[s.key.Field]; !ok && !s.key.Integer {
			return "", fmt.Errorf("sqlsource: Create on MySQL needs the string key %q in values", s.key.Field)
		}
		query, args := s.buildInsert(values, false)
		res, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			return "", err
		}
		if v, ok := values[s.key.Field]; ok {
			return s.keyString(v)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return "", err
		}
		return s.keyString(id)
	}
	query, args := s.buildInsert(values, true)
	var v any
	if err := db.QueryRowContext(ctx, query, args...).Scan(&v); err != nil {
		return "", err
	}
	return s.keyString(bytesToString(v))
}

func (s *Source) keyString(v any) (string, error) {
	k, ok := source.NormalizeKey(s.key, v)
	if !ok {
		return "", fmt.Errorf("sqlsource: the database returned an invalid key %#v", v)
	}
	return k, nil
}

// Update sets values on the row with key, or returns source.ErrNotFound when it is absent or
// out of scope. The lookup (which locks the row where the database can) and the update run in one
// transaction: the one in ctx when called inside InTx, else their own.
func (s *Source) Update(ctx context.Context, key string, values source.Record) (err error) {
	want, ok := source.NormalizeKey(s.key, key)
	if !ok {
		return source.ErrNotFound
	}
	// Both statements are built (and may panic on an invalid identifier, or in the Scope func)
	// before the transaction opens; the deferred Rollback covers every later failure.
	findQuery, findArgs := s.buildFind(want)
	var query string
	var args []any
	if len(values) > 0 {
		query, args = s.buildUpdate(want, values)
	}
	run := func(ctx context.Context) error {
		tx := txFor(ctx, s.db)
		if _, err := s.findBuilt(ctx, tx, want, s.lock(findQuery, true), findArgs); err != nil {
			return err
		}
		if query != "" {
			if _, err := tx.ExecContext(ctx, query, args...); err != nil {
				return err
			}
		}
		return nil
	}
	return s.InTx(ctx, run)
}

// Delete removes the rows with keys inside the scope, in one transaction (the one in ctx when
// called inside InTx), and returns how many were removed. Keys that cannot be keys of this source are ignored. With a string key on MySQL
// the keys match by the column's collation (see the package doc).
func (s *Source) Delete(ctx context.Context, keys []string) (n int, err error) {
	if len(s.keyArgs(keys)) == 0 {
		return 0, nil
	}
	query, args := s.buildDelete(keys) // built before the transaction, as Update's
	err = s.InTx(ctx, func(ctx context.Context) error {
		res, err := txFor(ctx, s.db).ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		n = int(affected)
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// scan runs query and reads every row into a Record keyed by column name; []byte values
// become strings.
func (s *Source) scan(ctx context.Context, db queryer, query string, args []any) ([]source.Record, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []source.Record
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		rec := make(source.Record, len(cols))
		for i, c := range cols {
			rec[c] = bytesToString(vals[i])
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// keep returns the rows whose key, read back with source.NormalizeKey, passes ok.
func (s *Source) keep(rows []source.Record, ok func(string) bool) []source.Record {
	col := s.key.Field
	kept := rows[:0]
	for _, r := range rows {
		if k, valid := source.NormalizeKey(s.key, r[col]); valid && ok(k) {
			kept = append(kept, r)
		}
	}
	return kept
}

func bytesToString(v any) any {
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return v
}

// UsesDatabase checks that coordinated writes share the same transaction pool and dialect.
func (s *Source) UsesDatabase(db *sql.DB, d Dialect) bool { return s.db == db && s.dialect == d }
