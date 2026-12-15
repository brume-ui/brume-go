package brume

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/internal/memsource"
	"github.com/brume-ui/brume-go/source"
)

// recordingChildren is a ChildStore over fixed children by parent. Save records each diff and
// notes "save <name> <parent>" in src's log ("(tx)" inside its transaction); fail makes it fail.
type recordingChildren struct {
	name     string
	src      *memSource
	byParent map[string][]source.Child
	identity []string
	saves    []savedDiff
	fail     error
}

type savedDiff struct {
	parent string
	diff   source.ChildDiff
}

func (s *recordingChildren) Children(_ context.Context, parent, _ string) ([]source.Child, error) {
	var out []source.Child
	for _, c := range s.byParent[parent] {
		out = append(out, source.Child{ID: c.ID, Values: maps.Clone(c.Values)})
	}
	return out, nil
}

func (s *recordingChildren) Save(ctx context.Context, parent string, diff source.ChildDiff) error {
	s.src.note(ctx, "save "+s.name+" "+parent)
	s.saves = append(s.saves, savedDiff{parent, diff})
	return s.fail
}

func (s *recordingChildren) IdentityColumns() []string { return s.identity }

// diffJSON is a recorded diff as JSON (map keys sorted), for comparing.
func diffJSON(t *testing.T, d source.ChildDiff) string {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// pickable is the option source of the relation pickers: products 2, 3 and 4.
func pickable() *source.OptionSource {
	rows := memsource.New(
		source.Record{"id": int64(2), "name": "Bolt"},
		source.Record{"id": int64(3), "name": "Nut"},
		source.Record{"id": int64(4), "name": "Gear"},
	)
	return source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) { return rows, nil }, "name")
}

// relationStores are the stores of relationFields: order 1's lines 7, 8 and 9 (positions 0..2),
// its components 3 (quantity 2) and 2 (quantity 1), and its members 2 and 3.
type relationStores struct{ lines, components, members *recordingChildren }

func newRelationStores(src *memSource) relationStores {
	return relationStores{
		lines: &recordingChildren{name: "lines", src: src, identity: []string{"id", "order_id"}, byParent: map[string][]source.Child{
			"1": {
				{ID: "7", Values: source.Record{"id": int64(7), "order_id": int64(1), "sku": "A", "qty": int64(1), "position": int64(0)}},
				{ID: "8", Values: source.Record{"id": int64(8), "order_id": int64(1), "sku": "B", "qty": int64(2), "position": int64(1)}},
				{ID: "9", Values: source.Record{"id": int64(9), "order_id": int64(1), "sku": "C", "qty": "3", "position": "2"}},
			},
		}},
		components: &recordingChildren{name: "components", src: src, identity: []string{"order_id", "product_id"}, byParent: map[string][]source.Child{
			"1": {
				{ID: "3", Values: source.Record{"order_id": int64(1), "product_id": int64(3), "quantity": int64(2), "note": "x", "position": int64(0)}},
				{ID: "2", Values: source.Record{"order_id": int64(1), "product_id": int64(2), "quantity": int64(1), "position": int64(1)}},
			},
		}},
		members: &recordingChildren{name: "members", src: src, identity: []string{"id", "group_id"}, byParent: map[string][]source.Child{
			"1": {
				{ID: "2", Values: source.Record{"id": int64(2), "group_id": int64(1)}},
				{ID: "3", Values: source.Record{"id": int64(3), "group_id": int64(1)}},
			},
		}},
	}
}

// relationFields declares a HasMany repeater, a Pivot picker and a Direct picker over st.
func relationFields(st relationStores) func(f *form.Form) { return relationFieldsRO(st, false) }

// relationFieldsRO is relationFields, the three containers read-only when readOnly is set.
func relationFieldsRO(st relationStores, readOnly bool) func(f *form.Form) {
	return func(f *form.Form) {
		lines := f.Repeater("lines", "明細", func(r *form.Form) {
			r.Text("sku", "貨號").Required()
			r.Number("qty", "數量")
		}).HasMany(st.lines).OrderColumn("position")
		components := f.RelationPicker("components", "組合內容", pickable()).Pivot(st.components).OrderColumn("position").
			Extra(func(e *form.Form) { e.Number("quantity", "數量").Min(1).Required() })
		members := f.RelationPicker("members", "成員", pickable()).Direct(st.members)
		if readOnly {
			lines.ReadOnly()
			components.ReadOnly()
			members.ReadOnly()
		}
	}
}

// Review Focus 4: creating a parent with children writes them with the new parent's key, in the
// transaction, after the root; a row naming a child on create is refused at its row path.
func TestRelationCreate(t *testing.T) {
	t.Run("children of the new parent", func(t *testing.T) {
		src := newMemSource(source.Record{"customer": "Old"})
		st := newRelationStores(src)
		res := &ordersResource{src: src, hooks: relationFields(st)}
		a := resourceAdmin(t, admin, everything, res)
		src.log = nil
		w := withTokenBody(a, "POST", "/admin/orders", saveBody(map[string]any{
			"customer": "Ann",
			"lines": []any{
				map[string]any{"_brume": map[string]any{"key": "n1"}, "sku": "A", "qty": 2},
				map[string]any{"_brume": map[string]any{"key": "n2"}, "sku": "B", "qty": 1},
			},
			"components": []any{map[string]any{"id": "3", "quantity": 2}, map[string]any{"id": "2", "quantity": 1}},
			"members":    []any{map[string]any{"id": "4"}},
		}), formHdr)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		body := jsonBody(t, w)
		contract.Assert(t, body, "FormSubmitResponse")
		if body["id"] != float64(2) {
			t.Errorf("id %v", body["id"])
		}
		wantLog := []string{"form", "begin", "form", "create(tx)", "save lines 2(tx)", "save components 2(tx)", "save members 2(tx)", "commit"}
		if !reflect.DeepEqual(src.log, wantLog) {
			t.Errorf("log %v\nwant %v", src.log, wantLog)
		}
		for _, tc := range []struct {
			store *recordingChildren
			want  string
		}{
			{st.lines, `{"Removed":null,"Rows":[{"ID":"","Exists":false,"Values":{"position":0,"qty":2,"sku":"A"}},{"ID":"","Exists":false,"Values":{"position":1,"qty":1,"sku":"B"}}]}`},
			{st.components, `{"Removed":null,"Rows":[{"ID":"3","Exists":false,"Values":{"position":0,"quantity":2}},{"ID":"2","Exists":false,"Values":{"position":1,"quantity":1}}]}`},
			{st.members, `{"Removed":null,"Rows":[{"ID":"4","Exists":true,"Values":{}}]}`},
		} {
			if len(tc.store.saves) != 1 || tc.store.saves[0].parent != "2" {
				t.Fatalf("%s saves %+v", tc.store.name, tc.store.saves)
			}
			if got := diffJSON(t, tc.store.saves[0].diff); got != tc.want {
				t.Errorf("%s diff\n got %s\nwant %s", tc.store.name, got, tc.want)
			}
		}
		if src.row(2)["customer"] != "Ann" {
			t.Errorf("row %v", src.row(2))
		}
	})

	t.Run("a row naming a child is refused", func(t *testing.T) {
		src := newMemSource(source.Record{"customer": "Old"})
		st := newRelationStores(src)
		res := &ordersResource{src: src, hooks: relationFields(st)}
		a := resourceAdmin(t, admin, everything, res)
		w := withTokenBody(a, "POST", "/admin/orders", saveBody(map[string]any{
			"customer": "Ann",
			"lines":    []any{map[string]any{"_brume": map[string]any{"key": "record:7", "id": "7"}, "sku": "A"}},
		}), formHdr)
		if w.Code != 422 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		body := jsonBody(t, w)
		contract.Assert(t, body, "ErrorResponse")
		if want := map[string]any{"lines.0": []any{"Invalid relation graph."}}; !reflect.DeepEqual(body["errors"], want) {
			t.Errorf("errors %v", body["errors"])
		}
		if len(st.lines.saves)+len(st.components.saves)+len(st.members.saves) != 0 || src.row(2) != nil {
			t.Errorf("written: %v %v", src.log, src.row(2))
		}
	})
}

// An untouched container (absent, read-only) and a touched one whose diff is empty call no Save.
func TestRelationUntouchedSavesNothing(t *testing.T) {
	same := map[string]any{
		"customer": "Ann",
		"lines": []any{
			map[string]any{"_brume": map[string]any{"key": "record:7", "id": "7"}, "sku": "A", "qty": 1},
			map[string]any{"_brume": map[string]any{"key": "record:8", "id": "8"}, "sku": "B", "qty": 2},
			map[string]any{"_brume": map[string]any{"key": "record:9", "id": "9"}, "sku": "C", "qty": 3},
		},
		"components": []any{map[string]any{"id": "3", "quantity": 2}, map[string]any{"id": "2", "quantity": 1}},
		"members":    []any{map[string]any{"id": "2"}, map[string]any{"id": "3"}},
	}
	for name, tc := range map[string]struct {
		values   map[string]any
		readOnly bool
	}{
		"absent":                {values: map[string]any{"customer": "Ann"}},
		"read-only":             {values: map[string]any{"customer": "Ann", "lines": []any{}, "components": []any{}, "members": []any{}}, readOnly: true},
		"resubmitted unchanged": {values: same},
	} {
		t.Run(name, func(t *testing.T) {
			src := newMemSource(source.Record{"customer": "Ann"})
			st := newRelationStores(src)
			res := &ordersResource{src: src, hooks: relationFieldsRO(st, tc.readOnly)}
			a := resourceAdmin(t, admin, everything, res)
			w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(tc.values), formHdr)
			if w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			contract.Assert(t, jsonBody(t, w), "FormSubmitResponse")
			for _, s := range []*recordingChildren{st.lines, st.components, st.members} {
				if len(s.saves) != 0 {
					t.Errorf("%s saved %+v", s.name, s.saves)
				}
			}
		})
	}
}

// TestRelationDiffs: the exact ChildDiff of each kind for a remove, a reorder, an edit and an
// add; a BelongsTo picker's column and a JSON picker's merged selections through Fill.
func TestRelationDiffs(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann", "owner_id": int64(2),
		"picks": `[{"id":"2","note":"old","legacy":1},{"id":"4","note":"gone"}]`})
	st := newRelationStores(src)
	res := &ordersResource{src: src, hooks: func(f *form.Form) {
		relationFields(st)(f)
		f.RelationPicker("owner", "負責人", pickable()).Multiple(false).BelongsTo("owner_id")
		f.RelationPicker("picks", "精選", pickable()).Extra(func(e *form.Form) { e.Text("note", "備註") })
	}}
	a := resourceAdmin(t, admin, everything, res)
	src.log = nil
	w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{
		"customer": "Ann",
		"lines": []any{
			map[string]any{"_brume": map[string]any{"key": "record:9", "id": "9"}, "sku": "C", "qty": 3},
			map[string]any{"_brume": map[string]any{"key": "record:7", "id": "7"}, "sku": "A2", "qty": 1},
			map[string]any{"_brume": map[string]any{"key": "new"}, "sku": "N", "qty": 5},
		},
		"components": []any{map[string]any{"id": "2", "quantity": 5}, map[string]any{"id": "4", "quantity": 1}},
		"members":    []any{map[string]any{"id": "3"}, map[string]any{"id": "4"}},
		"owner":      map[string]any{"id": "3"},
		"picks":      []any{map[string]any{"id": "3", "note": "n"}, map[string]any{"id": "2", "note": "new"}},
	}), formHdr)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	contract.Assert(t, jsonBody(t, w), "FormSubmitResponse")
	for _, tc := range []struct {
		store *recordingChildren
		want  string
	}{
		{st.lines, `{"Removed":["8"],"Rows":[{"ID":"9","Exists":true,"Values":{"position":0}},{"ID":"7","Exists":true,"Values":{"position":1,"sku":"A2"}},{"ID":"","Exists":false,"Values":{"position":2,"qty":5,"sku":"N"}}]}`},
		{st.components, `{"Removed":["3"],"Rows":[{"ID":"2","Exists":true,"Values":{"position":0,"quantity":5}},{"ID":"4","Exists":false,"Values":{"position":1,"quantity":1}}]}`},
		{st.members, `{"Removed":["2"],"Rows":[{"ID":"3","Exists":true,"Values":{}},{"ID":"4","Exists":true,"Values":{}}]}`},
	} {
		if len(tc.store.saves) != 1 || tc.store.saves[0].parent != "1" {
			t.Fatalf("%s saves %+v", tc.store.name, tc.store.saves)
		}
		if got := diffJSON(t, tc.store.saves[0].diff); got != tc.want {
			t.Errorf("%s diff\n got %s\nwant %s", tc.store.name, got, tc.want)
		}
	}
	wantLog := []string{"find 1", "form", "begin", "find 1(tx)", "form", "update 1(tx)", "save lines 1(tx)", "save components 1(tx)", "save members 1(tx)", "commit"}
	if !reflect.DeepEqual(src.log, wantLog) {
		t.Errorf("log %v\nwant %v", src.log, wantLog)
	}
	row := src.row(1)
	if row["owner_id"] != "3" {
		t.Errorf("owner_id %#v", row["owner_id"])
	}
	if want := `[{"id":"3","note":"n"},{"id":"2","note":"new","legacy":1}]`; row["picks"] != want {
		t.Errorf("picks\n got %v\nwant %s", row["picks"], want)
	}
	for _, col := range []string{"lines", "components", "members", "owner"} {
		if _, ok := row[col]; ok {
			t.Errorf("a relation container wrote the column %s: %v", col, row[col])
		}
	}

	t.Run("a cleared BelongsTo writes null", func(t *testing.T) {
		w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "Ann", "owner": nil}), formHdr)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		contract.Assert(t, jsonBody(t, w), "FormSubmitResponse")
		if v, ok := src.row(1)["owner_id"]; !ok || v != nil {
			t.Errorf("owner_id %#v %v", v, ok)
		}
	})
}

// A store's failure is a 500 and rolls the root write back.
func TestRelationSaveFailureRollsBack(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"})
	st := newRelationStores(src)
	st.components.fail = errors.New("components: disk full")
	res := &ordersResource{src: src, hooks: relationFields(st)}
	a := resourceAdmin(t, admin, everything, res)
	src.log = nil
	w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{
		"customer":   "Bob",
		"lines":      []any{},
		"components": []any{},
	}), formHdr)
	if w.Code != 500 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "disk full") {
		t.Errorf("the store's error is echoed: %s", w.Body)
	}
	if src.row(1)["customer"] != "Ann" || !slices.Contains(src.log, "rollback") {
		t.Errorf("row %v log %v", src.row(1), src.log)
	}
	if len(st.lines.saves) != 1 || len(st.components.saves) != 1 {
		t.Errorf("saves: lines %d components %d", len(st.lines.saves), len(st.components.saves))
	}
}

// linesOnly is a Resource whose form holds only a HasMany repeater: a save changing only its
// rows has no root column to update.
type linesOnly struct {
	src   *memSource
	lines *recordingChildren
}

func (o *linesOnly) Source(*http.Request) source.DataSource { return o.src }
func (o *linesOnly) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("customer", "客戶")
	return nil
}
func (o *linesOnly) Form(_ *http.Request, f *form.Form) error {
	f.Repeater("lines", "明細", func(r *form.Form) { r.Text("sku", "貨號").Required() }).HasMany(o.lines)
	return nil
}

// A save changing only relations still saves them, with no root Update.
func TestRelationOnlySave(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"})
	st := newRelationStores(src)
	a := resourceAdmin(t, admin, everything, &linesOnly{src: src, lines: st.lines})
	src.log = nil
	w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{
		"lines": []any{map[string]any{"_brume": map[string]any{"key": "record:7", "id": "7"}, "sku": "A1"}},
	}), formHdr)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	contract.Assert(t, jsonBody(t, w), "FormSubmitResponse")
	wantLog := []string{"find 1", "begin", "find 1(tx)", "save lines 1(tx)", "commit"}
	if !reflect.DeepEqual(src.log, wantLog) {
		t.Errorf("log %v\nwant %v", src.log, wantLog)
	}
	want := `{"Removed":["8","9"],"Rows":[{"ID":"7","Exists":true,"Values":{"sku":"A1"}}]}`
	if len(st.lines.saves) != 1 || diffJSON(t, st.lines.saves[0].diff) != want {
		t.Errorf("saves %+v", st.lines.saves)
	}
}
