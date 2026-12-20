package gorm

import (
	"context"
	"errors"
	"maps"
	"reflect"

	"github.com/brume-ui/brume-go/source"
	"gorm.io/gorm/schema"
)

// Picker stores selections through the scoped model Source, including its
// callbacks. A Pivot row has both a private link key and a selected record ID.
type Picker[T any] struct {
	rows    *Children[T]
	related string
	targets source.DataSource
}

// Direct attaches selected records by changing a nullable parent FK. The
// caller authorizes the parent, and the Source scope limits selectable rows.
func (s *Source[T]) Direct(parent string) (*Picker[T], error) {
	f := s.model.FieldsByDBName[parent]
	if f == nil || f.PrimaryKey || !f.Readable || !f.Updatable || f.NotNull || f.FieldType.Kind() != reflect.Pointer || !keyField(f) {
		return nil, errors.New("gorm: direct parent must be a nullable writable pointer to a key")
	}
	return &Picker[T]{rows: &Children[T]{s, parent}}, nil
}

// Pivot uses a link model with its own primary key. Put a unique constraint
// on the parent/related pair and supply the same scoped target as the picker.
func (s *Source[T]) Pivot(parent, related string, targets source.DataSource) (*Picker[T], error) {
	rows, err := s.HasMany(parent)
	if err != nil {
		return nil, err
	}
	f := s.model.FieldsByDBName[related]
	if targets == nil || parent == related || !keyField(s.model.FieldsByDBName[parent]) ||
		f == nil || f.PrimaryKey || !f.Creatable || !f.Readable || !keyField(f) ||
		targets.Key().Integer != (f.DataType != schema.String) {
		return nil, errors.New("gorm: invalid pivot identity or target")
	}
	return &Picker[T]{rows: rows, related: related, targets: targets}, nil
}

func keyField(f *schema.Field) bool {
	if f.FieldType.Kind() == reflect.Pointer && f.FieldType.Elem().Kind() == reflect.Pointer {
		return false
	}
	t := f.IndirectFieldType
	switch f.DataType {
	case schema.Int:
		return t.Kind() >= reflect.Int && t.Kind() <= reflect.Int64
	case schema.Uint:
		return t.Kind() >= reflect.Uint && t.Kind() <= reflect.Uint64
	case schema.String:
		return t.Kind() == reflect.String
	}
	return false
}

func (p *Picker[T]) IdentityColumns() []string {
	keys := p.rows.IdentityColumns()
	if p.targets != nil {
		keys = append(keys, p.related)
	}
	return keys
}

func (p *Picker[T]) Children(ctx context.Context, parent, order string) ([]source.Child, error) {
	rows, err := p.rows.Children(ctx, parent, order)
	if err != nil || p.targets == nil {
		return rows, err
	}
	seen := map[string]bool{}
	ids := make([]string, 0, len(rows))
	for i, row := range rows {
		id, ok := source.NormalizeKey(p.targets.Key(), row.Values[p.related])
		if !ok || seen[id] {
			return nil, errors.New("gorm: invalid or duplicate pivot selection")
		}
		seen[id] = true
		rows[i].ID = id
		ids = append(ids, id)
	}
	// A link may outlive its target's visibility. Refuse the entire edit
	// rather than treating hidden rows as omitted selections to delete.
	if len(ids) > 0 {
		key := p.targets.Key()
		result, err := p.targets.Query(ctx, source.Query{Keys: ids, NoCount: true, Lock: true, Limit: len(ids)})
		if err != nil {
			return nil, err
		}
		for _, item := range result.Rows {
			id, ok := source.NormalizeKey(key, item[key.Field])
			if ok {
				delete(seen, id)
			}
		}
		if len(seen) != 0 {
			return nil, source.ErrNotFound
		}
	}
	return rows, nil
}

func (p *Picker[T]) Save(ctx context.Context, parent string, diff source.ChildDiff) error {
	_, err := p.SaveIDs(ctx, parent, diff)
	return err
}

func (p *Picker[T]) SaveIDs(ctx context.Context, parent string, diff source.ChildDiff) ([]string, error) {
	s := p.rows.src
	ids := make([]string, 0, len(diff.Rows))
	err := s.InTx(ctx, func(ctx context.Context) error {
		existing, err := p.Children(ctx, parent, "")
		if err != nil {
			return err
		}
		keys := make(map[string]string, len(existing))
		for _, row := range existing {
			key, ok := source.NormalizeKey(s.Key(), row.Values[s.Key().Field])
			if !ok {
				return source.ErrNotFound
			}
			keys[row.ID] = key
		}
		scoped := p.rows.scoped(parent)
		for _, id := range diff.Removed {
			key, ok := keys[id]
			if !ok {
				return source.ErrNotFound
			}
			if p.targets == nil {
				if err := s.Update(ctx, key, source.Record{p.rows.column: nil}); err != nil {
					return err
				}
			} else {
				n, err := scoped.Delete(ctx, []string{key})
				if err != nil {
					return err
				}
				if n != 1 {
					return source.ErrNotFound
				}
			}
			delete(keys, id)
		}
		seen := map[string]bool{}
		for _, row := range diff.Rows {
			if row.ID == "" || seen[row.ID] {
				return errors.New("gorm: missing or duplicate selection")
			}
			seen[row.ID] = true
			for _, col := range p.IdentityColumns() {
				if _, ok := row.Values[col]; ok {
					return errors.New("gorm: cannot overwrite picker identity")
				}
			}
			values := source.Record{p.rows.column: parent}
			maps.Copy(values, row.Values)
			if p.targets == nil {
				// The form marks every Direct row as existing. A stale
				// submission must not take a row attached to another parent.
				before, err := s.Find(ctx, row.ID)
				if err != nil {
					return err
				}
				if before[p.rows.column] != nil && keys[row.ID] == "" {
					return source.ErrNotFound
				}
				if err := s.Update(ctx, row.ID, values); err != nil {
					return err
				}
				if _, err := scoped.Find(ctx, row.ID); err != nil {
					return err
				}
			} else {
				if _, err := p.targets.Find(ctx, row.ID); err != nil {
					return err
				}
				key, ok := keys[row.ID]
				if ok != row.Exists {
					return source.ErrNotFound
				}
				if ok {
					if err := scoped.Update(ctx, key, row.Values); err != nil {
						return err
					}
				} else {
					values[p.related] = row.ID
					if _, err := scoped.Create(ctx, values); err != nil {
						return err
					}
				}
			}
			ids = append(ids, row.ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}
