package gorm

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/source"
	orm "gorm.io/gorm"
)

type team struct {
	ID     uint
	Tenant int
	Name   string
	LeadID *uint
}
type member struct {
	ID     uint
	Tenant int
	Name   string
	TeamID *uint
	Note   string
}
type teamLink struct {
	ID       uint
	Tenant   int
	TeamID   uint
	MemberID uint
	Note     string
}
type modelEvent struct {
	ID   uint
	Kind string
}

var errHook = errors.New("rejected note")

func event(tx *orm.DB, kind, note string) error {
	if err := tx.Create(&modelEvent{Kind: kind}).Error; err != nil {
		return err
	}
	if note == "reject" {
		return errHook
	}
	return nil
}
func (m *member) AfterUpdate(tx *orm.DB) error { return event(tx, "member.update", m.Note) }
func (l *teamLink) BeforeCreate(*orm.DB) error {
	if l.Tenant == 0 {
		l.Tenant = 7
	}
	return nil
}
func (l *teamLink) AfterCreate(tx *orm.DB) error { return event(tx, "link.create", l.Note) }
func (l *teamLink) AfterUpdate(tx *orm.DB) error { return event(tx, "link.update", l.Note) }
func (l *teamLink) AfterDelete(tx *orm.DB) error { return event(tx, "link.delete", l.Note) }

func tenantModel[T any](t *testing.T, db *orm.DB) *Source[T] {
	t.Helper()
	s, err := New[T](db, func(q *orm.DB) *orm.DB { return q.Where("tenant = ?", 7) })
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func seedPickers(t *testing.T) *orm.DB {
	t.Helper()
	db := testDB(t, &team{}, &member{}, &teamLink{}, &modelEvent{})
	for _, item := range []any{
		&team{ID: 11, Tenant: 7, Name: "Alpha"}, &team{ID: 12, Tenant: 7, Name: "Beta"},
		&member{ID: 21, Tenant: 7, Name: "Ann"}, &member{ID: 22, Tenant: 8, Name: "Bob"},
	} {
		if err := db.Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// Use the core form's row plan and persistence order with actual GORM
// transactions. A hook error must undo both the root and the event log.
func TestGORMRelationForms(t *testing.T) {
	for _, kind := range []string{"BelongsTo", "Pivot", "Direct"} {
		t.Run(kind, func(t *testing.T) {
			db := seedPickers(t)
			owners := tenantModel[team](t, db)
			people := tenantModel[member](t, db)
			links := tenantModel[teamLink](t, db)
			ctx := context.Background()
			choices := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) { return people, nil }, "name")
			pivot, err := links.Pivot("team_id", "member_id", people)
			if err != nil {
				t.Fatal(err)
			}
			direct, err := people.Direct("team_id")
			if err != nil {
				t.Fatal(err)
			}
			save := func(id, note string) error {
				return owners.InTx(ctx, func(tx context.Context) error {
					row, err := owners.Find(tx, "11")
					if err != nil {
						return err
					}
					f := form.New("Teams").ForRecord(row)
					f.Text("name", "Name")
					p := f.RelationPicker("members", "Members", choices)
					switch kind {
					case "BelongsTo":
						p.Multiple(false).BelongsTo("lead_id", people)
					case "Pivot":
						p.Pivot(pivot)
					case "Direct":
						p.Direct(direct)
					}
					p.Extra(func(fields *form.Form) { fields.Text("note", "Note") })
					var input any
					if id != "" {
						input = map[string]any{"id": id, "note": note}
					}
					if kind != "BelongsTo" {
						if id == "" {
							input = []any{}
						} else {
							input = []any{input}
						}
					}
					values := map[string]any{"name": note, "members": input}
					env := form.Env{Context: tx, Source: owners, RecordKey: "11", SubmitURL: "/teams/11", OptionsURL: "/teams/11/options", Locale: "zh_TW"}
					clean, err := f.ValidateSave(tx, env, values)
					if err != nil {
						return err
					}
					columns, err := f.Fill(clean)
					if err != nil {
						return err
					}
					if err := owners.Update(tx, "11", columns); err != nil {
						return err
					}
					return f.SaveRelations(tx, "11")
				})
			}
			check := func(name string, attached bool, wantEvents ...string) {
				t.Helper()
				owner, err := owners.Find(ctx, "11")
				if err != nil || owner["name"] != name {
					t.Fatal(owner, err)
				}
				person, err := people.Find(ctx, "21")
				if err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "BelongsTo", "Direct":
					value, want := owner["lead_id"], uint(21)
					if kind == "Direct" {
						value, want = person["team_id"], 11
					}
					if attached && (value != want || person["note"] != name) || !attached && value != nil {
						t.Fatal(owner, person)
					}
				case "Pivot":
					children, err := pivot.Children(ctx, "11", "")
					if err != nil {
						t.Fatal(err)
					}
					if attached && (len(children) != 1 || children[0].ID != "21" || children[0].Values["note"] != name) || !attached && len(children) != 0 {
						t.Fatal(children)
					}
				}
				var events []string
				if err := db.Model(&modelEvent{}).Order("id").Pluck("kind", &events).Error; err != nil || fmt.Sprint(events) != fmt.Sprint(wantEvents) {
					t.Fatalf("events %v want %v: %v", events, wantEvents, err)
				}
			}
			if err := save("22", "forbidden"); err == nil {
				t.Fatal("accepted foreign member")
			}
			check("Alpha", false)
			if err := save("21", "reject"); !errors.Is(err, errHook) {
				t.Fatal(err)
			}
			check("Alpha", false)
			if err := save("21", "added"); err != nil {
				t.Fatal(err)
			}
			events := []string{"member.update", "member.update"}
			if kind == "Pivot" {
				events = []string{"link.create", "link.update"}
			}
			check("added", true, events[:1]...)
			if err := save("21", "reject"); !errors.Is(err, errHook) {
				t.Fatal(err)
			}
			check("added", true, events[:1]...)
			if err := save("21", "edited"); err != nil {
				t.Fatal(err)
			}
			check("edited", true, events...)
			if err := save("", "cleared"); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "Pivot":
				events = append(events, "link.delete")
			case "Direct":
				events = append(events, "member.update")
			}
			check("cleared", false, events...)
		})
	}
}

func TestPickerOwnership(t *testing.T) {
	ctx := context.Background()
	db := seedPickers(t)
	people := tenantModel[member](t, db)
	links := tenantModel[teamLink](t, db)
	pivot, err := links.Pivot("team_id", "member_id", people)
	if err != nil {
		t.Fatal(err)
	}
	direct, err := people.Direct("team_id")
	if err != nil {
		t.Fatal(err)
	}
	attach := func(id string) source.ChildDiff {
		return source.ChildDiff{Rows: []source.ChildWrite{{ID: id, Values: source.Record{"note": "assigned"}}}}
	}
	detach := source.ChildDiff{Removed: []string{"21"}}
	for _, store := range []source.ChildIDStore{pivot, direct} {
		if err := store.Save(ctx, "11", attach("22")); !errors.Is(err, source.ErrNotFound) {
			t.Fatal("foreign tenant", err)
		}
		for _, column := range store.(source.ChildIdentity).IdentityColumns() {
			bad := attach("21")
			bad.Rows[0].Values[column] = 12
			if err := store.Save(ctx, "11", bad); err == nil {
				t.Fatal("accepted identity override", column)
			}
		}
		ids, err := store.SaveIDs(ctx, "11", attach("21"))
		if err != nil || len(ids) != 1 || ids[0] != "21" {
			t.Fatal(ids, err)
		}
		if err := store.Save(ctx, "12", detach); !errors.Is(err, source.ErrNotFound) {
			t.Fatal("foreign parent removal", err)
		}
		stale := attach("21")
		stale.Rows[0].Exists = true
		if err := store.Save(ctx, "12", stale); !errors.Is(err, source.ErrNotFound) {
			t.Fatal("foreign parent update", err)
		}
		rows, err := store.Children(ctx, "11", "")
		if err != nil || len(rows) != 1 || rows[0].ID != "21" {
			t.Fatal(rows, err)
		}
	}
	// A shared target has independent links, each with its own model key.
	if err := pivot.Save(ctx, "12", attach("21")); err != nil {
		t.Fatal(err)
	}
	if err := pivot.Save(ctx, "11", detach); err != nil {
		t.Fatal(err)
	}
	if rows, err := pivot.Children(ctx, "12", ""); err != nil || len(rows) != 1 || rows[0].ID != "21" {
		t.Fatal(rows, err)
	}
	// A stale link must not reveal, update or delete a now-invisible target.
	if err := db.Model(&member{}).Where("id = ?", 21).UpdateColumn("tenant", 8).Error; err != nil {
		t.Fatal(err)
	}
	if rows, err := pivot.Children(ctx, "12", ""); !errors.Is(err, source.ErrNotFound) || len(rows) != 0 {
		t.Fatal("hidden target", rows, err)
	}
	if err := pivot.Save(ctx, "12", detach); !errors.Is(err, source.ErrNotFound) {
		t.Fatal("deleted hidden link", err)
	}
	var link teamLink
	if err := db.Where("team_id = ? AND member_id = ?", 12, 21).Take(&link).Error; err != nil || link.Note != "assigned" {
		t.Fatal(link, err)
	}
	if rows, err := direct.Children(ctx, "11", ""); err != nil || len(rows) != 0 {
		t.Fatal("hidden direct", rows, err)
	}
	if err := direct.Save(ctx, "11", detach); !errors.Is(err, source.ErrNotFound) {
		t.Fatal("detached hidden member", err)
	}
}

func TestCrossPoolChildRollback(t *testing.T) {
	ctx := context.Background()
	owners := tenantModel[team](t, seedPickers(t))
	people := tenantModel[member](t, seedPickers(t))
	store, err := people.Direct("team_id")
	if err != nil {
		t.Fatal(err)
	}
	err = owners.InTx(ctx, func(tx context.Context) error {
		if err := owners.Update(tx, "11", source.Record{"name": "changed"}); err != nil {
			return err
		}
		return store.Save(tx, "11", source.ChildDiff{Rows: []source.ChildWrite{{ID: "21"}}})
	})
	if err == nil {
		t.Fatal("accepted unrelated connection pool")
	}
	if row, err := owners.Find(ctx, "11"); err != nil || row["name"] != "Alpha" {
		t.Fatal(row, err)
	}
	if row, err := people.Find(ctx, "21"); err != nil || row["team_id"] != nil {
		t.Fatal(row, err)
	}
}
