package form

import (
	"context"
	"encoding/json"
	"maps"
	"testing"

	"github.com/brume-ui/brume-go/source"
)

// savingStore is a ChildStore over fixed children that records each Save.
type savingStore struct {
	children map[string][]source.Child
	saved    []source.ChildDiff
}

func (s *savingStore) Children(_ context.Context, parent, _ string) ([]source.Child, error) {
	var out []source.Child
	for _, c := range s.children[parent] {
		out = append(out, source.Child{ID: c.ID, Values: maps.Clone(c.Values)})
	}
	return out, nil
}

func (s *savingStore) Save(_ context.Context, _ string, diff source.ChildDiff) error {
	s.saved = append(s.saved, diff)
	return nil
}

func (s *savingStore) IdentityColumns() []string { return []string{"id", "order_id"} }

func TestJSONPickerFill(t *testing.T) {
	env := Env{Locale: zh, RecordKey: "5"}
	for name, tc := range map[string]struct {
		build  func(f *Form)
		stored source.Record
		raw    string
		want   source.Record
	}{
		"nested extras with JSON storage": {
			func(f *Form) {
				f.RelationPicker("p", "P", products()).Extra(func(e *Form) {
					e.Repeater("lines", "Lines", func(r *Form) { r.Text("note", "Note") })
					e.RelationPicker("child", "Child", products())
				})
			}, source.Record{}, `{"p":[{"id":"2","lines":[{"_brume":{"key":"one"},"note":"OK"}],"child":[{"id":"3"}]}]}`,
			source.Record{"p": `[{"id":"2","lines":[{"_brume":{"key":"one"},"note":"OK"}],"child":[{"id":"3"}]}]`},
		},
		"nested JSON picker": {
			func(f *Form) {
				f.Repeater("items", "Items", func(r *Form) { r.RelationPicker("p", "Pick", products()) })
			},
			source.Record{}, `{"items":[{"_brume":{"key":"a"},"p":[{"id":"2"}]}]}`,
			source.Record{"items": `[{"_brume":{"key":"a"},"p":[{"id":"2"}]}]`},
		},
		"single selection merged": {
			func(f *Form) {
				f.RelationPicker("owner", "Owner", products()).Multiple(false).Extra(func(e *Form) { e.Text("note", "備註") })
			},
			source.Record{"owner": `{"legacy":true,"id":3,"note":"a"}`},
			`{"owner":{"id":"3","note":"b"}}`,
			source.Record{"owner": `{"id":"3","legacy":true,"note":"b"}`},
		},
		"single selection cleared": {
			func(f *Form) { f.RelationPicker("owner", "Owner", products()).Multiple(false) },
			source.Record{"owner": `{"id":"3"}`},
			`{"owner":null}`,
			source.Record{"owner": nil},
		},
		"unchanged is not written": {
			func(f *Form) { f.RelationPicker("picks", "Picks", products()) },
			source.Record{"picks": `[ {"id": "2"}, {"id": "3"} ]`},
			`{"picks":[{"id":"2"},{"id":"3"}]}`,
			source.Record{},
		},
		"inside an Embeds block": {
			func(f *Form) {
				f.Embeds("meta", "Meta", func(e *Form) { e.RelationPicker("picks", "Picks", products()) })
			},
			source.Record{"meta": `{"color":"red","picks":[{"id":"2","x":1}]}`},
			`{"meta":{"picks":[{"id":"4"},{"id":"2"}]}}`,
			source.Record{"meta": `{"color":"red","picks":[{"id":"4"},{"id":"2","x":1}]}`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			rec := source.Record{"id": int64(5)}
			maps.Copy(rec, tc.stored)
			f := New("訂單").ForRecord(rec)
			tc.build(f)
			clean, verr := validateSave(t, f, env, tc.raw)
			wantErrors(t, verr, nil)
			got, err := f.Fill(clean)
			if err != nil {
				t.Fatal(err)
			}
			if mustJSON(t, got) != mustJSON(t, tc.want) {
				t.Errorf("columns\n got %s\nwant %s", mustJSON(t, got), mustJSON(t, tc.want))
			}
		})
	}
}

// A HasMany row writes its own columns on the child: an Embeds child merged into the child's
// object, a nested JSON repeater merged into the child's stored rows; unchanged columns, and an
// unchanged row's whole diff, are left out.
func TestRelationRowColumns(t *testing.T) {
	store := &savingStore{children: map[string][]source.Child{"5": {
		{ID: "7", Values: source.Record{"id": int64(7), "order_id": int64(5), "sku": "A", "qty": "2",
			"meta": `{"color":"red","size":"S"}`, "subs": `[{"_brume":{"key":"s1"},"note":"n","x":1}]`}},
	}}}
	build := func() *Form {
		f := New("訂單").ForRecord(source.Record{"id": int64(5)})
		f.Repeater("lines", "明細", func(r *Form) {
			r.Text("sku", "貨號")
			r.Number("qty", "數量")
			r.Embeds("meta", "Meta", func(e *Form) { e.Text("color", "Color") })
			r.Repeater("subs", "Subs", func(s *Form) { s.Text("note", "Note") })
		}).HasMany(store)
		return f
	}
	env := Env{Locale: zh, RecordKey: "5"}

	f := build()
	clean, verr := validateSave(t, f, env, `{"lines":[{"_brume":{"key":"record:7","id":"7"},"sku":"A","qty":2,`+
		`"meta":{"color":"blue"},"subs":[{"_brume":{"key":"s1"},"note":"n2"},{"_brume":{"key":"s2"},"note":"m"}]}]}`)
	wantErrors(t, verr, nil)
	if _, err := f.Fill(clean); err != nil {
		t.Fatal(err)
	}
	if err := f.SaveRelations(context.Background(), "5"); err != nil {
		t.Fatal(err)
	}
	want := `{"Removed":null,"Rows":[{"ID":"7","Exists":true,"Values":{"meta":"{\"color\":\"blue\",\"size\":\"S\"}",` +
		`"subs":"[{\"_brume\":{\"key\":\"s1\"},\"note\":\"n2\",\"x\":1},{\"_brume\":{\"key\":\"s2\"},\"note\":\"m\"}]"}}]}`
	if len(store.saved) != 1 || mustJSON(t, store.saved[0]) != want {
		t.Fatalf("saved %s\nwant %s", mustJSON(t, store.saved), want)
	}

	f = build()
	store.saved = nil
	_, verr = validateSave(t, f, env, `{"lines":[{"_brume":{"key":"record:7","id":"7"},"sku":"A","qty":2,`+
		`"meta":{"color":"red"},"subs":[{"_brume":{"key":"s1"},"note":"n"}]}]}`)
	wantErrors(t, verr, nil)
	if err := f.SaveRelations(context.Background(), "5"); err != nil {
		t.Fatal(err)
	}
	if len(store.saved) != 0 {
		t.Errorf("an unchanged row was saved: %s", mustJSON(t, store.saved))
	}
}

func TestSaveRelationsNeedsAPlan(t *testing.T) {
	f := New("訂單")
	f.Repeater("lines", "明細", func(r *Form) { r.Text("sku", "貨號") }).HasMany(&savingStore{})
	if err := f.SaveRelations(context.Background(), "5"); err == nil {
		t.Error("SaveRelations without a ValidateSave run passed")
	}
}

func TestSameStored(t *testing.T) {
	for _, tc := range []struct {
		stored, v any
		same      bool
	}{
		{int64(2), json.Number("2"), true},
		{"2", 2, true},
		{[]byte("2"), int64(2), true},
		{"2.0", "2", false},
		{2.5, "2.50", false},
		{`[ {"a": 1} ]`, `[{"a":1}]`, true},
		{`{"a":1,"b":2}`, `{"b":2,"a":1}`, true},
		{`{"a":1}`, `{"a":2}`, false},
		{nil, nil, true},
		{nil, "", false},
		{"x", "x", true},
		{"x", "y", false},
	} {
		if got := sameStored(tc.stored, tc.v); got != tc.same {
			t.Errorf("sameStored(%#v, %#v) = %v", tc.stored, tc.v, got)
		}
	}
}
