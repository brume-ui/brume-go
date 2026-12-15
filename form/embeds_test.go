package form

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/source"
)

func TestEmbedsSchemaAndValues(t *testing.T) {
	build := func() *Form {
		f := New("x")
		f.Text("title", "Title")
		if got := f.Embeds("meta", "Meta", func(e *Form) {
			e.Text("color", "Color")
			e.Number("x", "X")
		}); got != f {
			t.Error("Embeds does not return the form")
		}
		return f
	}

	t.Run("node", func(t *testing.T) {
		f := New("x")
		f.Embeds("meta", "Meta", func(e *Form) {
			e.Text("color", "Color")
			e.Embeds("style", "Style", func(s *Form) { s.Text("size", "Size") })
		})
		want := `[{"type":"embeds","name":"meta","label":"Meta","children":[` +
			`{"type":"field","field":{"type":"text","name":"color","label":"Color"}},` +
			`{"type":"embeds","name":"style","label":"Style","children":[{"type":"field","field":{"type":"text","name":"size","label":"Size"}}]}]}]`
		if got := nodesJSON(t, f); got != want {
			t.Errorf("nodes\n got %s\nwant %s", got, want)
		}
		var paths []string
		for _, fld := range f.fields {
			paths = append(paths, fld.path())
		}
		if got := strings.Join(paths, " "); got != "meta.color meta.style.size" {
			t.Errorf("paths %s", got)
		}
		if got := strings.Join(f.embeds, " "); got != "meta.style meta" {
			t.Errorf("embeds registered %s, want inner first", got)
		}
	})

	t.Run("values are objects", func(t *testing.T) {
		f := build()
		f.Embeds("extra", "Extra", func(*Form) {})
		f.Embeds("dims", "Dims", func(e *Form) { e.Text("0", "Zero") })
		pg := envelopeJSON(t, f.ForRecord(source.Record{"id": 1, "title": "t", "meta": nil}), Env{Locale: zh, SubmitURL: "/x/1"}, "edit")
		values := pg["values"].(map[string]any)
		want := map[string]any{
			"title": "t",
			"meta":  map[string]any{"color": nil, "x": nil},
			"extra": map[string]any{},
			"dims":  map[string]any{"0": nil},
		}
		if !reflect.DeepEqual(values, want) {
			t.Errorf("values %#v", values)
		}
		b, _ := json.Marshal(pg["values"])
		if !strings.Contains(string(b), `"extra":{}`) || !strings.Contains(string(b), `"dims":{"0":null}`) {
			t.Errorf("values JSON %s", b)
		}
		// A form with an embeds block is long: three fields give md, not sm.
		if pg["size"] != "md" {
			t.Errorf("size %v", pg["size"])
		}
	})

	t.Run("stored JSON column", func(t *testing.T) {
		for _, stored := range []any{`{"color":"teal","x":1}`, []byte(`{"color":"teal","x":1}`), map[string]any{"color": "teal", "x": 1}} {
			pg := envelopeJSON(t, build().ForRecord(source.Record{"id": 1, "meta": stored}), Env{Locale: zh, SubmitURL: "/x/1"}, "edit")
			b, _ := json.Marshal(pg["values"].(map[string]any)["meta"])
			if string(b) != `{"color":"teal","x":1}` {
				t.Errorf("meta from %T: %s", stored, b)
			}
		}
	})

	t.Run("invalid stored JSON", func(t *testing.T) {
		_, err := build().ForRecord(source.Record{"id": 1, "meta": `{"color":SECRET`}).Envelope(Env{Locale: zh, SubmitURL: "/x/1"}, "edit")
		if err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("err %v", err)
		}
	})

	t.Run("inside a repeater row", func(t *testing.T) {
		f := New("x")
		items := f.Repeater("items", "Items", func(r *Form) {
			r.Embeds("meta", "Meta", func(e *Form) { e.Text("color", "Color").Default("teal") })
			r.Embeds("none", "None", func(*Form) {})
		}).Distinct("meta.color")
		if len(f.embeds) != 0 || strings.Join(items.rows.embeds, " ") != "meta none" {
			t.Errorf("registered on page %v, row %v", f.embeds, items.rows.embeds)
		}
		if got := items.rows.fields[0].path(); got != "meta.color" {
			t.Errorf("row field path %s", got)
		}
		if def := fieldJSON(t, items); !strings.Contains(def, `{"type":"embeds","name":"meta","label":"Meta","children":[{"type":"field","field":{"type":"text","name":"color","label":"Color","defaultValue":"teal"}}]}`) {
			t.Errorf("row nodes %s", def)
		}
		f.ForRecord(source.Record{"id": 1, "items": `[{"_brume":{"key":"a"},"meta":{"color":"rose"}}]`})
		pg := envelopeJSON(t, f, Env{Locale: zh, SubmitURL: "/x/1"}, "edit")
		row := pg["values"].(map[string]any)["items"].([]any)[0].(map[string]any)
		if !reflect.DeepEqual(row, map[string]any{"_brume": map[string]any{"key": "a"}, "meta": map[string]any{"color": "rose"}}) {
			t.Errorf("row %#v (an empty embeds is not cast inside rows)", row)
		}
		fields := pg["form"].(map[string]any)["rowFields"].([]any)[0].(map[string]any)["fields"].(map[string]any)
		if _, ok := fields["meta.color"]; !ok || len(fields) != 1 {
			t.Errorf("rowFields %v", fields)
		}
	})

	t.Run("conditions and errors use the dotted path", func(t *testing.T) {
		f := New("x")
		f.Embeds("meta", "Meta", func(e *Form) {
			e.Select("kind", "Kind").Options(Option{Value: "a", Label: "A"}, Option{Value: "b", Label: "B"})
			e.Text("color", "Color").Required().ShowWhen(Eq(Root("meta.kind"), "a"))
		})
		_, verr := validate(t, f, en(), `{"meta":{"kind":"a","color":""}}`)
		wantErrors(t, verr, map[string][]string{"meta.color": {"The Color field is required."}})
		clean, verr := validate(t, f, en(), `{"meta":{"kind":"b","color":""}}`)
		if verr != nil || !reflect.DeepEqual(clean, map[string]any{"meta": map[string]any{"kind": "b"}}) {
			t.Errorf("clean %#v, %v", clean, verr)
		}
	})
}

func TestEmbedsConflicts(t *testing.T) {
	cases := map[string]struct {
		fn   func(f *Form)
		want string
	}{
		"field then embeds": {func(f *Form) {
			f.Text("meta", "")
			f.Embeds("meta", "Meta", nil)
		}, "brume: Conflicting embeds path: meta"},
		"field prefix of embeds": {func(f *Form) {
			f.Text("a", "")
			f.Embeds("a.b", "AB", nil)
		}, "brume: Conflicting embeds path: a.b"},
		"embeds then field": {func(f *Form) {
			f.Embeds("meta", "Meta", nil)
			f.Text("meta", "")
		}, "brume: Conflicting embeds path: meta"},
		"field prefix of a nested embeds": {func(f *Form) {
			f.Embeds("meta.inner", "Inner", nil)
			f.Text("meta", "")
		}, "brume: Conflicting embeds path: meta"},
		"field in a scope's embeds prefix": {func(f *Form) {
			f.Embeds("meta", "Meta", func(e *Form) {
				e.Embeds("style", "Style", nil)
				e.Text("style", "")
			})
		}, "brume: Conflicting embeds path: meta.style"},
		"root field over a child": {func(f *Form) {
			f.Embeds("meta", "Meta", func(e *Form) { e.Text("color", "") })
			f.Text("meta.color", "")
		}, "brume: Duplicate or conflicting form field path: meta.color"},
		"duplicate": {func(f *Form) {
			f.Embeds("meta", "Meta", nil)
			f.Embeds("meta", "Meta", nil)
		}, "brume: Duplicate embeds path: meta"},
		"in a row": {func(f *Form) {
			f.Row(func(r *Form) { r.Embeds("meta", "Meta", nil) })
		}, "brume: Invalid nested form structure in row"},
		"in columns": {func(f *Form) {
			f.Columns(func(c *Columns) {
				c.Column(6, func(c *Form) { c.Row(func(r *Form) { r.Embeds("meta", "Meta", nil) }) })
			})
		}, "brume: Invalid nested form structure in row"},
		"captcha": {func(f *Form) {
			f.Embeds("meta", "Meta", func(e *Form) { e.Captcha("") })
		}, "brume: A captcha belongs to the form page, not to a repeater row, relation picker or embeds."},
		"unsafe name": {func(f *Form) {
			f.Embeds("meta._brume", "Meta", nil)
		}, "brume: Unsafe form path: meta._brume"},
	}
	for name, c := range cases {
		if got := panicText(func() { c.fn(New("x")) }); got != c.want {
			t.Errorf("%s: panic %q, want %q", name, got, c.want)
		}
	}

	t.Run("a root field declared before is no conflict", func(t *testing.T) {
		f := New("x")
		if got := panicText(func() {
			f.Text("meta.x", "")
			f.Embeds("meta", "Meta", func(e *Form) { e.Text("color", "") })
		}); got != "" {
			t.Errorf("panic %s", got)
		}
	})

	t.Run("embeds in a column", func(t *testing.T) {
		f := New("x")
		f.Columns(func(c *Columns) {
			c.Column(6, func(c *Form) { c.Embeds("meta", "Meta", func(e *Form) { e.Text("color", "") }) })
		})
		if f.fields[0].path() != "meta.color" || len(f.embeds) != 1 {
			t.Errorf("fields %v embeds %v", f.fields[0].path(), f.embeds)
		}
	})

	t.Run("a failed when() branch rolls the embeds back", func(t *testing.T) {
		f := New("x")
		kind := f.Select("kind", "").Options(Option{Value: "a", Label: "A"})
		if got := panicText(func() {
			kind.When("a", func(b *Form) {
				b.Embeds("meta", "Meta", func(e *Form) { e.Text("color", "") })
				b.Text("kind", "")
			})
		}); got == "" {
			t.Fatal("no panic")
		}
		if len(f.embeds) != 0 || len(f.fields) != 1 {
			t.Errorf("embeds %v, %d fields", f.embeds, len(f.fields))
		}
		f.Embeds("meta", "Meta", nil)
	})
}

func TestEmbedsFillMerges(t *testing.T) {
	build := func(rec source.Record) *Form {
		f := New("x")
		f.Embeds("meta", "Meta", func(e *Form) {
			e.Text("color", "Color")
			e.Text("note", "Note")
		})
		return f.ForRecord(rec)
	}
	for _, stored := range []any{`{"x":1,"color":"sand"}`, []byte(`{"x":1,"color":"sand"}`)} {
		out, err := build(source.Record{"id": 1, "meta": stored}).Fill(map[string]any{"meta": map[string]any{"color": "rose", "note": "n"}})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(out, source.Record{"meta": `{"x":1,"color":"rose","note":"n"}`}) {
			t.Errorf("from %T: %#v", stored, out)
		}
	}

	t.Run("unchanged writes nothing", func(t *testing.T) {
		for _, stored := range []any{`{"x":1,"color":"sand"}`, `{"color": "sand", "x": 1.0}`, map[string]any{"x": 1, "color": "sand"}} {
			out, err := build(source.Record{"id": 1, "meta": stored}).Fill(map[string]any{"meta": map[string]any{"color": "sand"}})
			if err != nil || len(out) != 0 {
				t.Errorf("from %#v: %#v, %v", stored, out, err)
			}
		}
	})

	t.Run("create and null column", func(t *testing.T) {
		for _, rec := range []source.Record{nil, {"id": 1, "meta": nil}, {"id": 1, "meta": ""}, {"id": 1, "meta": "[]"}} {
			out, err := build(rec).Fill(map[string]any{"meta": map[string]any{"note": "n", "color": "rose"}})
			if err != nil || !reflect.DeepEqual(out, source.Record{"meta": `{"color":"rose","note":"n"}`}) {
				t.Errorf("record %#v: %#v, %v", rec, out, err)
			}
		}
	})

	t.Run("nested embeds and a plain dotted field", func(t *testing.T) {
		f := New("x")
		f.Text("meta.top", "")
		f.Embeds("meta", "Meta", func(e *Form) {
			e.Embeds("style", "Style", func(s *Form) { s.Tags("tags", "Tags") })
		})
		f.ForRecord(source.Record{"id": 1, "meta": `{"style":{"old":true},"z":"/"}`})
		out, err := f.Fill(map[string]any{"meta": map[string]any{"top": "t", "style": map[string]any{"tags": []any{"a"}}}})
		if err != nil {
			t.Fatal(err)
		}
		if want := `{"style":{"old":true,"tags":["a"]},"z":"\/","top":"t"}`; out["meta"] != want {
			t.Errorf("meta %v, want %s", out["meta"], want)
		}
	})

	t.Run("invalid stored JSON", func(t *testing.T) {
		_, err := build(source.Record{"id": 1, "meta": `{"x":SECRET`}).Fill(map[string]any{"meta": map[string]any{"color": "rose"}})
		if err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("err %v", err)
		}
	})
}

// Numbers past 2^53 compare exactly: a change float64 cannot see is written (finding 1).
func TestEmbedsBigNumberChangeWritten(t *testing.T) {
	f := New("x")
	f.Embeds("meta", "Meta", func(e *Form) { e.Text("code", "Code") })
	f.ForRecord(source.Record{"id": 1, "meta": `{"n":9007199254740993,"code":"a"}`})
	f.Text("meta.n", "N")
	out, err := f.Fill(map[string]any{"meta": map[string]any{"n": json.Number("9007199254740992"), "code": "a"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"n":9007199254740992,"code":"a"}`; out["meta"] != want {
		t.Errorf("meta %#v, want %s", out["meta"], want)
	}
	for _, same := range []any{json.Number("9007199254740993"), json.Number("9007199254740993.0")} {
		g := New("x")
		g.Embeds("meta", "Meta", func(e *Form) { e.Text("code", "Code") })
		g.ForRecord(source.Record{"id": 1, "meta": `{"n":9007199254740993,"code":"a"}`})
		g.Text("meta.n", "N")
		if out, err := g.Fill(map[string]any{"meta": map[string]any{"n": same, "code": "a"}}); err != nil || len(out) != 0 {
			t.Errorf("%v: %#v %v", same, out, err)
		}
	}
}
