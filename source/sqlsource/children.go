package sqlsource

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/source"
)

// StringParent says the parent column of a HasMany, Pivot or Direct helper holds strings (the
// default is an integer parent key).
func StringParent() Option {
	return func(s *Source) { s.stringParent = true }
}

type childKind int

const (
	hasMany childKind = iota
	pivot
	direct
)

// Children is a source.ChildStore over one table: the rows whose parent column equals the
// parent. Build one with HasMany, Pivot or Direct.
type Children struct {
	deleted string
	restore bool
	src     *Source // table, scope, columns and the child key
	kind    childKind
	parent  string // the parent column (foreign key)
}

var _ source.ChildStore = (*Children)(nil)

func newChildren(kind childKind, db *sql.DB, d Dialect, table, parent string, key source.Key, opts []Option) *Children {
	s := &Source{db: db, dialect: d, key: key}
	for _, o := range opts {
		o(s)
	}
	checkColumn(parent)
	// New validates the table, key and columns, and builds the SELECT list.
	built := New(db, d, table, append(slices.Clone(opts), func(n *Source) { n.key = s.key })...)
	built.stringParent = s.stringParent
	if kind == pivot && built.key.Field == parent {
		panic(`sqlsource: invalid identifier "` + parent + `" (a pivot's parent and related columns differ)`)
	}
	d.quote(parent)
	return &Children{src: built, kind: kind, parent: parent}
}

// HasMany stores the rows of table whose foreignKey is the parent: a repeater's rows. Their ids
// are the table key (Key, StringKey; default the integer id). Save deletes Removed, updates
// existing rows by key and parent, and inserts new rows with foreignKey set to the parent.
func HasMany(db *sql.DB, d Dialect, table, foreignKey string, opts ...Option) *Children {
	return newChildren(hasMany, db, d, table, foreignKey, source.Key{Field: "id", Integer: true}, opts)
}

// Pivot stores the rows of a link table: one per (parentColumn, relatedColumn). Ids are the
// related column (an integer unless StringKey(relatedColumn)). Save deletes Removed by the
// pair, updates existing rows by the pair with only the given columns, and inserts new rows
// with both columns. The table needs no key of its own.
func Pivot(db *sql.DB, d Dialect, table, parentColumn, relatedColumn string, opts ...Option) *Children {
	c := newChildren(pivot, db, d, table, parentColumn, source.Key{Field: relatedColumn, Integer: true}, opts)
	if c.src.key.Field != relatedColumn {
		panic(`sqlsource: a pivot's key must be its related column "` + relatedColumn + `" (use StringKey(` + strconv.Quote(relatedColumn) + `) for string ids)`)
	}
	return c
}

// Direct stores a picker over a table that points at the parent with foreignKey: the rows
// of table chosen are moved to the parent, wherever they belonged before, and Removed rows get
// foreignKey NULL. Ids are the table key. The foreign key column must be nullable to deselect.
func Direct(db *sql.DB, d Dialect, table, foreignKey string, opts ...Option) *Children {
	return newChildren(direct, db, d, table, foreignKey, source.Key{Field: "id", Integer: true}, opts)
}

// IdentityColumns are the parent column and the child key (a pivot's related column): a form
// may neither order by them nor edit them.
func (c *Children) IdentityColumns() []string {
	cols := []string{c.parent, c.src.key.Field}
	if c.deleted != "" {
		cols = append(cols, c.deleted)
	}
	return cols
}

// SoftDelete marks removed rows with CURRENT_TIMESTAMP. The column must
// be nullable. A direct picker always detaches, so it cannot use this option.
func (c *Children) SoftDelete(column string) *Children {
	checkColumn(column)
	if c.kind == direct || column == c.src.key.Field || column == c.parent {
		panic("sqlsource: invalid soft delete column or store")
	}
	out := *c
	out.deleted = column
	return &out
}

// RestoreRemoved revives a pivot link instead of inserting a second copy.
// Use a unique constraint on the parent/related pair.
func (c *Children) RestoreRemoved() *Children {
	if c.kind != pivot || c.deleted == "" {
		panic("sqlsource: restore requires a soft-deleting pivot")
	}
	out := *c
	out.restore = true
	return &out
}

// parentArg is the bound value of the parent key.
func (c *Children) parentArg(parent string) (any, error) {
	n, ok := source.NormalizeKey(source.Key{Field: c.parent, Integer: !c.src.stringParent}, parent)
	if !ok {
		return nil, fmt.Errorf("sqlsource: invalid parent key %q", parent)
	}
	if c.src.stringParent {
		return n, nil
	}
	return strconv.ParseInt(n, 10, 64)
}

// checkDB refuses a context whose innermost sqlsource transaction belongs to another database:
// the save would not be atomic.
func (c *Children) checkDB(ctx context.Context) error {
	if st, ok := ctx.Value(txKey{}).(*txState); ok && st.db != c.src.db {
		return errors.New("sqlsource: the context carries a transaction on another database; a child store must use the form's database")
	}
	return nil
}

func (c *Children) where(parent any, keys []string) (string, []any) {
	q := source.Query{Conditions: []source.Condition{{Field: c.parent, Op: source.Eq, Value: parent}}}
	if keys != nil {
		q.Keys = keys
	}
	where, args := c.src.where(q)
	if c.deleted != "" {
		where += " AND " + c.src.dialect.quote(c.deleted) + " IS NULL"
	}
	return where, args
}

// buildSelect is the query Children runs; lock adds the row lock.
func (c *Children) buildSelect(parent any, order string, lock bool) (string, []any) {
	where, args := c.where(parent, nil)
	sql := "SELECT " + c.src.selectList + " FROM " + c.src.table + where + " ORDER BY "
	if order != "" {
		sql += c.src.dialect.quote(order) + " ASC, "
	}
	sql += c.src.dialect.quote(c.src.key.Field) + " ASC"
	return c.src.finish(c.src.lock(sql, lock), args)
}

func (c *Children) buildRemove(parent any, ids []string) (string, []any) {
	where, args := c.where(parent, ids)
	if c.deleted != "" {
		return c.src.finish("UPDATE "+c.src.table+" SET "+c.src.dialect.quote(c.deleted)+" = CURRENT_TIMESTAMP"+where, args)
	}
	if c.kind == direct {
		return c.src.finish("UPDATE "+c.src.table+" SET "+c.src.dialect.quote(c.parent)+" = NULL"+where, args)
	}
	return c.src.finish("DELETE FROM "+c.src.table+where, args)
}

// without is values minus the named columns.
func without(values source.Record, cols ...string) source.Record {
	out := make(source.Record, len(values))
	maps.Copy(out, values)
	for _, k := range cols {
		delete(out, k)
	}
	return out
}

// buildUpdate is the UPDATE of one existing (or, for Direct, selected) row; "" when nothing
// is to be set.
func (c *Children) buildUpdate(parent any, w source.ChildWrite) (string, []any) {
	values := without(w.Values, c.IdentityColumns()...)
	if c.kind == direct {
		values[c.parent] = parent
	}
	if len(values) == 0 {
		return "", nil
	}
	cols := slices.Sorted(maps.Keys(values))
	sets := make([]string, len(cols))
	args := make([]any, 0, len(cols)+2)
	for i, col := range cols {
		sets[i] = c.src.dialect.quote(col) + " = ?"
		args = append(args, values[col])
	}
	var where string
	var wargs []any
	if c.kind == direct {
		// Wherever the row belonged before: only the scope and the key.
		where, wargs = c.src.where(source.Query{Keys: []string{w.ID}})
	} else {
		where, wargs = c.where(parent, []string{w.ID})
	}
	return c.src.finish("UPDATE "+c.src.table+" SET "+strings.Join(sets, ", ")+where, append(args, wargs...))
}

// buildInsert is the INSERT of one new row.
func (c *Children) buildInsert(parent any, w source.ChildWrite) (string, []any, error) {
	values := without(w.Values, c.IdentityColumns()...)
	values[c.parent] = parent
	if w.ID != "" {
		args := c.src.keyArgs([]string{w.ID})
		if len(args) == 0 {
			return "", nil, fmt.Errorf("sqlsource: invalid child id %q", w.ID)
		}
		values[c.src.key.Field] = args[0]
	} else if c.kind == pivot {
		return "", nil, errors.New("sqlsource: a pivot row needs its related id")
	}
	query, args := c.src.buildInsert(values, false)
	return query, args, nil
}

// Children returns the parent's rows ordered by order (if set), then by the key; inside a
// transaction on PostgreSQL and MySQL they are locked FOR UPDATE, as Find.
func (c *Children) Children(ctx context.Context, parent, order string) ([]source.Child, error) {
	if err := c.checkDB(ctx); err != nil {
		return nil, err
	}
	p, err := c.parentArg(parent)
	if err != nil {
		return nil, err
	}
	db, inTx := c.src.runner(ctx)
	query, args := c.buildSelect(p, order, inTx)
	rows, err := c.src.scan(ctx, db, query, args)
	if err != nil {
		return nil, err
	}
	out := make([]source.Child, 0, len(rows))
	for _, r := range rows {
		id, err := c.src.keyString(r[c.src.key.Field])
		if err != nil {
			return nil, err
		}
		out = append(out, source.Child{ID: id, Values: r})
	}
	return out, nil
}

// Save applies diff in one transaction (the one in ctx when called inside InTx): the removals,
// then the rows in order.
func (c *Children) Save(ctx context.Context, parent string, diff source.ChildDiff) error {
	if err := c.checkDB(ctx); err != nil {
		return err
	}
	p, err := c.parentArg(parent)
	if err != nil {
		return err
	}
	type stmt struct {
		restore *source.ChildWrite
		sql     string
		args    []any
	}
	var stmts []stmt
	if len(diff.Removed) > 0 {
		if len(c.src.keyArgs(diff.Removed)) != len(diff.Removed) {
			return errors.New("sqlsource: invalid id in the removed children")
		}
		q, a := c.buildRemove(p, diff.Removed)
		stmts = append(stmts, stmt{sql: q, args: a})
	}
	for _, w := range diff.Rows {
		if w.Exists || c.kind == direct {
			if len(c.src.keyArgs([]string{w.ID})) == 0 {
				return fmt.Errorf("sqlsource: invalid child id %q", w.ID)
			}
			if q, a := c.buildUpdate(p, w); q != "" {
				stmts = append(stmts, stmt{sql: q, args: a})
			}
			continue
		}
		q, a, err := c.buildInsert(p, w)
		if err != nil {
			return err
		}
		insert := stmt{sql: q, args: a}
		if c.restore {
			insert.restore = &w
		}
		stmts = append(stmts, insert)
	}
	return c.src.InTx(ctx, func(ctx context.Context) error {
		tx := txFor(ctx, c.src.db)
		for _, s := range stmts {
			if s.restore != nil {
				ok, err := c.restoreLink(ctx, tx, p, *s.restore)
				if err != nil {
					return err
				}
				if ok {
					continue
				}
			}
			if _, err := tx.ExecContext(ctx, s.sql, s.args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// SaveIDs is Save for a HasMany with nested children. As with Save, the caller
// owns the outer transaction. Foreign keys should cascade when deleting a parent.
func (c *Children) SaveIDs(ctx context.Context, parent string, diff source.ChildDiff) ([]string, error) {
	if c.kind != hasMany {
		// Nested records belong to the selected resource, not a generated link id.
		ids := make([]string, len(diff.Rows))
		for i, row := range diff.Rows {
			if row.ID == "" {
				return nil, errors.New("sqlsource: missing related identity")
			}
			ids[i] = row.ID
		}
		if err := c.Save(ctx, parent, diff); err != nil {
			return nil, err
		}
		return ids, nil
	}
	if err := c.checkDB(ctx); err != nil {
		return nil, err
	}
	p, err := c.parentArg(parent)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(diff.Rows))
	err = c.src.InTx(ctx, func(ctx context.Context) error {
		if len(diff.Removed) > 0 {
			if err := c.Save(ctx, parent, source.ChildDiff{Removed: diff.Removed}); err != nil {
				return err
			}
		}
		for i, row := range diff.Rows {
			if row.Exists {
				if err := c.Save(ctx, parent, source.ChildDiff{Rows: []source.ChildWrite{row}}); err != nil {
					return err
				}
				ids[i] = row.ID
			} else {
				values := without(row.Values, c.IdentityColumns()...)
				values[c.parent] = p
				id, err := c.src.Create(ctx, values)
				if err != nil {
					return err
				}
				ids[i] = id
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func (c *Children) restoreLink(ctx context.Context, tx *sql.Tx, parent any, w source.ChildWrite) (bool, error) {
	values := without(w.Values, c.IdentityColumns()...)
	sets := []string{c.src.dialect.quote(c.deleted) + " = NULL"}
	args := []any{}
	for _, col := range slices.Sorted(maps.Keys(values)) {
		sets = append(sets, c.src.dialect.quote(col)+" = ?")
		args = append(args, values[col])
	}
	all := *c
	all.deleted = ""
	where, bindings := all.where(parent, []string{w.ID})
	q, args := c.src.finish("UPDATE "+c.src.table+" SET "+strings.Join(sets, ", ")+where+" AND "+c.src.dialect.quote(c.deleted)+" IS NOT NULL", append(args, bindings...))
	res, err := tx.ExecContext(ctx, q, args...)
	if err != nil {
		return false, err
	}
	count, err := res.RowsAffected()
	if count > 1 {
		return false, errors.New("sqlsource: duplicate soft-deleted pivot links")
	}
	return count == 1, err
}

// PurgesChildren reports whether an owned child's removal permanently deletes it.
// Soft-deleted rows and detachable links keep their files.
func (c *Children) PurgesChildren() bool { return c.kind == hasMany && c.deleted == "" }
