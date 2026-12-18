package gorm

import (
	"context"
	"errors"
	"github.com/brume-ui/brume-go/source"
	"gorm.io/driver/sqlite"
	orm "gorm.io/gorm"
	"testing"
)

type product struct {
	ID        uint
	Name      string `gorm:"size:80;not null"`
	Price     int
	Tenant    int
	DeletedAt orm.DeletedAt
}

func (p *product) BeforeCreate(*orm.DB) error {
	if p.Tenant == 0 {
		p.Tenant = 7
	}
	return nil
}
func (p *product) BeforeUpdate(*orm.DB) error {
	if p.Price < 0 {
		return errors.New("negative")
	}
	return nil
}
func TestModel(t *testing.T) {
	db, err := orm.Open(sqlite.Open(":memory:"), &orm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&product{}); err != nil {
		t.Fatal(err)
	}
	s, err := New[product](db, func(q *orm.DB) *orm.DB { return q.Where("tenant = ?", 7) })
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id, err := s.Create(ctx, source.Record{"name": "Apple", "price": 4})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, source.Record{"name": "foreign", "tenant": 9}); !errors.Is(err, source.ErrNotFound) {
		t.Fatal(err)
	}
	if err := s.Update(ctx, id, source.Record{"price": -5}); err == nil {
		t.Fatal("hook ignored")
	}
	if err := s.Update(ctx, id, source.Record{"price": 0}); err != nil {
		t.Fatal(err)
	}
	list, err := s.Query(ctx, source.Query{Conditions: []source.Condition{{Field: "name", Op: source.Like, Value: "pp"}}, Limit: 10, Sort: []source.Order{{Field: "id"}}})
	if err != nil || list.Total != 1 || list.Rows[0]["price"] != 0 {
		t.Fatal(err, list)
	}
	if err := s.Update(ctx, id, source.Record{"tenant": 8}); !errors.Is(err, source.ErrNotFound) {
		t.Fatal(err)
	}
	if n, err := s.Delete(ctx, []string{id}); err != nil || n != 1 {
		t.Fatal(err, n)
	}
	var n int64
	db.Unscoped().Model(&product{}).Count(&n)
	if n != 1 {
		t.Fatal("expected soft-delete and failed create rollback", n)
	}
}

func TestChildren(t *testing.T) {
	db, err := orm.Open(sqlite.Open(":memory:"), &orm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&product{}); err != nil {
		t.Fatal(err)
	}
	s, err := New[product](db, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.HasMany("tenant")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ids, err := c.SaveIDs(ctx, "7", source.ChildDiff{Rows: []source.ChildWrite{{Values: source.Record{"name": "one"}}}})
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
	if err = c.Save(ctx, "8", source.ChildDiff{Removed: ids}); err == nil {
		t.Fatal("foreign delete")
	}
	if err = c.Save(ctx, "7", source.ChildDiff{Removed: ids, Rows: []source.ChildWrite{{Values: source.Record{"tenant": 8}}}}); err == nil {
		t.Fatal("foreign insert")
	}
	rows, err := c.Children(ctx, "7", "name")
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
}
