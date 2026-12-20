package gorm

import (
	"context"
	"errors"
	"maps"

	"github.com/brume-ui/brume-go/source"
	orm "gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// HasMany keeps the model scope, hooks and transaction of the source.
// Only the server supplies the parent column and the authorized parent ID.
func (s *Source[T]) HasMany(column string) (*Children[T], error) {
	f := s.model.FieldsByDBName[column]
	if f == nil || f.PrimaryKey || !f.Creatable || !f.Readable {
		return nil, errors.New("gorm: invalid parent column")
	}
	return &Children[T]{s, column}, nil
}

type Children[T any] struct {
	src    *Source[T]
	column string
}

func (c *Children[T]) IdentityColumns() []string { return []string{c.column, c.src.Key().Field} }
func (c *Children[T]) validParent(parent string) bool {
	field := c.src.model.FieldsByDBName[c.column]
	k := source.Key{Field: c.column, Integer: field.DataType == schema.Uint || field.DataType == schema.Int}
	v, ok := source.NormalizeKey(k, parent)
	return ok && v == parent
}
func (c *Children[T]) scoped(parent string) *Source[T] {
	s := *c.src
	s.scope = func(db *orm.DB) *orm.DB {
		if c.src.scope != nil {
			db = c.src.scope(db)
		}
		return db.Where(clause.Eq{Column: clause.Column{Name: c.column}, Value: parent})
	}
	return &s
}

func (c *Children[T]) Children(ctx context.Context, parent, order string) ([]source.Child, error) {
	if !c.validParent(parent) {
		return nil, source.ErrNotFound
	}
	s := c.scoped(parent)
	if err := s.checkTransaction(ctx); err != nil {
		return nil, err
	}
	db := s.session(ctx, true)
	if s.base.Transaction(ctx) != nil {
		db = db.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if order != "" {
		if s.model.FieldsByDBName[order] == nil {
			return nil, errors.New("gorm: unknown order column")
		}
		db = db.Order(clause.OrderByColumn{Column: clause.Column{Name: order}})
	}
	var rows []T
	if err := db.Order(clause.OrderByColumn{Column: clause.Column{Name: s.Key().Field}}).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]source.Child, 0, len(rows))
	for i := range rows {
		values := s.record(ctx, &rows[i])
		id, ok := source.NormalizeKey(s.Key(), values[s.Key().Field])
		if !ok {
			return nil, source.ErrNotFound
		}
		out = append(out, source.Child{ID: id, Values: values})
	}
	return out, nil
}
func (c *Children[T]) Save(ctx context.Context, parent string, diff source.ChildDiff) error {
	_, err := c.SaveIDs(ctx, parent, diff)
	return err
}
func (c *Children[T]) SaveIDs(ctx context.Context, parent string, diff source.ChildDiff) ([]string, error) {
	if !c.validParent(parent) {
		return nil, source.ErrNotFound
	}
	s := c.scoped(parent)
	var ids []string
	err := s.InTx(ctx, func(ctx context.Context) error {
		if len(diff.Removed) > 0 {
			n, err := s.Delete(ctx, diff.Removed)
			if err != nil {
				return err
			}
			if n != len(diff.Removed) {
				return source.ErrNotFound
			}
		}
		for _, row := range diff.Rows {
			for _, column := range c.IdentityColumns() {
				if _, ok := row.Values[column]; ok {
					return errors.New("gorm: cannot overwrite identity")
				}
			}
			id := row.ID
			if row.Exists {
				if err := s.Update(ctx, id, row.Values); err != nil {
					return err
				}
			} else {
				values := source.Record{c.column: parent}
				maps.Copy(values, row.Values)
				var err error
				id, err = s.Create(ctx, values)
				if err != nil {
					return err
				}
			}
			ids = append(ids, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}
