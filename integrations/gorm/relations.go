package gorm

import (
	"errors"
	"github.com/brume-ui/brume-go/source/sqlsource"
	orm "gorm.io/gorm"
)

// RelationTable resolves an explicitly selected join or child model. These are
// SQL stores: pass tenant rules as sqlsource.Scope. Use HasMany for model hooks.
type RelationTable[T any] struct {
	source  *Source[T]
	dialect sqlsource.Dialect
}

func Relations[T any](db *orm.DB) (*RelationTable[T], error) {
	s, err := New[T](db, nil)
	if err != nil {
		return nil, err
	}
	d := map[string]sqlsource.Dialect{"sqlite": sqlsource.SQLite, "mysql": sqlsource.MySQL, "postgres": sqlsource.Postgres}[db.Dialector.Name()]
	return &RelationTable[T]{s, d}, nil
}

func (r *RelationTable[T]) Pivot(parent, related string, opts ...sqlsource.Option) (*sqlsource.Children, error) {
	m := r.source.model
	if parent == related || m.FieldsByDBName[parent] == nil || m.FieldsByDBName[related] == nil {
		return nil, errors.New("gorm: invalid pivot keys")
	}
	db, err := r.source.db.DB()
	if err != nil {
		return nil, err
	}
	return sqlsource.Pivot(db, r.dialect, m.Table, parent, related, opts...), nil
}
func (r *RelationTable[T]) Direct(parent string, opts ...sqlsource.Option) (*sqlsource.Children, error) {
	m := r.source.model
	if f := m.FieldsByDBName[parent]; f == nil || f.PrimaryKey || !f.Updatable {
		return nil, errors.New("gorm: invalid parent")
	}
	db, err := r.source.db.DB()
	if err != nil {
		return nil, err
	}
	key := r.source.Key()
	option := sqlsource.Key(key.Field)
	if !key.Integer {
		option = sqlsource.StringKey(key.Field)
	}
	return sqlsource.Direct(db, r.dialect, m.Table, parent, append(opts, option)...), nil
}
