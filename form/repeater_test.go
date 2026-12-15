package form

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// panicText is fn's panic value as a string, "" when it does not panic.
func panicText(fn func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprint(r)
		}
	}()
	fn()
	return ""
}

// envelopeJSON is f's envelope as parsed JSON, checked against the contract.
func envelopeJSON(t *testing.T, f *Form, env Env, mode string) map[string]any {
	t.Helper()
	pg, err := f.Envelope(env, mode)
	if err != nil {
		t.Fatal(err)
	}
	contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": pg}, "PageEnvelope")
	b, err := json.Marshal(pg)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRepeaterSchema(t *testing.T) {
	f := New("訂單")
	lines := f.Table("lines", "Lines", func(r *Form) { r.Text("sku", "Sku").Required() }).Min(1)
	want := `{"type":"repeater","name":"lines","label":"Lines","mode":"json","sortable":true,"layout":"table","min":1,` +
		`"nodes":[{"type":"field","field":{"rules":[{"rule":"required","message":"Sku 為必填。"}],"type":"text","name":"sku","label":"Sku","required":true}}]}`
	if got := fieldJSON(t, lines); got != want {
		t.Errorf("table schema\n got %s\nwant %s", got, want)
	}
	contract.Assert(t, json.RawMessage(fieldJSON(t, lines)), "FieldDef")

	t.Run("row defaults last, never on the repeater", func(t *testing.T) {
		f := New("x")
		items := f.Repeater("items", "Items", func(r *Form) {
			r.Text("q", "Q").Default("x").Help("h")
			r.KeyValue("kv", "KV")
			r.Repeater("subs", "Subs", func(r *Form) { r.Text("s", "S").Default("d") })
		}).Default([]any{"ignored"}).Required().Max(3).Distinct("q").ShowWhen(Eq(Root("kind"), "a")).ReadOnly()
		got := fieldJSON(t, items)
		want := // Read-only: no rules (ClientRules::for).
			`{"type":"repeater","name":"items","label":"Items","mode":"json","sortable":true,` +
				`"required":true,"max":3,"distinct":["q"],"showWhen":{"op":"eq","field":{"scope":"root","path":"kind"},"value":"a"},"readOnly":true,"nodes":[` +
				`{"type":"field","field":{"type":"text","name":"q","label":"Q","help":"h","defaultValue":"x"}},` +
				`{"type":"field","field":{"type":"keyValue","name":"kv","label":"KV","defaultValue":[]}},` +
				`{"type":"field","field":{"type":"repeater","name":"subs","label":"Subs","mode":"json","sortable":true,"nodes":[` +
				`{"type":"field","field":{"type":"text","name":"s","label":"S","defaultValue":"d"}}]}}]}`
		if got != want {
			t.Errorf("schema\n got %s\nwant %s", got, want)
		}
		contract.Assert(t, json.RawMessage(got), "FieldDef")
	})

	t.Run("password row field has no defaultValue", func(t *testing.T) {
		f := New("x")
		items := f.Repeater("items", "Items", func(r *Form) {
			r.Password("pw", "PW").Hash(func(s string) (string, error) { return s, nil })
		})
		want := `{"type":"repeater","name":"items","label":"Items","mode":"json","sortable":true,"nodes":[{"type":"field","field":{"type":"password","name":"pw","label":"PW"}}]}`
		if got := fieldJSON(t, items); got != want {
			t.Errorf("schema\n got %s\nwant %s", got, want)
		}
		f.ForRecord(source.Record{"id": 1, "items": `[{"_brume":{"key":"a"},"pw":"hash"}]`})
		pg := envelopeJSON(t, f, Env{Locale: zh, SubmitURL: "/x/1"}, "edit")
		if row := pg["values"].(map[string]any)["items"].([]any)[0].(map[string]any); row["pw"] != "" {
			t.Errorf("row %v", row)
		}
	})

	t.Run("layout nodes in a stacked row", func(t *testing.T) {
		f := New("x")
		items := f.Array("items", "Items", func(r *Form) {
			r.Section("S", func(s *Form) { s.Text("a", "A").Default("1") })
			r.Columns(func(c *Columns) { c.Column(6, func(c *Form) { c.Text("b", "B").Default("2") }) })
		})
		got := fieldJSON(t, items)
		for _, frag := range []string{`"name":"a","label":"A","defaultValue":"1"`, `"name":"b","label":"B","defaultValue":"2"`} {
			if !strings.Contains(got, frag) {
				t.Errorf("missing %s in %s", frag, got)
			}
		}
	})

	t.Run("envelope", func(t *testing.T) {
		f := New("訂單")
		f.Table("lines", "Lines", func(r *Form) { r.Text("sku", "Sku").Required() }).Min(1)
		pg := envelopeJSON(t, f, Env{Locale: zh, SubmitURL: "/admin/orders"}, "create")
		if v := pg["values"].(map[string]any)["lines"]; fmt.Sprint(v) != "[]" {
			t.Errorf("create value = %#v, want []", v)
		}
		if _, ok := pg["form"].(map[string]any)["rowFields"]; ok {
			t.Error("rowFields without rows")
		}
	})

	t.Run("rules", func(t *testing.T) {
		f := New("x")
		items := f.Repeater("items", "Items", func(r *Form) { r.Text("a", "") }).Max(2).Min(1).Required()
		var names []string
		for _, r := range items.impliedRules() {
			names = append(names, r.name+":"+strings.Join(r.params, ","))
		}
		// Laravel: the parent's rules (required, then min, then max), then array and list.
		if got := strings.Join(names, " "); got != "required: min:1 max:2 array: list:" {
			t.Errorf("rules = %s", got)
		}
	})
}

func TestRepeaterDeclarationChecks(t *testing.T) {
	env := Env{Locale: zh, SubmitURL: "/x"}
	render := func(build func(f *Form)) func() {
		return func() {
			f := New("x")
			build(f)
			_, _ = f.Envelope(env, "create")
		}
	}
	plainOnly := "brume: A table repeater accepts only plain fields as columns."
	cases := []struct {
		name string
		fn   func()
		want string
	}{
		{"label", func() { New("x").Repeater("items", "", func(r *Form) {}) }, "brume: a repeater field needs a label (items)"},
		{"image column", func() { New("x").Table("t", "T", func(r *Form) { r.Image("photo", "") }) }, plainOnly},
		{"section in table", func() {
			New("x").Table("t", "T", func(r *Form) { r.Section("S", func(s *Form) { s.Text("a", "") }) })
		}, plainOnly},
		{"nested repeater column", func() {
			New("x").Table("t", "T", func(r *Form) { r.Repeater("n", "N", func(r *Form) {}) })
		}, plainOnly},
		{"listbox column", func() { New("x").Table("t", "T", func(r *Form) { r.Listbox("l", "") }) }, plainOnly},
		{"table() after", func() {
			New("x").Repeater("t", "T", func(r *Form) { r.KeyValue("kv", "") }).Table()
		}, plainOnly},
		{"min > max", render(func(f *Form) { f.Repeater("t", "T", func(r *Form) { r.Text("a", "") }).Min(3).Max(2) }), "brume: Repeater minimum exceeds maximum."},
		{"negative min", func() { New("x").Repeater("t", "T", func(r *Form) {}).Min(-1) }, "brume: Minimum must be nonnegative."},
		{"negative max", func() { New("x").Repeater("t", "T", func(r *Form) {}).Max(-1) }, "brume: Maximum must be nonnegative."},
		{"unknown distinct", render(func(f *Form) { f.Repeater("t", "T", func(r *Form) { r.Text("a", "") }).Distinct("x") }), "brume: Unknown distinct declaration: x"},
		{"unsafe distinct", func() { New("x").Repeater("t", "T", func(r *Form) {}).Distinct("_brume") }, "brume: Unsafe form path: _brume"},
		{"_brume field", func() { New("x").Repeater("t", "T", func(r *Form) { r.Text("_brume", "") }) }, "brume: Unsafe form path: _brume"},
		{"captcha in row", func() { New("x").Repeater("t", "T", func(r *Form) { r.Captcha("") }) }, "brume: A captcha belongs to the form page, not to a repeater row, relation picker or embeds."},
		{"captcha in nested row section", func() {
			New("x").Repeater("t", "T", func(r *Form) { r.Section("S", func(s *Form) { s.Captcha("") }) })
		}, "brume: A captcha belongs to the form page, not to a repeater row, relation picker or embeds."},
		{"table on a text", func() { New("x").Text("a", "").Table() }, "brume: Table does not apply to a text field (a)"},
		{"fractional min", func() { New("x").Repeater("t", "T", func(r *Form) {}).Min(1.5) }, "brume: A repeater's row count must be a whole number."},
		{"huge max", func() { New("x").Repeater("t", "T", func(r *Form) {}).Max(1e12) }, "brume: A repeater's row count must be at most 2147483647."},
	}
	for _, c := range cases {
		if got := panicText(c.fn); got != c.want {
			t.Errorf("%s: panic %q, want %q", c.name, got, c.want)
		}
	}

	t.Run("reserved row field", func(t *testing.T) {
		// Field paths refuse _brume already; the row form's own guard is reached only by a field
		// that bypasses them.
		row := New("")
		row.fields = append(row.fields, &Field{typ: "text", name: "_brume.key", schema: newObj()})
		if got := panicText(row.assertReservedFields); got != "brume: Reserved row field: _brume.key" {
			t.Errorf("panic %q", got)
		}
	})

	t.Run("when groups are dropped in a table", func(t *testing.T) {
		f := New("x")
		tbl := f.Table("t", "T", func(r *Form) {
			r.Select("fit", "Fit").Options(Option{Value: "a", Label: "A"}, Option{Value: "b", Label: "B"}).When("b", func(r *Form) { r.Text("ease", "Ease") })
		})
		got := fieldJSON(t, tbl)
		if strings.Contains(got, `"type":"group"`) {
			t.Errorf("group kept: %s", got)
		}
		if !strings.Contains(got, `"name":"ease","label":"Ease","showWhen":{"op":"eq","field":{"scope":"row","path":"fit"},"value":"b"}`) {
			t.Errorf("ease column: %s", got)
		}
	})

	t.Run("plain forms refuse a repeater", func(t *testing.T) {
		f := New("x")
		f.Repeater("t", "T", func(r *Form) {})
		if got := panicText(func() { f.PlainFields(env) }); !strings.HasPrefix(got, "brume: action and quick-create forms take flat fields only") {
			t.Errorf("panic %q", got)
		}
		if got := panicText(func() {
			New("x").Image("i", "").Extra(func(e *Form) { e.Repeater("t", "T", func(r *Form) {}) })
		}); got != "brume: Upload extras must be flat non-upload fields." {
			t.Errorf("extra panic %q", got)
		}
	})
}

var legacyKey = regexp.MustCompile(`^legacy:[0-9a-f]{64}$`)

func TestRepeaterValuesAndRowFields(t *testing.T) {
	build := func() *Form {
		f := New("訂單")
		f.Repeater("lines", "Lines", func(r *Form) {
			r.Text("sku", "Sku").Required()
			r.Number("qty", "Qty").Default(1)
		})
		return f
	}
	env := Env{Locale: zh, SubmitURL: "/admin/orders/7", RecordKey: "7"}
	rec := source.Record{"id": 7, "lines": `[{"_brume":{"key":"k1"},"sku":"A","extra":"kept"},{"sku":"B","qty":"3"}]`}

	var keys []string
	for range 2 {
		pg := envelopeJSON(t, build().ForRecord(rec), env, "edit")
		lines := pg["values"].(map[string]any)["lines"].([]any)
		if len(lines) != 2 {
			t.Fatalf("lines = %v", lines)
		}
		first, second := lines[0].(map[string]any), lines[1].(map[string]any)
		if fmt.Sprint(first) != "map[_brume:map[key:k1] qty:1 sku:A]" {
			t.Errorf("row 1 = %v", first)
		}
		key := second["_brume"].(map[string]any)["key"].(string)
		if !legacyKey.MatchString(key) || second["sku"] != "B" || second["qty"] != float64(3) {
			t.Errorf("row 2 = %v", second)
		}
		keys = append(keys, key)

		rowFields := rowFieldsJSON(t, build().ForRecord(rec), env)
		want := `[{"row":[{"path":"lines","key":"k1"}],"fields":{"sku":{"readOnly":false,"rules":[{"rule":"required","message":"Sku 為必填。"}]},"qty":{"readOnly":false,"rules":[{"rule":"integer","message":"Qty 必須是整數。"}]}}},` +
			`{"row":[{"path":"lines","key":"` + key + `"}],"fields":{"sku":{"readOnly":false,"rules":[{"rule":"required","message":"Sku 為必填。"}]},"qty":{"readOnly":false,"rules":[{"rule":"integer","message":"Qty 必須是整數。"}]}}}]`
		if rowFields != want {
			t.Errorf("rowFields\n got %s\nwant %s", rowFields, want)
		}
	}
	if keys[0] != keys[1] {
		t.Errorf("legacy key not stable: %v", keys)
	}

	t.Run("_brume first", func(t *testing.T) {
		pg, err := build().ForRecord(rec).Envelope(env, "edit")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(pg["values"])
		if !strings.HasPrefix(string(b), `{"lines":[{"_brume":{"key":"k1"},"sku":"A","qty":1}`) {
			t.Errorf("values %s", b)
		}
	})

	t.Run("legacy key covers the record", func(t *testing.T) {
		other := env
		other.RecordKey = "8"
		pg := envelopeJSON(t, build().ForRecord(rec), other, "edit")
		key := pg["values"].(map[string]any)["lines"].([]any)[1].(map[string]any)["_brume"].(map[string]any)["key"]
		if key == keys[0] || !legacyKey.MatchString(key.(string)) {
			t.Errorf("key %v for another record", key)
		}
	})

	t.Run("read-only and rules against the page record", func(t *testing.T) {
		f := New("x")
		f.Repeater("lines", "Lines", func(r *Form) {
			r.Text("sku", "Sku").Required().ReadOnlyWhen(func(rec source.Record) bool { return rec["locked"] == true })
		})
		f.ForRecord(source.Record{"id": 1, "locked": true, "lines": []any{map[string]any{"_brume": map[string]any{"key": "a"}}}})
		envelopeJSON(t, f, env, "edit")
		if rowFields := rowFieldsJSON(t, f, env); rowFields != `[{"row":[{"path":"lines","key":"a"}],"fields":{"sku":{"readOnly":true,"rules":[]}}}]` {
			t.Errorf("rowFields %s", rowFields)
		}
	})

	t.Run("nested rows", func(t *testing.T) {
		f := New("x")
		f.Repeater("items", "Items", func(r *Form) {
			r.Repeater("subs", "Subs", func(r *Form) { r.Text("s", "S") })
		})
		stored := []byte(`[{"_brume":{"key":"i1"},"subs":[{"_brume":{"key":"s1"},"s":"x"}]}]`)
		pg := envelopeJSON(t, f.ForRecord(source.Record{"id": 1, "items": stored}), env, "edit")
		b, _ := json.Marshal(pg["values"])
		if string(b) != `{"items":[{"_brume":{"key":"i1"},"subs":[{"_brume":{"key":"s1"},"s":"x"}]}]}` {
			t.Errorf("values %s", b)
		}
		rowFields := rowFieldsJSON(t, f, env)
		want := `[{"row":[{"path":"items","key":"i1"},{"path":"items.*.subs","key":"s1"}],"fields":{"s":{"readOnly":false,"rules":[]}}},` +
			`{"row":[{"path":"items","key":"i1"}],"fields":{"subs":{"readOnly":false,"rules":[]}}}]`
		if rowFields != want {
			t.Errorf("rowFields\n got %s\nwant %s", rowFields, want)
		}
	})

	t.Run("empty and absent", func(t *testing.T) {
		for _, stored := range []any{nil, "", "null", "[]", []any{}} {
			pg := envelopeJSON(t, build().ForRecord(source.Record{"id": 1, "lines": stored}), env, "edit")
			if v := pg["values"].(map[string]any)["lines"]; fmt.Sprint(v) != "[]" {
				t.Errorf("%#v: value %#v", stored, v)
			}
		}
	})

	t.Run("broken storage is an error", func(t *testing.T) {
		for _, stored := range []any{"{", "[1]", `[[1]]`, `"x"`, `[{"_brume":{"key":""}}]`, `[{"_brume":{"key":"a","id":"1"}}]`,
			`[{"_brume":{"key":"a"}},{"_brume":{"key":"a"}}]`, `[{"_brume":"a"}]`, 5} {
			_, err := build().ForRecord(source.Record{"id": 1, "lines": stored}).Envelope(env, "edit")
			if err == nil {
				t.Errorf("%#v: no error", stored)
				continue
			}
			if s, ok := stored.(string); ok && strings.Contains(err.Error(), s) {
				t.Errorf("%#v: error echoes the stored text: %v", stored, err)
			}
		}
	})
}

func TestHydrateRows(t *testing.T) {
	f := New("訂單")
	key := "7"
	rows, err := hydrateRows(`{"a":{"x":1},"3":{"_brume":{"key":"k"}}}`, f, &key, "lines", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[1]["_brume"].(map[string]any)["key"] != "k" || !legacyKey.MatchString(rows[0]["_brume"].(map[string]any)["key"].(string)) {
		t.Errorf("rows = %v", rows)
	}
	a, _ := hydrateRows(`[{}]`, f, nil, "lines", nil)
	b, _ := hydrateRows(`[{}]`, f, nil, "lines", []rowRef{{Path: "items", Key: "k"}})
	c, _ := hydrateRows(`[{}]`, f, nil, "items.*.lines", nil)
	if a[0]["_brume"].(map[string]any)["key"] == b[0]["_brume"].(map[string]any)["key"] || a[0]["_brume"].(map[string]any)["key"] == c[0]["_brume"].(map[string]any)["key"] {
		t.Error("legacy key ignores the ancestors or the template")
	}
	if got := templateOf("items.2.lines.0.qty"); got != "items.*.lines.*.qty" {
		t.Errorf("templateOf = %s", got)
	}
}

func TestRowConditions(t *testing.T) {
	f := New("x")
	f.Select("kind", "Kind").Options(Option{Value: "a", Label: "A"})
	items := f.Repeater("items", "Items", func(r *Form) {
		r.Select("fit", "Fit").Options(Option{Value: "regular", Label: "Regular"}, Option{Value: "loose", Label: "Loose"}).When("loose", func(r *Form) {
			r.Text("ease", "Ease")
		})
		r.Text("note", "Note").ShowWhen(All(Eq(Row("fit"), "loose"), Eq(Root("kind"), "a")))
	})
	got := fieldJSON(t, items)
	for _, frag := range []string{
		`{"type":"group","showWhen":{"op":"eq","field":{"scope":"row","path":"fit"},"value":"loose"},"children":[{"type":"field","field":{"type":"text","name":"ease","label":"Ease","showWhen":{"op":"eq","field":{"scope":"row","path":"fit"},"value":"loose"}}}]}`,
		`"showWhen":{"op":"all","conditions":[{"op":"eq","field":{"scope":"row","path":"fit"},"value":"loose"},{"op":"eq","field":{"scope":"root","path":"kind"},"value":"a"}]}`,
	} {
		if !strings.Contains(got, frag) {
			t.Errorf("missing %s in %s", frag, got)
		}
	}
	envelopeJSON(t, f, Env{Locale: zh, SubmitURL: "/x"}, "create")

	env := Env{Locale: zh, SubmitURL: "/x"}
	cases := []struct {
		name  string
		build func(f *Form)
		want  string
	}{
		{"row path outside a row", func(f *Form) {
			f.Text("a", "")
			f.Text("b", "").ShowWhen(Eq(Row("a"), "x"))
		}, "brume: Row condition requires explicit row context."},
		{"unknown row path", func(f *Form) {
			f.Repeater("items", "Items", func(r *Form) { r.Text("b", "").ShowWhen(Eq(Row("nope"), "x")) })
		}, "brume: Unknown declaration dependency: items.*.nope"},
		{"root path to a row field by index", func(f *Form) {
			f.Repeater("items", "Items", func(r *Form) { r.Text("b", "") })
			f.Text("c", "").ShowWhen(Eq(Root("items.0.b"), "x"))
		}, ""},
		{"row cycle", func(f *Form) {
			f.Repeater("items", "Items", func(r *Form) {
				r.Text("a", "").ShowWhen(Eq(Row("b"), "x"))
				r.Text("b", "").ShowWhen(Eq(Row("a"), "x"))
			})
		}, "brume: Activity cycle at items.*.a"},
		{"cycle through a root field", func(f *Form) {
			f.Repeater("items", "Items", func(r *Form) { r.Text("b", "").ShowWhen(Eq(Root("c"), "x")) })
			f.Text("c", "").ShowWhen(Eq(Root("items.0.b"), "x"))
		}, "brume: Activity cycle at items.*.b"},
		{"repeater shown by its own row", func(f *Form) {
			f.Repeater("items", "Items", func(r *Form) { r.Text("b", "") }).ShowWhen(Eq(Root("items.0.b"), "x"))
		}, "brume: Activity cycle at items"},
	}
	for _, c := range cases {
		got := panicText(func() {
			f := New("x")
			c.build(f)
			_, _ = f.Envelope(env, "create")
		})
		if got != c.want {
			t.Errorf("%s: panic %q, want %q", c.name, got, c.want)
		}
	}
	if got := panicText(func() { Row("a.__proto__") }); got != "brume: Invalid condition path." {
		t.Errorf("Row path check: %q", got)
	}
}

// rowFieldsJSON is the envelope's form.rowFields as encoded, keys in emitted order.
func rowFieldsJSON(t *testing.T, f *Form, env Env) string {
	t.Helper()
	pg, err := f.Envelope(env, "edit")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(pg["form"].(map[string]any)["rowFields"])
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
