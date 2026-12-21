package gorm

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
	"gorm.io/driver/sqlite"
	orm "gorm.io/gorm"
	"gorm.io/gorm/schema"
)

var testDialect = func(*testing.T) orm.Dialector { return sqlite.Open(":memory:") }

// Give each test its own tables, even across concurrent runs on the same
// disposable database. Never migrate or clear a host application's tables.
func testDB(t *testing.T, models ...any) *orm.DB {
	t.Helper()
	var token [8]byte
	if _, err := rand.Read(token[:]); err != nil {
		t.Fatal(err)
	}
	prefix := "brume_gorm_" + hex.EncodeToString(token[:]) + "_"
	dialect := testDialect(t)
	db, err := orm.Open(dialect, &orm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: prefix}})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	})
	if dialect.Name() == "sqlite" {
		pool.SetMaxOpenConns(1)
	} else {
		pool.SetMaxOpenConns(3)
	}
	var version string
	query := "SELECT VERSION()"
	if dialect.Name() == "sqlite" {
		query = "SELECT sqlite_version()"
	}
	if err := db.Raw(query).Scan(&version).Error; err != nil || version == "" {
		t.Fatalf("server version: %q %v", version, err)
	}
	t.Logf("%s %s", dialect.Name(), version)
	t.Cleanup(func() {
		if err := db.Migrator().DropTable(models...); err != nil {
			t.Error(err)
		}
	})
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	return db
}

type product struct {
	ID        uint
	Name      string `gorm:"size:80;not null"`
	Price     int
	Tenant    int
	ParentID  uint
	DeletedAt orm.DeletedAt
}

func (p *product) BeforeCreate(*orm.DB) error {
	if p.Tenant == 0 {
		p.Tenant = 7
	}
	return nil
}

var errNegativePrice = errors.New("negative price")

func (p *product) BeforeUpdate(*orm.DB) error {
	if p.Price < 0 {
		return errNegativePrice
	}
	return nil
}
func TestModel(t *testing.T) {
	db := testDB(t, &product{})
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
	if err := s.Update(ctx, id, source.Record{"price": -5}); !errors.Is(err, errNegativePrice) {
		t.Fatal("hook ignored")
	}
	if err := s.Update(ctx, id, source.Record{"price": 0}); err != nil {
		t.Fatal(err)
	}
	list, err := s.Query(ctx, source.Query{Conditions: []source.Condition{{Field: "name", Op: source.Like, Value: "pp"}}, Limit: 10, Sort: []source.Order{{Field: "id"}}})
	if err != nil || list.Total != 1 || len(list.Rows) != 1 || list.Rows[0]["price"] != 0 {
		t.Fatal(err, list)
	}
	if err := s.Update(ctx, id, source.Record{"tenant": 8}); !errors.Is(err, source.ErrNotFound) {
		t.Fatal(err)
	}
	if n, err := s.Delete(ctx, []string{id}); err != nil || n != 1 {
		t.Fatal(err, n)
	}
	var n int64
	if err := db.Unscoped().Model(&product{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Find(ctx, id); !errors.Is(err, source.ErrNotFound) {
		t.Fatal("deleted row visible", err)
	}
	if n != 1 {
		t.Fatal("expected soft-delete and failed create rollback", n)
	}
}

func TestChildren(t *testing.T) {
	db := testDB(t, &product{})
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

type membership struct {
	ID       uint
	OwnerID  uint
	MemberID uint
}

func TestRelationTable(t *testing.T) {
	db := testDB(t, &membership{})
	r, err := Relations[membership](db)
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Pivot("owner_id", "member_id")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err = p.Save(ctx, "3", source.ChildDiff{Rows: []source.ChildWrite{{ID: "4", Values: source.Record{}}}}); err != nil {
		t.Fatal(err)
	}
	rows, err := p.Children(ctx, "3", "")
	if err != nil || len(rows) != 1 || rows[0].ID != "4" {
		t.Fatal(rows, err)
	}
	// The SQL store enforces its explicit scope even when the submitted
	// keys include a valid record outside that scope.
	if err := p.Save(ctx, "3", source.ChildDiff{Rows: []source.ChildWrite{{ID: "5"}}}); err != nil {
		t.Fatal(err)
	}
	all, err := r.Direct("owner_id")
	if err != nil {
		t.Fatal(err)
	}
	d, err := r.Direct("owner_id", sqlsource.Scope(func(s *sqlsource.Select) { s.Where("member_id = ?", 4) }))
	if err != nil {
		t.Fatal(err)
	}
	both, err := all.Children(ctx, "3", "member_id")
	if err != nil || len(both) != 2 {
		t.Fatal(both, err)
	}
	allowed, foreign := both[0].ID, both[1].ID
	if err := d.Save(ctx, "7", source.ChildDiff{Rows: []source.ChildWrite{{ID: allowed}, {ID: foreign}}}); err != nil {
		t.Fatal(err)
	}
	if rows, err = all.Children(ctx, "7", ""); err != nil || len(rows) != 1 || rows[0].ID != allowed {
		t.Fatal(rows, err)
	}
	if err := d.Save(ctx, "7", source.ChildDiff{Removed: []string{allowed}}); err != nil {
		t.Fatal(err)
	}
	if rows, err = all.Children(ctx, "7", ""); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if rows, err = all.Children(ctx, "3", ""); err != nil || len(rows) != 1 || rows[0].ID != foreign {
		t.Fatal(rows, err)
	}
	var count int64
	if err := db.Model(&membership{}).Where("id = ? AND owner_id IS NULL", allowed).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("missing detached row", count, err)
	}
}

// One outer transaction must cover GORM root writes, scoped model children and
// the SQL pivot. Observe both the in-flight view and the committed state.
func TestSharedTransaction(t *testing.T) {
	db := testDB(t, &product{}, &membership{})
	s, err := New[product](db, func(q *orm.DB) *orm.DB { return q.Where("tenant = ?", 7) })
	if err != nil {
		t.Fatal(err)
	}
	children, err := s.HasMany("parent_id")
	if err != nil {
		t.Fatal(err)
	}
	links, err := Relations[membership](db)
	if err != nil {
		t.Fatal(err)
	}
	pivot, err := links.Pivot("owner_id", "member_id")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	abort := errors.New("roll back outer transaction")
	for _, rollback := range []bool{true, false} {
		var parent, child string
		check := func(ctx context.Context, present bool) error {
			row, err := s.Find(ctx, parent)
			if present {
				if err != nil {
					return err
				}
				if row["name"] != "root" {
					return errors.New("wrong parent")
				}
			} else if !errors.Is(err, source.ErrNotFound) {
				return errors.New("uncommitted parent visible")
			}
			rows, err := children.Children(ctx, parent, "")
			if err != nil {
				return err
			}
			members, err := pivot.Children(ctx, parent, "")
			if err != nil {
				return err
			}
			if present {
				if len(rows) != 1 || rows[0].ID != child || rows[0].Values["name"] != "line" || len(members) != 1 || members[0].ID != child {
					return errors.New("missing child or pivot")
				}
			} else if len(rows) != 0 || len(members) != 0 {
				return errors.New("uncommitted children visible")
			}
			return nil
		}
		err := s.InTx(ctx, func(tx context.Context) error {
			var err error
			parent, err = s.Create(tx, source.Record{"name": "root"})
			if err != nil {
				return err
			}
			ids, err := children.SaveIDs(tx, parent, source.ChildDiff{Rows: []source.ChildWrite{{Values: source.Record{"name": "line"}}}})
			if err != nil {
				return err
			}
			if len(ids) != 1 {
				return errors.New("missing child ID")
			}
			child = ids[0]
			if err := pivot.Save(tx, parent, source.ChildDiff{Rows: []source.ChildWrite{{ID: child}}}); err != nil {
				return err
			}
			if err := check(tx, true); err != nil {
				return err
			}
			// The live databases have independent connections. A read outside
			// the transaction must not see its uncommitted writes.
			if db.Dialector.Name() != "sqlite" {
				if err := check(ctx, false); err != nil {
					return err
				}
			}
			if rollback {
				return abort
			}
			return nil
		})
		if rollback && !errors.Is(err, abort) || !rollback && err != nil {
			t.Fatalf("rollback=%v: %v", rollback, err)
		}
		if err := check(ctx, !rollback); err != nil {
			t.Fatal(err)
		}
	}
}

// The parent foreign key and tenant scope are independent. Test both a
// different tenant under the same parent and a sibling parent in this tenant.
func TestTenantAndParentIsolation(t *testing.T) {
	db := testDB(t, &product{})
	ctx := context.Background()
	all, err := New[product](db, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New[product](db, func(q *orm.DB) *orm.DB { return q.Where("tenant = ?", 7) })
	if err != nil {
		t.Fatal(err)
	}
	children, err := s.HasMany("parent_id")
	if err != nil {
		t.Fatal(err)
	}
	other, err := all.Create(ctx, source.Record{"name": "private", "tenant": 8, "parent_id": 11})
	if err != nil {
		t.Fatal(err)
	}
	sibling, err := s.Create(ctx, source.Record{"name": "sibling", "parent_id": 12})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := children.SaveIDs(ctx, "11", source.ChildDiff{Rows: []source.ChildWrite{
		{Values: source.Record{"name": "one"}}, {Values: source.Record{"name": "two"}},
	}})
	if err != nil || len(ids) != 2 || ids[0] == ids[1] {
		t.Fatal(ids, err)
	}
	if _, err := s.Find(ctx, other); !errors.Is(err, source.ErrNotFound) {
		t.Fatal("foreign tenant visible", err)
	}
	if err := s.Update(ctx, other, source.Record{"name": "leaked"}); !errors.Is(err, source.ErrNotFound) {
		t.Fatal("foreign update", err)
	}
	if n, err := s.Delete(ctx, []string{other}); n != 0 || err != nil {
		t.Fatal("foreign delete", n, err)
	}
	list, err := s.Query(ctx, source.Query{Keys: []string{other, sibling}})
	if err != nil || list.Total != 1 || len(list.Rows) != 1 || list.Rows[0]["name"] != "sibling" {
		t.Fatal(list, err)
	}
	for _, key := range []string{other, sibling} {
		if err := children.Save(ctx, "11", source.ChildDiff{Rows: []source.ChildWrite{{ID: key, Exists: true, Values: source.Record{"name": "leaked"}}}}); !errors.Is(err, source.ErrNotFound) {
			t.Fatal("foreign child update", err)
		}
		if err := children.Save(ctx, "11", source.ChildDiff{Removed: []string{ids[0], key}}); !errors.Is(err, source.ErrNotFound) {
			t.Fatal("foreign child delete", err)
		}
	}
	if err := children.Save(ctx, "11", source.ChildDiff{Rows: []source.ChildWrite{{Values: source.Record{"name": "forbidden", "tenant": 8}}}}); !errors.Is(err, source.ErrNotFound) {
		t.Fatal("foreign child insert", err)
	}
	// BeforeUpdate on the second writer fails after the first delete and
	// insert. All three changes must roll back, including the soft-delete.
	if err := children.Save(ctx, "11", source.ChildDiff{Removed: ids[:1], Rows: []source.ChildWrite{
		{Values: source.Record{"name": "transient"}},
		{ID: ids[1], Exists: true, Values: source.Record{"price": -1}},
	}}); !errors.Is(err, errNegativePrice) {
		t.Fatal("child hook", err)
	}
	rows, err := children.Children(ctx, "11", "")
	if err != nil || len(rows) != 2 || rows[0].ID != ids[0] || rows[1].ID != ids[1] || rows[0].Values["name"] != "one" || rows[1].Values["name"] != "two" {
		t.Fatal(rows, err)
	}
	for key, name := range map[string]string{other: "private", sibling: "sibling"} {
		row, err := all.Find(ctx, key)
		if err != nil || row["name"] != name {
			t.Fatal(row, err)
		}
	}
	var total int64
	if err := db.Unscoped().Model(&product{}).Count(&total).Error; err != nil || total != 4 {
		t.Fatal(total, err)
	}
	if err := children.Save(ctx, "11", source.ChildDiff{Removed: ids[:1], Rows: []source.ChildWrite{{ID: ids[1], Exists: true, Values: source.Record{"name": "updated"}}}}); err != nil {
		t.Fatal(err)
	}
	rows, err = children.Children(ctx, "11", "")
	if err != nil || len(rows) != 1 || rows[0].ID != ids[1] || rows[0].Values["name"] != "updated" {
		t.Fatal(rows, err)
	}
}

type hookItem struct {
	ID     uint
	Tenant int
	Name   string
	Slug   string
	Note   string
	Locked string `gorm:"<-:create"`
}

func (p *hookItem) BeforeUpdate(*orm.DB) error {
	p.Slug = "derived-" + p.Name
	if p.Name == "" {
		p.Slug = ""
	}
	p.Note = "hook-only"
	p.Tenant = 9
	return nil
}

func TestUpdateHookColumns(t *testing.T) {
	db := testDB(t, &hookItem{})
	base, err := New[hookItem](db, func(q *orm.DB) *orm.DB { return q.Where("tenant = ?", 7) })
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id, err := base.Create(ctx, source.Record{"tenant": 7, "name": "A", "slug": "derived-A", "note": "original"})
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"", "*", "id", "locked", "unknown", "Slug", "slug, tenant"} {
		if _, err := base.WithUpdateHookColumns(col); err == nil {
			t.Fatalf("accepted %q", col)
		}
	}
	selected, err := base.WithUpdateHookColumns("slug")
	if err != nil {
		t.Fatal(err)
	}
	check := func(name, slug string) {
		t.Helper()
		got, err := base.Find(ctx, id)
		if err != nil || got["name"] != name || got["slug"] != slug || got["note"] != "original" || got["tenant"] != 7 {
			t.Fatal(got, err)
		}
	}
	if err := base.Update(ctx, id, source.Record{"name": "B"}); err != nil {
		t.Fatal(err)
	}
	check("B", "derived-A")
	if err := selected.Update(ctx, id, source.Record{"name": "C"}); err != nil {
		t.Fatal(err)
	}
	check("C", "derived-C")
	if err := selected.Update(ctx, id, source.Record{"slug": "forged"}); err == nil {
		t.Fatal("accepted derived field input")
	}
	check("C", "derived-C")
	if err := selected.Update(ctx, id, source.Record{"name": ""}); err != nil {
		t.Fatal(err)
	}
	check("", "")
	foreign, err := New[hookItem](db, func(q *orm.DB) *orm.DB { return q.Where("tenant = ?", 9) })
	if err != nil {
		t.Fatal(err)
	}
	other, err := foreign.Create(ctx, source.Record{"tenant": 9, "name": "other"})
	if err != nil {
		t.Fatal(err)
	}
	if err := selected.Update(ctx, other, source.Record{"name": "changed"}); !errors.Is(err, source.ErrNotFound) {
		t.Fatal(err)
	}
	if row, err := foreign.Find(ctx, other); err != nil || row["name"] != "other" {
		t.Fatal(row, err)
	}
}
