package form

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// lineStore is a HasMany store of order lines.
func lineStore() *fakeChildren {
	return &fakeChildren{identity: []string{"id", "order_id"}}
}

func linesForm(store source.ChildStore, order bool) (*Form, *Field) {
	f := New("訂單")
	lines := f.Repeater("lines", "明細", func(r *Form) {
		r.Text("sku", "貨號").Required()
		r.Number("qty", "數量").Default(1)
	}).HasMany(store)
	if order {
		lines.OrderColumn("position")
	}
	return f, lines
}

func TestRelationRepeaterSchema(t *testing.T) {
	for _, order := range []bool{false, true} {
		f, lines := linesForm(lineStore(), order)
		got := fieldJSON(t, lines)
		contract.Assert(t, json.RawMessage(got), "FieldDef")
		var def map[string]any
		if err := json.Unmarshal([]byte(got), &def); err != nil {
			t.Fatal(err)
		}
		if def["mode"] != "relation" || def["sortable"] != order {
			t.Errorf("order=%v: mode %v sortable %v in %s", order, def["mode"], def["sortable"], got)
		}
		if !strings.HasPrefix(got, `{"type":"repeater","name":"lines","label":"明細","mode":"relation","sortable":`) {
			t.Errorf("key order: %s", got)
		}
		envelopeJSON(t, f, Env{Locale: zh, SubmitURL: "/admin/orders"}, "create")
	}

	t.Run("OrderColumn before HasMany", func(t *testing.T) {
		f := New("x")
		l := f.Repeater("lines", "L", func(r *Form) { r.Text("sku", "S") }).OrderColumn("position").HasMany(lineStore())
		if got := fieldJSON(t, l); !strings.Contains(got, `"mode":"relation","sortable":true`) {
			t.Errorf("%s", got)
		}
	})

	t.Run("json repeaters keep sortable", func(t *testing.T) {
		f := New("x")
		l := f.Repeater("lines", "L", func(r *Form) { r.Text("sku", "S") })
		if got := fieldJSON(t, l); !strings.Contains(got, `"mode":"json","sortable":true`) {
			t.Errorf("%s", got)
		}
	})

	t.Run("table", func(t *testing.T) {
		f := New("x")
		l := f.Repeater("lines", "L", func(r *Form) { r.Text("sku", "S") }).HasMany(lineStore()).Table()
		if got := fieldJSON(t, l); !strings.Contains(got, `"mode":"relation","sortable":false,"layout":"table"`) {
			t.Errorf("%s", got)
		}
	})
}

func TestRelationRepeaterValues(t *testing.T) {
	store := &fakeChildren{rows: []source.Child{
		{ID: "7", Values: source.Record{"id": int64(7), "sku": "A-1", "qty": int64(2), "position": int64(0)}},
		{ID: "9", Values: source.Record{"id": int64(9), "sku": "B-2", "qty": nil, "position": int64(1)}},
	}}
	f, _ := linesForm(store, true)
	f.ForRecord(source.Record{"id": int64(5)})
	env := Env{Locale: zh, SubmitURL: "/admin/orders/5", RecordKey: "5"}
	pg := envelopeJSON(t, f, env, "edit")
	got := pg["values"].(map[string]any)["lines"]
	want := []any{
		map[string]any{"_brume": map[string]any{"key": "record:7", "id": "7"}, "sku": "A-1", "qty": float64(2)},
		map[string]any{"_brume": map[string]any{"key": "record:9", "id": "9"}, "sku": "B-2", "qty": nil},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lines = %#v", got)
	}
	if !reflect.DeepEqual(store.calls, []string{"5|position"}) {
		t.Errorf("store calls = %v", store.calls)
	}
	raw, err := f.Envelope(env, "edit")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(raw["values"].(map[string]any)["lines"])
	if !strings.HasPrefix(string(b), `[{"_brume":{"key":"record:7","id":"7"},"sku":"A-1","qty":2}`) {
		t.Errorf("shape %s", b)
	}
	rf, _ := json.Marshal(pg["form"].(map[string]any)["rowFields"])
	if !strings.Contains(string(rf), `"row":[{"id":"7","key":"record:7","path":"lines"}]`) {
		t.Errorf("rowFields %s", rf)
	}
	if !strings.Contains(string(rf), `record:9`) {
		t.Errorf("rowFields %s", rf)
	}

	t.Run("create is empty and never reads the store", func(t *testing.T) {
		store := &fakeChildren{}
		f, _ := linesForm(store, true)
		pg := envelopeJSON(t, f, Env{Locale: zh, SubmitURL: "/admin/orders"}, "create")
		if v := pg["values"].(map[string]any)["lines"]; !reflect.DeepEqual(v, []any{}) {
			t.Errorf("create lines = %#v", v)
		}
		if len(store.calls) != 0 {
			t.Errorf("store read on create: %v", store.calls)
		}
	})

	t.Run("no rows", func(t *testing.T) {
		f, _ := linesForm(&fakeChildren{}, false)
		f.ForRecord(source.Record{"id": int64(5)})
		pg := envelopeJSON(t, f, env, "edit")
		if v := pg["values"].(map[string]any)["lines"]; !reflect.DeepEqual(v, []any{}) {
			t.Errorf("lines = %#v", v)
		}
	})

	t.Run("store failure is an error", func(t *testing.T) {
		f, _ := linesForm(&fakeChildren{err: errors.New("down")}, false)
		f.ForRecord(source.Record{"id": int64(5)})
		if _, err := f.Envelope(env, "edit"); err == nil {
			t.Error("want an error")
		}
	})
}

func TestRelationRepeaterChecks(t *testing.T) {
	render := func(f *Form) { f.Envelope(Env{Locale: zh, SubmitURL: "/admin/orders"}, "create") }
	has := func(t *testing.T, name string, fn func(), want string) {
		t.Helper()
		if got := panicText(fn); !strings.Contains(got, want) {
			t.Errorf("%s: panic %q, want %q", name, got, want)
		}
	}
	rows := func(r *Form) { r.Text("sku", "S") }

	has(t, "HasMany on a text", func() { New("x").Text("a", "A").HasMany(lineStore()) }, "HasMany does not apply")
	has(t, "nil store", func() { New("x").Repeater("l", "L", rows).HasMany(nil) }, "needs a child store")
	has(t, "twice", func() { New("x").Repeater("l", "L", rows).HasMany(lineStore()).HasMany(lineStore()) }, "takes one HasMany store")
	has(t, "dotted name", func() { New("x").Repeater("a.b", "L", rows).HasMany(lineStore()) }, "Declare nested relations at their own row.")

	has(t, "order column is a row field", func() {
		f := New("x")
		f.Repeater("l", "L", func(r *Form) { r.Number("position", "P") }).HasMany(lineStore()).OrderColumn("position")
		render(f)
	}, "Relation identity and ordering attributes cannot be editable row fields.")
	has(t, "order column set first", func() {
		f := New("x")
		f.Repeater("l", "L", func(r *Form) { r.Number("position", "P") }).OrderColumn("position").HasMany(lineStore())
		render(f)
	}, "Relation identity and ordering attributes cannot be editable row fields.")
	has(t, "identity column is a row field", func() {
		f := New("x")
		f.Repeater("l", "L", func(r *Form) { r.Number("order_id", "P") }).HasMany(lineStore())
		render(f)
	}, "Relation identity and ordering attributes cannot be editable row fields.")
	has(t, "OrderColumn on a json repeater", func() {
		f := New("x")
		f.Repeater("l", "L", rows).OrderColumn("position")
		render(f)
	}, "OrderColumn requires")

	nested := "brume: nested relations are not supported yet"
	has(t, "picker in rows", func() {
		f := New("x")
		f.Repeater("l", "L", func(r *Form) { r.RelationPicker("p", "P", products()) }).HasMany(lineStore())
		render(f)
	}, nested)
	has(t, "relation repeater in rows", func() {
		f := New("x")
		f.Repeater("l", "L", func(r *Form) {
			r.Repeater("m", "M", rows).HasMany(lineStore())
		}).HasMany(lineStore())
		render(f)
	}, nested)
	has(t, "relation repeater in picker extras", func() {
		f := New("x")
		f.RelationPicker("p", "P", products()).Extra(func(e *Form) { e.Repeater("m", "M", rows).HasMany(lineStore()) })
		render(f)
	}, nested)
	has(t, "relation repeater in a json row", func() {
		f := New("x")
		f.Repeater("l", "L", func(r *Form) { r.Repeater("m", "M", rows).HasMany(lineStore()) })
		render(f)
	}, "An Eloquent relation requires a model owner, not a JSON row.")

	for typ, build := range map[string]func(r *Form){
		"upload": func(r *Form) { r.File("file", "F") },
		"remote": func(r *Form) { r.Select("c", "C").Remote(products(), nil) },
	} {
		has(t, typ, func() {
			f := New("x")
			f.Repeater("l", "L", build).HasMany(lineStore())
			f.Envelope(Env{Locale: zh, SubmitURL: "/x", FormID: "x", OptionsURL: "/o"}, "create")
		}, "fields inside relation rows are not supported yet")
	}
	has(t, "editor images", func() {
		f := New("x")
		f.Repeater("l", "L", func(r *Form) { r.RichText("body", "B") }).HasMany(lineStore())
		f.Envelope(Env{Locale: zh, SubmitURL: "/x", FormID: "x"}, "create")
	}, "fields inside relation rows are not supported yet")

	t.Run("allowed", func(t *testing.T) {
		f := New("x")
		f.Table("l", "L", func(r *Form) { r.Text("sku", "S"); r.Number("qty", "Q") }).HasMany(lineStore()).OrderColumn("position")
		f.Repeater("m", "M", func(r *Form) {
			r.Text("a", "A")
			r.Repeater("subs", "S", rows) // a JSON repeater inside relation rows
		}).HasMany(lineStore())
		if got := panicText(func() { render(f) }); got != "" {
			t.Errorf("panic %q", got)
		}
	})
}

const plainPanic = "action and quick-create forms take flat fields only"

// A relation repeater is not a plain field: action forms, quick create and upload extras refuse it.
func TestRelationRepeaterIsNotPlain(t *testing.T) {
	decl := func(f *Form) { f.Repeater("l", "L", func(r *Form) { r.Text("sku", "S") }).HasMany(lineStore()) }
	if got := panicText(func() { f := New("x"); decl(f); f.PlainFields(Env{}) }); !strings.Contains(got, plainPanic) {
		t.Errorf("PlainFields panic %q", got)
	}
	if got := panicText(func() {
		New("x").File("doc", "D").Extra(decl)
	}); !strings.Contains(got, "Upload extras must be flat non-upload fields.") {
		t.Errorf("upload extra panic %q", got)
	}
}

func TestRelationRepeaterNeedsRecordKey(t *testing.T) {
	f, _ := linesForm(lineStore(), false)
	f.ForRecord(source.Record{"id": int64(5)})
	s := f.newSnapshot(f.Record(), Env{})
	s.recordKey = nil
	if _, err := s.relationRows(f.fieldAt("lines")); err == nil {
		t.Error("want an error, not a panic")
	}
}

// A store that answers an empty or repeated child id is a 500, never a rendered "record:" row
// (as plannedChildren and storedSelections refuse it).
func TestRelationRowsRefuseBadStoreIDs(t *testing.T) {
	for name, rows := range map[string][]source.Child{
		"empty":    {{ID: "", Values: source.Record{"sku": "A"}}},
		"repeated": {{ID: "7", Values: source.Record{"sku": "A"}}, {ID: "7", Values: source.Record{"sku": "B"}}},
	} {
		f, _ := linesForm(&fakeChildren{rows: rows}, false)
		f.ForRecord(source.Record{"id": int64(5)})
		_, err := f.Envelope(Env{Locale: zh, SubmitURL: "/admin/orders/5", RecordKey: "5"}, "edit")
		var verr *page.ValidationError
		if err == nil || errors.As(err, &verr) || !strings.Contains(err.Error(), "empty or repeated child id") {
			t.Errorf("%s: err = %v, want a 500", name, err)
		}
	}
}
