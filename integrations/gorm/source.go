// Package gorm implements a model-backed Brume DataSource with native GORM hooks.
package gorm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
	orm "gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

type Source[T any] struct {
	base        *sqlsource.Source
	db          *orm.DB
	model       *schema.Schema
	scope       func(*orm.DB) *orm.DB
	hookColumns []string
}

// New accepts a struct type and a scope applied on every read, update and delete.
// Populate tenant ownership in a create hook. An out-of-scope insert rolls back.
func New[T any](db *orm.DB, scope func(*orm.DB) *orm.DB) (*Source[T], error) {
	if db == nil || reflect.TypeOf(new(T)).Elem().Kind() != reflect.Struct {
		return nil, errors.New("gorm: expected database and struct model")
	}
	stmt := &orm.Statement{DB: db}
	if err := stmt.Parse(new(T)); err != nil {
		return nil, err
	}
	m := stmt.Schema
	if len(m.PrimaryFields) != 1 {
		return nil, errors.New("gorm: exactly one primary key required")
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	d, ok := map[string]sqlsource.Dialect{"sqlite": sqlsource.SQLite, "postgres": sqlsource.Postgres, "mysql": sqlsource.MySQL}[db.Dialector.Name()]
	if !ok {
		return nil, errors.New("gorm: unsupported database")
	}
	pk := m.PrimaryFields[0]
	key := sqlsource.Key(pk.DBName)
	if pk.DataType != schema.Int && pk.DataType != schema.Uint {
		key = sqlsource.StringKey(pk.DBName)
	}
	return &Source[T]{base: sqlsource.New(pool, d, m.Table, key), db: db, model: m, scope: scope}, nil
}

// WithUpdateHookColumns returns a copy with the given DB columns reserved
// for model hooks on nonempty updates. These columns are selected alongside
// submitted values, but cannot be supplied directly to Update. Create is
// unchanged. Call with no arguments to reset the list.
func (s *Source[T]) WithUpdateHookColumns(columns ...string) (*Source[T], error) {
	clone := *s
	clone.hookColumns = nil
	for _, name := range columns {
		field := s.model.FieldsByDBName[name]
		if name == "" || field == nil || field.PrimaryKey || !field.Updatable || !field.Readable || slices.Contains(clone.hookColumns, name) {
			return nil, fmt.Errorf("gorm: invalid update hook column %q", name)
		}
		clone.hookColumns = append(clone.hookColumns, name)
	}
	return &clone, nil
}

func (s *Source[T]) Key() source.Key { return s.base.Key() }
func (s *Source[T]) checkTransaction(ctx context.Context) error {
	if tx, ok := sqlsource.Tx(ctx); ok && tx != s.base.Transaction(ctx) {
		return errors.New("gorm: related models must use the same database transaction")
	}
	return nil
}
func (s *Source[T]) InTx(ctx context.Context, fn func(context.Context) error) error {
	if err := s.checkTransaction(ctx); err != nil {
		return err
	}
	return s.base.InTx(ctx, fn)
}
func (s *Source[T]) session(ctx context.Context, scoped bool) *orm.DB {
	db := s.db.Session(&orm.Session{Context: ctx, NewDB: true})
	if tx := s.base.Transaction(ctx); tx != nil {
		db = db.Session(&orm.Session{Context: ctx, SkipDefaultTransaction: true, Initialized: true})
		db.Statement.ConnPool = tx
	}
	if scoped && s.scope != nil {
		db = s.scope(db)
	}
	return db
}
func (s *Source[T]) record(ctx context.Context, item *T) source.Record {
	out := source.Record{}
	for _, field := range s.model.Fields {
		if field.Readable && field.DBName != "" {
			v, _ := field.ValueOf(ctx, reflect.ValueOf(item))
			// A nullable foreign key is represented on the wire as a scalar or null.
			if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && keyField(field) {
				if rv.IsNil() {
					v = nil
				} else {
					v = rv.Elem().Interface()
				}
			}
			out[field.DBName] = v
		}
	}
	return out
}
func (s *Source[T]) Query(ctx context.Context, q source.Query) (source.Result, error) {
	var result source.Result
	if err := s.checkTransaction(ctx); err != nil {
		return result, err
	}
	db := s.session(ctx, true).Model(new(T))
	cond, args := s.base.Predicate(q)
	if cond != "" {
		db = db.Where(cond, args...)
	}
	if !q.NoCount {
		var n int64
		if err := db.Session(&orm.Session{}).Count(&n).Error; err != nil {
			return result, err
		}
		result.Total = int(n)
	}
	for _, sort := range q.Sort {
		if _, ok := s.model.FieldsByDBName[sort.Field]; !ok {
			return result, fmt.Errorf("gorm: invalid sort %s", sort.Field)
		}
		if sort.NullsLast {
			db = db.Order(db.Statement.Quote(sort.Field) + " IS NULL")
		}
		db = db.Order(clause.OrderByColumn{Column: clause.Column{Name: sort.Field}, Desc: sort.Desc})
	}
	if q.Limit > 0 {
		db = db.Limit(q.Limit).Offset(q.Offset)
	}
	if q.Lock && s.base.Transaction(ctx) != nil {
		db = db.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var rows []T
	if err := db.Find(&rows).Error; err != nil {
		return result, err
	}
	for i := range rows {
		result.Rows = append(result.Rows, s.record(ctx, &rows[i]))
	}
	return result, nil
}
func (s *Source[T]) load(ctx context.Context, key string) (*T, error) {
	if err := s.checkTransaction(ctx); err != nil {
		return nil, err
	}
	canonical, ok := source.NormalizeKey(s.Key(), key)
	if !ok || canonical != key {
		return nil, source.ErrNotFound
	}
	db := s.session(ctx, true)
	if s.base.Transaction(ctx) != nil {
		db = db.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	row := new(T)
	err := db.Where(clause.Eq{Column: clause.Column{Name: s.Key().Field}, Value: key}).Take(row).Error
	if errors.Is(err, orm.ErrRecordNotFound) {
		return nil, source.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if id, _ := source.NormalizeKey(s.Key(), s.record(ctx, row)[s.Key().Field]); id != key {
		return nil, source.ErrNotFound
	}
	return row, nil
}
func (s *Source[T]) Find(ctx context.Context, key string) (source.Record, error) {
	row, err := s.load(ctx, key)
	if err != nil {
		return nil, err
	}
	return s.record(ctx, row), nil
}
func (s *Source[T]) apply(ctx context.Context, row *T, values source.Record, create bool) ([]string, error) {
	var selected []string
	for name, v := range values {
		field := s.model.FieldsByDBName[name]
		if field == nil || field.PrimaryKey && (!create || field.AutoIncrement) || create && !field.Creatable || !create && (!field.Updatable || slices.Contains(s.hookColumns, name)) {
			return nil, fmt.Errorf("gorm: invalid write column %s", name)
		}
		// GORM's pointer setter expects a typed number, while picker IDs are decimal strings.
		if text, ok := v.(string); ok && field.FieldType.Kind() == reflect.Pointer && keyField(field) && (field.DataType == schema.Int || field.DataType == schema.Uint) {
			n := reflect.New(field.FieldType.Elem()).Elem()
			if field.DataType == schema.Uint {
				value, err := strconv.ParseUint(text, 10, n.Type().Bits())
				if err != nil {
					return nil, err
				}
				n.SetUint(value)
			} else {
				value, err := strconv.ParseInt(text, 10, n.Type().Bits())
				if err != nil {
					return nil, err
				}
				n.SetInt(value)
			}
			v = n.Interface()
		}
		if err := field.Set(ctx, reflect.ValueOf(row), v); err != nil {
			return nil, err
		}
		selected = append(selected, name)
	}
	return selected, nil
}
func (s *Source[T]) Create(ctx context.Context, values source.Record) (string, error) {
	var id string
	err := s.InTx(ctx, func(ctx context.Context) error {
		row := new(T)
		if _, err := s.apply(ctx, row, values, true); err != nil {
			return err
		}
		if err := s.session(ctx, false).Omit(clause.Associations).Create(row).Error; err != nil {
			return err
		}
		var ok bool
		id, ok = source.NormalizeKey(s.Key(), s.record(ctx, row)[s.Key().Field])
		if !ok {
			return errors.New("gorm: invalid created key")
		}
		_, err := s.load(ctx, id)
		return err
	})
	if err != nil {
		return "", err
	}
	return id, nil
}
func (s *Source[T]) Update(ctx context.Context, key string, values source.Record) error {
	return s.InTx(ctx, func(ctx context.Context) error {
		row, err := s.load(ctx, key)
		if err != nil {
			return err
		}
		cols, err := s.apply(ctx, row, values, false)
		if err != nil || len(cols) == 0 {
			return err
		}
		cols = append(cols, s.hookColumns...)
		if err := s.session(ctx, true).Model(row).Select(cols).Updates(row).Error; err != nil {
			return err
		}
		_, err = s.load(ctx, key)
		return err
	})
}
func (s *Source[T]) Delete(ctx context.Context, keys []string) (int, error) {
	n := 0
	err := s.InTx(ctx, func(ctx context.Context) error {
		for _, key := range keys {
			row, err := s.load(ctx, key)
			if errors.Is(err, source.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			result := s.session(ctx, true).Delete(row)
			if result.Error != nil {
				return result.Error
			}
			n += int(result.RowsAffected)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
