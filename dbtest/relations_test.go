package dbtest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// relationResource is a Resource over the items table: a required name, then the relation
// containers fields declares.
type relationResource struct {
	src    *sqlsource.Source
	fields func(f *form.Form)
}

func (r *relationResource) Source(*http.Request) source.DataSource { return r.src }

func (r *relationResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("name", "Name")
	return nil
}

func (r *relationResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("name", "Name").Required().MaxLength(50)
	r.fields(f)
	return nil
}

// recordingStore records each diff a sqlsource store saves; with fail set, it fails after the
// store has written.
type recordingStore struct {
	inner *sqlsource.Children
	diffs []source.ChildDiff
	fail  bool
}

func (s *recordingStore) Children(ctx context.Context, parent, order string) ([]source.Child, error) {
	return s.inner.Children(ctx, parent, order)
}

func (s *recordingStore) Save(ctx context.Context, parent string, diff source.ChildDiff) error {
	s.diffs = append(s.diffs, diff)
	if err := s.inner.Save(ctx, parent, diff); err != nil {
		return err
	}
	if s.fail {
		return errors.New("recordingStore: failing after the write")
	}
	return nil
}

func (s *recordingStore) IdentityColumns() []string { return s.inner.IdentityColumns() }

func diffText(t *testing.T, d source.ChildDiff) string {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// otherItems is an option source over the items table without the edited record (a bundle
// cannot pick itself).
func otherItems(db *sql.DB, d sqlsource.Dialect) *source.OptionSource {
	return source.Options(func(_ context.Context, oc source.OptionContext) (source.DataSource, error) {
		if oc.Record == nil {
			return sqlsource.New(db, d, "items"), nil
		}
		id := oc.Record["id"]
		return sqlsource.New(db, d, "items", sqlsource.Scope(func(s *sqlsource.Select) { s.Where("id <> ?", id) })), nil
	}, "name")
}

func componentsPicker(f *form.Form, db *sql.DB, d sqlsource.Dialect, store source.ChildStore) {
	f.RelationPicker("components", "組合內容", otherItems(db, d)).Pivot(store).OrderColumn("position").
		Extra(func(e *form.Form) { e.Number("quantity", "數量").Min(1).Required() })
}

func linesRepeater(f *form.Form, store source.ChildStore) {
	f.Repeater("lines", "明細", func(r *form.Form) {
		r.Text("name", "名稱").Required()
		r.Number("qty", "數量")
	}).HasMany(store)
}

// pivotRows is bundle's link rows as "component:quantity:note:position", by position.
func pivotRows(t *testing.T, db *sql.DB, d sqlsource.Dialect, bundle int) []string {
	t.Helper()
	q := "SELECT component_id, quantity, COALESCE(note, ''), position FROM product_components WHERE bundle_id = ? ORDER BY position, component_id"
	if d == sqlsource.Postgres {
		q = strings.Replace(q, "?", "$1", 1)
	}
	rows, err := db.Query(q, bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var c, qty, pos int
		var note string
		if err := rows.Scan(&c, &qty, &note, &pos); err != nil {
			t.Fatal(err)
		}
		out = append(out, strings.Join([]string{text(c), text(qty), note, text(pos)}, ":"))
	}
	return out
}

// lineRows is order's lines as "id:name", by id.
func lineRows(t *testing.T, db *sql.DB, d sqlsource.Dialect, order int) []string {
	t.Helper()
	q := "SELECT id, COALESCE(name, '') FROM order_lines WHERE order_id = ? ORDER BY id"
	if d == sqlsource.Postgres {
		q = strings.Replace(q, "?", "$1", 1)
	}
	rows, err := db.Query(q, order)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id int
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			t.Fatal(err)
		}
		out = append(out, text(id)+":"+name)
	}
	return out
}

func seedItems(t *testing.T, db *sql.DB, d sqlsource.Dialect, names ...string) {
	t.Helper()
	for _, n := range names {
		exec(t, db, d, "INSERT INTO items (name) VALUES (?)", n)
	}
}

func relationBody(values map[string]any) string {
	b, _ := json.Marshal(map[string]any{"values": values, "after": "list"})
	return string(b)
}

// Review Focus 5: selections [B(qty 2), A(qty 1)] stored at positions 0 and 1, resubmitted
// [A(qty 5), B] write positions 0 and 1 and only the changed columns; the undeclared note stays.
func TestPivotReorderKeepsExtras(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		childTables(t, db, d)
		seedItems(t, db, d, "Bundle", "A", "B")
		exec(t, db, d, "INSERT INTO product_components (bundle_id, component_id, quantity, note, position) VALUES (1, 3, 2, 'nb', 0), (1, 2, 1, 'na', 1)")
		store := &recordingStore{inner: sqlsource.Pivot(db, d, "product_components", "bundle_id", "component_id")}
		c := newResourceClient(t, &relationResource{src: sqlsource.New(db, d, "items"), fields: func(f *form.Form) {
			componentsPicker(f, db, d, store)
		}})
		w := c.send("PUT", "/admin/items/1", relationBody(map[string]any{
			"name":       "Bundle",
			"components": []any{map[string]any{"id": "2", "quantity": 5}, map[string]any{"id": "3", "quantity": 2}},
		}))
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		contract.Assert(t, decodeNumbers(t, w.Body.Bytes()), "FormSubmitResponse")
		want := `{"Removed":null,"Rows":[{"ID":"2","Exists":true,"Values":{"position":0,"quantity":5}},{"ID":"3","Exists":true,"Values":{"position":1}}]}`
		if len(store.diffs) != 1 || diffText(t, store.diffs[0]) != want {
			t.Errorf("diffs %+v\nwant %s", store.diffs, want)
		}
		if got := pivotRows(t, db, d, 1); !reflect.DeepEqual(got, []string{"2:5:na:0", "3:2:nb:1"}) {
			t.Errorf("stored %v", got)
		}
	})
}

// Review Focus 1: a foreign, deleted or non-canonical _brume.id, and a new selection outside the
// option source, are refused (Invalid relation graph.); nothing is written and the other parent's row is unchanged.
func TestRelationSaveRefusesForeignRows(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		childTables(t, db, d)
		seedItems(t, db, d, "Bundle", "Other", "C")
		exec(t, db, d, "INSERT INTO order_lines (order_id, name) VALUES (1, 'mine'), (2, 'theirs')")
		exec(t, db, d, "INSERT INTO product_components (bundle_id, component_id, quantity, position) VALUES (2, 3, 4, 0)")
		lines := &recordingStore{inner: sqlsource.HasMany(db, d, "order_lines", "order_id")}
		components := &recordingStore{inner: sqlsource.Pivot(db, d, "product_components", "bundle_id", "component_id")}
		c := newResourceClient(t, &relationResource{src: sqlsource.New(db, d, "items"), fields: func(f *form.Form) {
			linesRepeater(f, lines)
			componentsPicker(f, db, d, components)
		}})
		graph := []any{"Invalid relation graph."}
		for name, tc := range map[string]struct {
			values map[string]any
			errors map[string]any
		}{
			"another parent's child": {map[string]any{"lines": []any{
				map[string]any{"_brume": map[string]any{"key": "record:2", "id": "2"}, "name": "hacked"},
			}}, map[string]any{"lines.0": graph}},
			"a deleted child": {map[string]any{"lines": []any{
				map[string]any{"_brume": map[string]any{"key": "record:1", "id": "1"}, "name": "ok"},
				map[string]any{"_brume": map[string]any{"key": "record:99", "id": "99"}, "name": "gone"},
			}}, map[string]any{"lines.1": graph}},
			"a non-canonical id": {map[string]any{"lines": []any{
				map[string]any{"_brume": map[string]any{"key": "record:1", "id": "01"}, "name": "padded"},
			}}, map[string]any{"lines.0": graph}},
			// A new selection outside the source: RelationPlanner::owner's refusal (ruling T7-a).
			"the bundle picking itself": {map[string]any{"components": []any{
				map[string]any{"id": "1", "quantity": 1},
			}}, map[string]any{"components": graph}},
		} {
			t.Run(name, func(t *testing.T) {
				values := map[string]any{"name": "Renamed"}
				for k, v := range tc.values {
					values[k] = v
				}
				w := c.send("PUT", "/admin/items/1", relationBody(values))
				if w.Code != 422 {
					t.Fatalf("%d %s", w.Code, w.Body)
				}
				body := decodeNumbers(t, w.Body.Bytes())
				contract.Assert(t, body, "ErrorResponse")
				if got := body.(map[string]any)["errors"]; !reflect.DeepEqual(got, tc.errors) {
					t.Errorf("errors %v", got)
				}
				if name, _, _, _, _ := itemRow(t, db, d, 1); name != "Bundle" {
					t.Errorf("root renamed to %q", name)
				}
				if got := lineRows(t, db, d, 1); !reflect.DeepEqual(got, []string{"1:mine"}) {
					t.Errorf("parent 1 lines %v", got)
				}
				if got := lineRows(t, db, d, 2); !reflect.DeepEqual(got, []string{"2:theirs"}) {
					t.Errorf("parent 2 lines %v", got)
				}
				if got := pivotRows(t, db, d, 1); len(got) != 0 {
					t.Errorf("parent 1 components %v", got)
				}
				if got := pivotRows(t, db, d, 2); !reflect.DeepEqual(got, []string{"3:4::0"}) {
					t.Errorf("parent 2 components %v", got)
				}
				if len(lines.diffs)+len(components.diffs) != 0 {
					t.Errorf("saved %+v %+v", lines.diffs, components.diffs)
				}
			})
		}
	})
}

// Review Focus 3: a later store failing after the root update and an earlier store's writes rolls
// all of them back.
func TestRelationSaveIsAtomic(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		childTables(t, db, d)
		seedItems(t, db, d, "Bundle", "A")
		exec(t, db, d, "INSERT INTO order_lines (order_id, name) VALUES (1, 'kept')")
		lines := &recordingStore{inner: sqlsource.HasMany(db, d, "order_lines", "order_id")}
		components := &recordingStore{inner: sqlsource.Pivot(db, d, "product_components", "bundle_id", "component_id"), fail: true}
		c := newResourceClient(t, &relationResource{src: sqlsource.New(db, d, "items"), fields: func(f *form.Form) {
			linesRepeater(f, lines)
			componentsPicker(f, db, d, components)
		}})
		w := c.send("PUT", "/admin/items/1", relationBody(map[string]any{
			"name": "Changed",
			"lines": []any{
				map[string]any{"_brume": map[string]any{"key": "record:1", "id": "1"}, "name": "edited"},
				map[string]any{"_brume": map[string]any{"key": "n"}, "name": "added"},
			},
			"components": []any{map[string]any{"id": "2", "quantity": 3}},
		}))
		if w.Code != 500 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if len(lines.diffs) != 1 || len(components.diffs) != 1 {
			t.Fatalf("saves: lines %d, components %d", len(lines.diffs), len(components.diffs))
		}
		if name, _, _, _, _ := itemRow(t, db, d, 1); name != "Bundle" {
			t.Errorf("root %q", name)
		}
		if got := lineRows(t, db, d, 1); !reflect.DeepEqual(got, []string{"1:kept"}) {
			t.Errorf("lines %v", got)
		}
		if got := pivotRows(t, db, d, 1); len(got) != 0 {
			t.Errorf("components %v", got)
		}
	})
}

// Digest B§7 item 6: a Direct picker moves the selected rows to the parent, wherever they
// belonged, and sets a deselected row's foreign key to NULL.
func TestDirectPickerMovesRows(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		childTables(t, db, d)
		seedItems(t, db, d, "G1", "G2")
		for _, r := range [][]any{{"a", 1}, {"b", 1}, {"c", 2}, {"d", nil}} {
			exec(t, db, d, "INSERT INTO linked_products (name, group_id) VALUES (?, ?)", r...)
		}
		store := &recordingStore{inner: sqlsource.Direct(db, d, "linked_products", "group_id")}
		products := sqlsource.New(db, d, "linked_products")
		c := newResourceClient(t, &relationResource{src: sqlsource.New(db, d, "items"), fields: func(f *form.Form) {
			f.RelationPicker("members", "成員", source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) {
				return products, nil
			}, "name")).Direct(store)
		}})
		w := c.send("PUT", "/admin/items/1", relationBody(map[string]any{
			"name":    "G1",
			"members": []any{map[string]any{"id": "1"}, map[string]any{"id": "3"}, map[string]any{"id": "4"}},
		}))
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		contract.Assert(t, decodeNumbers(t, w.Body.Bytes()), "FormSubmitResponse")
		want := `{"Removed":["2"],"Rows":[{"ID":"1","Exists":true,"Values":{}},{"ID":"3","Exists":true,"Values":{}},{"ID":"4","Exists":true,"Values":{}}]}`
		if len(store.diffs) != 1 || diffText(t, store.diffs[0]) != want {
			t.Errorf("diffs %+v\nwant %s", store.diffs, want)
		}
		if got := childIDs(t, store, "1", ""); !reflect.DeepEqual(got, []string{"1", "3", "4"}) {
			t.Errorf("group 1: %v", got)
		}
		if got := childIDs(t, store, "2", ""); len(got) != 0 {
			t.Errorf("group 2 kept %v", got)
		}
		var group sql.NullInt64
		if err := db.QueryRow("SELECT group_id FROM linked_products WHERE id = 2").Scan(&group); err != nil || group.Valid {
			t.Errorf("deselected row: %v %v", group, err)
		}
	})
}

// A BelongsTo picker writes the selected id (a string) to the record's integer column, and NULL
// when cleared, on every database.
func TestBelongsToPickerColumn(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		exec(t, db, d, "ALTER TABLE items ADD COLUMN owner_id BIGINT NULL")
		seedItems(t, db, d, "Owned", "Owner")
		c := newResourceClient(t, &relationResource{src: sqlsource.New(db, d, "items"), fields: func(f *form.Form) {
			f.RelationPicker("owner", "負責人", otherItems(db, d)).Multiple(false).BelongsTo("owner_id")
		}})
		owner := func() sql.NullInt64 {
			var v sql.NullInt64
			if err := db.QueryRow("SELECT owner_id FROM items WHERE id = 1").Scan(&v); err != nil {
				t.Fatal(err)
			}
			return v
		}
		for _, tc := range []struct {
			value any
			want  sql.NullInt64
		}{
			{map[string]any{"id": "2"}, sql.NullInt64{Int64: 2, Valid: true}},
			{nil, sql.NullInt64{}},
		} {
			w := c.send("PUT", "/admin/items/1", relationBody(map[string]any{"name": "Owned", "owner": tc.value}))
			if w.Code != 200 {
				t.Fatalf("%v: %d %s", tc.value, w.Code, w.Body)
			}
			contract.Assert(t, decodeNumbers(t, w.Body.Bytes()), "FormSubmitResponse")
			if got := owner(); got != tc.want {
				t.Errorf("%v: owner_id %v", tc.value, got)
			}
		}
	})
}
