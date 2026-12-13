package form

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// eqJSON is the JSON of Eq(Root(path), value), value already encoded.
func eqJSON(path, value string) string {
	return `{"op":"eq","field":{"scope":"root","path":"` + path + `"},"value":` + value + `}`
}

func allJSON(terms ...string) string {
	return `{"op":"all","conditions":[` + strings.Join(terms, ",") + `]}`
}

func opts(values ...string) []Option {
	out := make([]Option, len(values))
	for i, v := range values {
		out[i] = Option{Value: v, Label: strings.ToUpper(v)}
	}
	return out
}

// showWhens is every field's showWhen as its FieldDef sends it ("" when absent), by name.
func showWhens(t *testing.T, f *Form) map[string]string {
	t.Helper()
	nodesJSON(t, f) // the page is valid
	out := map[string]string{}
	for _, fld := range f.fields {
		var def struct{ ShowWhen json.RawMessage }
		if err := json.Unmarshal([]byte(fieldJSON(t, fld)), &def); err != nil {
			t.Fatal(err)
		}
		out[fld.name] = string(def.ShowWhen)
	}
	return out
}

func TestWhenSchema(t *testing.T) {
	kindA := eqJSON("kind", `"a"`)

	t.Run("shipping_method", func(t *testing.T) {
		// GridShowcaseController.php:219-222 (C§1.1).
		f := New("商品")
		f.Select("shipping_method", "運送方式").
			Options(Option{Value: "home", Label: "宅配到府"}, Option{Value: "store", Label: "超商取貨"}, Option{Value: "pickup", Label: "門市自取"}).
			When("home", func(f *Form) {
				f.Select("delivery_slot", "配送時段").Options(Option{Value: "morning", Label: "上午（9–12 時）"}, Option{Value: "afternoon", Label: "下午（12–17 時）"}, Option{Value: "evening", Label: "晚上（17–20 時）"}).Required()
			}).
			When("store", func(f *Form) {
				f.Select("store_chain", "取貨超商").Options(Option{Value: "seven", Label: "7-ELEVEN"}, Option{Value: "family", Label: "全家"}, Option{Value: "hilife", Label: "萊爾富"}, Option{Value: "ok", Label: "OK mart"}).Required()
			}).
			When("pickup", func(f *Form) { f.Text("pickup_note", "自取備註").MaxLength(30) })
		f.check(false)
		home, store, pickup := eqJSON("shipping_method", `"home"`), eqJSON("shipping_method", `"store"`), eqJSON("shipping_method", `"pickup"`)
		want := `[` +
			`{"type":"field","field":{"type":"select","name":"shipping_method","label":"運送方式","options":[{"value":"home","label":"宅配到府"},{"value":"store","label":"超商取貨"},{"value":"pickup","label":"門市自取"}]}},` +
			`{"type":"group","showWhen":` + home + `,"children":[{"type":"field","field":{"rules":[{"rule":"required","message":"配送時段 為必填。"}],"type":"select","name":"delivery_slot","label":"配送時段","options":[{"value":"morning","label":"上午（9–12 時）"},{"value":"afternoon","label":"下午（12–17 時）"},{"value":"evening","label":"晚上（17–20 時）"}],"required":true,"showWhen":` + home + `}}]},` +
			`{"type":"group","showWhen":` + store + `,"children":[{"type":"field","field":{"rules":[{"rule":"required","message":"取貨超商 為必填。"}],"type":"select","name":"store_chain","label":"取貨超商","options":[{"value":"seven","label":"7-ELEVEN"},{"value":"family","label":"全家"},{"value":"hilife","label":"萊爾富"},{"value":"ok","label":"OK mart"}],"required":true,"showWhen":` + store + `}}]},` +
			`{"type":"group","showWhen":` + pickup + `,"children":[{"type":"field","field":{"rules":[{"rule":"maxLength","value":30,"message":"自取備註 不得超過 30 個字元。"}],"type":"text","name":"pickup_note","label":"自取備註","maxLength":30,"showWhen":` + pickup + `}}]}` +
			`]`
		if got := nodesJSON(t, f); got != want {
			t.Errorf("\n got %s\nwant %s", got, want)
		}
	})

	t.Run("nested", func(t *testing.T) {
		f := New("x")
		f.Select("kind", "K").Options(opts("a", "b")...).When("a", func(f *Form) {
			f.Switch("flag", "F").When(true, func(g *Form) { g.Text("a_text", "A") })
			f.Text("b_text", "B")
		})
		f.check(false)
		both := allJSON(kindA, eqJSON("flag", "true"))
		want := `[` +
			`{"type":"field","field":{"type":"select","name":"kind","label":"K","options":[{"value":"a","label":"A"},{"value":"b","label":"B"}]}},` +
			`{"type":"group","showWhen":` + kindA + `,"children":[` +
			`{"type":"field","field":{"defaultValue":false,"type":"switch","name":"flag","label":"F","showWhen":` + kindA + `}},` +
			`{"type":"group","showWhen":` + both + `,"children":[{"type":"field","field":{"type":"text","name":"a_text","label":"A","showWhen":` + both + `}}]},` +
			`{"type":"field","field":{"type":"text","name":"b_text","label":"B","showWhen":` + kindA + `}}` +
			`]}]`
		if got := nodesJSON(t, f); got != want {
			t.Errorf("\n got %s\nwant %s", got, want)
		}
	})

	t.Run("row", func(t *testing.T) {
		f := New("x")
		f.Row(func(r *Form) {
			r.Select("kind", "K").Options(opts("a", "b")...).Width(4).When("a", func(g *Form) {
				g.Text("a_text", "A").Width(4)
				g.Text("b_text", "B").Width(4)
			})
		})
		f.check(false)
		want := `[{"type":"row","children":[` +
			`{"type":"field","field":{"type":"select","name":"kind","label":"K","options":[{"value":"a","label":"A"},{"value":"b","label":"B"}],"width":4}},` +
			`{"type":"field","field":{"type":"text","name":"a_text","label":"A","width":4,"showWhen":` + kindA + `}},` +
			`{"type":"field","field":{"type":"text","name":"b_text","label":"B","width":4,"showWhen":` + kindA + `}}` +
			`]}]`
		if got := nodesJSON(t, f); got != want {
			t.Errorf("\n got %s\nwant %s", got, want)
		}
	})

	t.Run("source showWhen declared after when", func(t *testing.T) {
		for _, first := range []bool{true, false} {
			f := New("x")
			f.Switch("flag", "F")
			src := f.Select("kind", "K").Options(opts("a", "b")...)
			gate := Eq(Root("flag"), true)
			if first {
				src.ShowWhen(gate)
			}
			src.When("a", func(f *Form) {
				f.Text("a_text", "A")
				f.Text("extra", "E").ShowWhen(Eq(Root("flag"), true)) // the repeated term is kept once
			})
			if !first {
				src.ShowWhen(gate)
			}
			f.check(false)
			flag := eqJSON("flag", "true")
			both := allJSON(flag, kindA)
			want := `[` +
				`{"type":"field","field":{"defaultValue":false,"type":"switch","name":"flag","label":"F"}},` +
				`{"type":"field","field":{"type":"select","name":"kind","label":"K","options":[{"value":"a","label":"A"},{"value":"b","label":"B"}],"showWhen":` + flag + `}},` +
				`{"type":"group","showWhen":` + both + `,"children":[` +
				`{"type":"field","field":{"type":"text","name":"a_text","label":"A","showWhen":` + both + `}},` +
				`{"type":"field","field":{"type":"text","name":"extra","label":"E","showWhen":` + both + `}}` +
				`]}]`
			if got := nodesJSON(t, f); got != want {
				t.Errorf("showWhen first %v\n got %s\nwant %s", first, got, want)
			}
		}
	})

	t.Run("fieldset in a branch", func(t *testing.T) {
		f := New("x")
		f.Select("kind", "K").Options(opts("a", "b")...).When("a", func(f *Form) {
			f.Fieldset("Inside", func(g *Form) {
				g.Text("a_text", "A")
				g.Row(func(r *Form) { r.Text("b_text", "B").Width(6) })
			}).Collapsed()
		})
		f.check(false)
		want := `[` +
			`{"type":"field","field":{"type":"select","name":"kind","label":"K","options":[{"value":"a","label":"A"},{"value":"b","label":"B"}]}},` +
			`{"type":"group","showWhen":` + kindA + `,"children":[{"type":"fieldset","key":"fieldset-1","title":"Inside","collapsed":true,"children":[` +
			`{"type":"field","field":{"type":"text","name":"a_text","label":"A","showWhen":` + kindA + `}},` +
			`{"type":"row","children":[{"type":"field","field":{"type":"text","name":"b_text","label":"B","width":6,"showWhen":` + kindA + `}}]}` +
			`]}]}]`
		if got := nodesJSON(t, f); got != want {
			t.Errorf("\n got %s\nwant %s", got, want)
		}
	})

	t.Run("own showWhen replaced in place, enableWhen raw", func(t *testing.T) {
		f := New("x")
		f.Text("c_text", "C")
		f.Select("kind", "K").Options(opts("a", "b")...).When("a", func(f *Form) {
			f.Text("b_text", "B").ShowWhen(Eq(Root("c_text"), "x")).EnableWhen(Eq(Root("c_text"), "y")).Help("h")
		})
		f.check(false)
		got := fieldJSON(t, f.fields[2])
		want := `{"type":"text","name":"b_text","label":"B","showWhen":` + allJSON(kindA, eqJSON("c_text", `"x"`)) + `,"enableWhen":` + eqJSON("c_text", `"y"`) + `,"help":"h"}`
		if got != want {
			t.Errorf("\n got %s\nwant %s", got, want)
		}
	})

	t.Run("operators and operands", func(t *testing.T) {
		type kindName string
		f := New("x")
		f.Radio("kind", "K").Options(opts("0", "a", "b", "c")...).
			When(0, func(f *Form) { f.Text("zero", "") }).
			WhenOp("!=", kindName("a"), func(f *Form) { f.Text("not_a", "") }).
			WhenOp("in", []string{"b", "c"}, func(f *Form) { f.Text("b_or_c", "") }).
			WhenOp("notIn", []any{kindName("a"), 0, "b"}, func(f *Form) { f.Text("rest", "") })
		f.Switch("flag", "").When(1, func(f *Form) { f.Text("on", "") }).When(false, func(f *Form) { f.Text("off", "") })
		f.Select("price", "").Options(opts("1.5")...).When(1.5, func(f *Form) { f.Text("cheap", "") })
		f.check(false)
		got := showWhens(t, f)
		kind := `{"scope":"root","path":"kind"}`
		want := map[string]string{
			"kind": "", "flag": "", "price": "",
			"zero":   eqJSON("kind", `"0"`),
			"not_a":  `{"op":"ne","field":` + kind + `,"value":"a"}`,
			"b_or_c": `{"op":"in","field":` + kind + `,"values":["b","c"]}`,
			"rest":   `{"op":"not","condition":{"op":"in","field":` + kind + `,"values":["a","0","b"]}}`,
			"on":     eqJSON("flag", "true"),
			"off":    eqJSON("flag", "false"),
			"cheap":  eqJSON("price", `"1.5"`),
		}
		if !maps.Equal(got, want) {
			t.Errorf("\n got %v\nwant %v", got, want)
		}
	})

	t.Run("deep chain gates on every outer branch", func(t *testing.T) {
		f := New("x")
		var b, c *Field
		f.Select("a", "").Options(opts("x")...).When("x", func(f *Form) { b = f.Select("b", "").Options(opts("y")...) })
		b.When("y", func(f *Form) { c = f.Select("c", "").Options(opts("z")...) })
		c.When("z", func(f *Form) { f.Text("deep", "") })
		f.check(false)
		got := showWhens(t, f)
		a, by, cz := eqJSON("a", `"x"`), eqJSON("b", `"y"`), eqJSON("c", `"z"`)
		if got["b"] != a || got["c"] != allJSON(a, by) || got["deep"] != allJSON(a, by, cz) {
			t.Errorf("got %v", got)
		}
	})
}

func TestWhenPanics(t *testing.T) {
	expect := func(t *testing.T, want string, fn func()) {
		t.Helper()
		defer func() {
			t.Helper()
			r := recover()
			if s, _ := r.(string); s != want {
				t.Errorf("got %v\nwant %q", r, want)
			}
		}()
		fn()
	}
	branch := func(f *Form) { f.Text("a_text", "") }
	kind := func(f *Form) *Field { return f.Select("kind", "").Options(opts("a", "b")...) }
	cases := []struct {
		name, want string
		fn         func(f *Form)
	}{
		{"text", `brume: when() is only available on a single select, a radio or a switch, not on text field "x".`,
			func(f *Form) { f.Text("x", "").When("a", branch) }},
		{"multiple select", `brume: when() is only available on a single select, a radio or a switch, not on multipleSelect field "m".`,
			func(f *Form) { f.MultipleSelect("m", "").When("a", branch) }},
		{"checkbox", `brume: when() is only available on a single select, a radio or a switch, not on checkbox field "c".`,
			func(f *Form) { f.Checkbox("c", "").When("a", branch) }},
		{"nil closure", `brume: when() needs a closure that declares the fields of the branch.`,
			func(f *Form) { kind(f).When("a", nil) }},
		{"operator", `brume: when() operator ">" is not supported; use "=", "!=", "in" or "notIn", or declare the field with showWhen(Conditions::...) for anything else.`,
			func(f *Form) { kind(f).WhenOp(">", 1, branch) }},
		{"switch operand", `brume: A switch when() compares with true or false.`,
			func(f *Form) { f.Switch("flag", "").When("yes", branch) }},
		{"switch two", `brume: A switch when() compares with true or false.`,
			func(f *Form) { f.Switch("flag", "").When(2, branch) }},
		{"select bool", `brume: when() on a select or radio compares with a string, an integer or a backed enum.`,
			func(f *Form) { kind(f).When(true, branch) }},
		{"select slice", `brume: when() on a select or radio compares with a string, an integer or a backed enum.`,
			func(f *Form) { kind(f).When([]string{"a"}, branch) }},
		{"in not a list", `brume: when() with "in" or "notIn" takes a list of values.`,
			func(f *Form) { kind(f).WhenOp("in", "a", branch) }},
		{"notIn map", `brume: when() with "in" or "notIn" takes a list of values.`,
			func(f *Form) { kind(f).WhenOp("notIn", map[string]string{"a": "a"}, branch) }},
		{"not an option", `brume: when() operand "x" is not an option of field "kind".`,
			func(f *Form) { kind(f).When("x", branch) }},
		{"not an option in a list", `brume: when() operand "nope" is not an option of field "kind".`,
			func(f *Form) { kind(f).WhenOp("in", []string{"a", "nope"}, branch) }},
		{"null operand", `brume: when() operand null is not an option of field "kind"; use showWhen(Conditions::empty(...)) to test for no value.`,
			func(f *Form) { kind(f).When(nil, branch) }},
		{"PHP json_encode", `brume: when() operand "a\/b\u00e9" is not an option of field "kind".`,
			func(f *Form) { kind(f).When("a/bé", branch) }},
		{"branch duplicate", `brume: Field "a_text" is already declared. A when() branch cannot declare a name that exists elsewhere in the form; declare the field once and share it between branches with showWhen(Conditions::in(...)).`,
			func(f *Form) { f.Text("a_text", ""); kind(f).When("a", branch) }},
		{"branch sibling duplicate", `brume: Field "a_text" is already declared. A when() branch cannot declare a name that exists elsewhere in the form; declare the field once and share it between branches with showWhen(Conditions::in(...)).`,
			func(f *Form) { kind(f).When("a", branch).When("b", branch) }},
		{"branch conflicting path", `brume: Duplicate or conflicting form field path: meta.x`,
			func(f *Form) { f.Text("meta", ""); kind(f).When("a", func(f *Form) { f.Text("meta.x", "") }) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { expect(t, c.want, func() { c.fn(New("x")) }) })
	}

	t.Run("options declared after when", func(t *testing.T) {
		want := `brume: when() operand "x" is not an option of field "kind".`
		f := New("x")
		f.Select("kind", "").When("x", branch).Options(opts("a")...)
		expect(t, want, func() { f.check(false) })
		expect(t, want, func() { _, _ = f.Envelope(Env{SubmitURL: "/x"}, "create") })
		expect(t, want, func() { _, _ = f.Validate(context.Background(), en(), map[string]any{"kind": "a"}) })
		g := New("x")
		g.Radio("kind", "").When("a", branch).Options(opts("a")...)
		g.check(false)
		// A remote select or one without options takes any operand.
		h := New("x")
		h.Select("kind", "").When("anything", func(f *Form) { f.Text("t", "") })
		h.check(false)
	})

	t.Run("rollback", func(t *testing.T) {
		f := New("x")
		src := kind(f)
		names := func() []string {
			var out []string
			for _, fld := range f.fields {
				out = append(out, fld.path())
			}
			return out
		}
		expect(t, `brume: Field "kind" is already declared. A when() branch cannot declare a name that exists elsewhere in the form; declare the field once and share it between branches with showWhen(Conditions::in(...)).`, func() {
			src.When("a", func(f *Form) {
				f.Fieldset("F", func(g *Form) { g.Text("in_fieldset", "") })
				f.Section("S", func(g *Form) { g.Text("in_section", "") })
				f.Text("a_text", "")
				f.Text("kind", "")
			})
		})
		if got := names(); !slices.Equal(got, []string{"kind"}) || len(f.nodes) != 1 || f.sectionSeq != 0 || f.fieldsetSeq != 0 || f.branchDepth != 0 {
			t.Fatalf("form changed: %v, %d nodes, seq %d/%d, depth %d", got, len(f.nodes), f.sectionSeq, f.fieldsetSeq, f.branchDepth)
		}
		src.When("a", func(f *Form) { f.Fieldset("F", branch) })
		if got := names(); !slices.Equal(got, []string{"kind", "a_text"}) {
			t.Fatalf("after a good branch: %v", got)
		}
		if nodes := nodesJSON(t, f); !strings.Contains(nodes, `"key":"fieldset-1"`) {
			t.Errorf("fieldset key not restored: %s", nodes)
		}
		// An ordinary duplicate outside a branch keeps its usual message.
		expect(t, "brume: Duplicate or conflicting form field path: a_text", func() { f.Text("a_text", "") })
	})
}

// cascadeForm is casDeclareRoot (CascadeTest.php) plus a field gated by enableWhen.
func cascadeForm(rec source.Record) *Form {
	f := New("x").ForRecord(rec)
	f.Select("kind", "Kind").Options(opts("a", "b", "c")...).
		When("a", func(g *Form) {
			g.Text("a_text", "A text").Required()
			g.KeyValue("settings", "Settings").Required()
		}).
		When("b", func(g *Form) {
			g.Text("b_text", "B text").Required()
			g.List("labels", "Labels").Required().MinItems(2)
		})
	f.Switch("unlock", "Unlock")
	f.Text("note", "Note").Required().EnableWhen(Eq(Root("unlock"), true))
	return f
}

// save validates raw against the form of stored as a Resource save does (ValidateSave), fills
// the record and returns the record as stored afterwards, or the refusal.
func save(t *testing.T, stored source.Record, raw string) (source.Record, map[string][]string) {
	t.Helper()
	f := cascadeForm(stored)
	clean, verr := validateSave(t, f, en(), raw)
	if verr != nil {
		return nil, verr.Errors
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	after := maps.Clone(stored)
	maps.Copy(after, write)
	return after, nil
}

func TestInactiveBranchAndDisabledNotWritten(t *testing.T) {
	stored := source.Record{"id": int64(1), "kind": "a", "a_text": "A1", "b_text": "B-old", "settings": `{"k":"v"}`,
		"labels": `["kept"]`, "unlock": false, "note": "N-old"}

	// Hidden and disabled drafts are sent whatever they hold; none is validated or written.
	after, errs := save(t, stored, `{"kind":"a","a_text":"A2","settings":[{"key":"k","value":"w"}],"b_text":"forged",
		"labels":"forged","unlock":false,"note":"forged"}`)
	if errs != nil {
		t.Fatalf("refused: %v", errs)
	}
	want := source.Record{"id": int64(1), "kind": "a", "a_text": "A2", "b_text": "B-old", "settings": `{"k":"w"}`,
		"labels": `["kept"]`, "unlock": false, "note": "N-old"}
	if !reflect.DeepEqual(after, want) {
		t.Errorf("stored\n got %#v\nwant %#v", after, want)
	}

	// A required field of an inactive branch, or a disabled one, does not fail; the active ones do.
	_, errs = save(t, stored, `{"kind":"b","a_text":"","settings":[],"b_text":"","labels":[],"unlock":false,"note":""}`)
	wantKeys := []string{"b_text", "labels"}
	if got := slices.Sorted(maps.Keys(errs)); !slices.Equal(got, wantKeys) {
		t.Errorf("errors %v, want keys %v", errs, wantKeys)
	}
	_, errs = save(t, stored, `{"kind":"c","unlock":true,"note":""}`)
	if got := slices.Sorted(maps.Keys(errs)); !slices.Equal(got, []string{"note"}) {
		t.Errorf("enabled note: %v", errs)
	}

	// Invalid content in an inactive branch is not even shape-checked.
	after, errs = save(t, stored, `{"kind":"c","settings":[{"key":"dup","value":"x"},{"key":"dup","value":"y"}],
		"labels":["one"],"a_text":["array"],"b_text":12,"note":{"x":1}}`)
	if errs != nil {
		t.Fatalf("refused: %v", errs)
	}
	if after["settings"] != `{"k":"v"}` || after["labels"] != `["kept"]` || after["a_text"] != "A1" || after["note"] != "N-old" || after["kind"] != "c" {
		t.Errorf("stored %#v", after)
	}

	// Switching makes the other branch active: it validates and saves; the old branch keeps its data.
	after, errs = save(t, stored, `{"kind":"b","a_text":"forged","settings":"forged","b_text":"B2","labels":["p","q"],"unlock":true,"note":"N2"}`)
	if errs != nil {
		t.Fatalf("refused: %v", errs)
	}
	want = source.Record{"id": int64(1), "kind": "b", "a_text": "A1", "b_text": "B2", "settings": `{"k":"v"}`,
		"labels": `["p","q"]`, "unlock": true, "note": "N2"}
	if !reflect.DeepEqual(after, want) {
		t.Errorf("stored\n got %#v\nwant %#v", after, want)
	}

	// A forged controller value does not open a branch: it fails its own rules, the branches it
	// controls fail open, and nothing is written.
	_, errs = save(t, stored, `{"kind":"zzz","a_text":"","b_text":""}`)
	if _, ok := errs["kind"]; !ok {
		t.Errorf("forged kind: %v", errs)
	}

	// On create an inactive branch stays unset.
	f := cascadeForm(nil)
	clean, verr := validate(t, f, en(), `{"kind":"a","a_text":"A","settings":[{"key":"k","value":"v"}],"b_text":"forged","labels":["x","y"],"note":"forged"}`)
	if verr != nil {
		t.Fatal(verr)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"b_text", "labels", "note"} {
		if _, ok := write[col]; ok {
			t.Errorf("create wrote %s: %#v", col, write)
		}
	}
}

func TestEnableWhenSchemaAndActivity(t *testing.T) {
	f := New("x")
	f.Switch("unlock", "Unlock")
	f.Section("S", func(f *Form) {
		f.Text("code", "Code").Required().EnableWhen(Eq(Root("unlock"), true)).Help("h")
	}, SectionShowWhen(Eq(Root("unlock"), false)))
	f.check(false)
	// Raw at its call position, never combined; the client rules are still sent.
	want := `{"rules":[{"rule":"required","message":"Code 為必填。"}],"type":"text","name":"code","label":"Code","required":true,` +
		`"enableWhen":` + eqJSON("unlock", "true") + `,"help":"h","showWhen":` + eqJSON("unlock", "false") + `}`
	if got := fieldJSON(t, f.fields[1]); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	contract.Assert(t, json.RawMessage(fieldJSON(t, f.fields[1])), "FieldDef")

	g := New("x")
	g.Switch("unlock", "Unlock")
	g.Text("code", "Code").Required().EnableWhen(Eq(Root("unlock"), true))
	_, verr := validate(t, g, en(), `{"unlock":false,"code":""}`)
	wantErrors(t, verr, nil)
	clean, _ := validate(t, g, en(), `{"unlock":false,"code":"forged"}`)
	if _, ok := clean["code"]; ok {
		t.Errorf("disabled value kept: %v", clean)
	}
	_, verr = validate(t, g, en(), `{"unlock":true,"code":""}`)
	wantErrors(t, verr, map[string][]string{"code": {"The Code field is required."}})
	// A switch read only by an enableWhen is a controller: it takes a strict bool, and while it
	// is invalid the field it controls fails open.
	_, verr = validate(t, g, en(), `{"unlock":"1","code":""}`)
	wantErrors(t, verr, map[string][]string{"unlock": {"The Unlock field must be true or false."}, "code": {"The Code field is required."}})
	// Not submitted: the stored value decides.
	stored := New("x").ForRecord(source.Record{"id": int64(1), "unlock": true, "code": "old"})
	stored.Switch("unlock", "Unlock").ReadOnly()
	stored.Text("code", "Code").Required().EnableWhen(Eq(Root("unlock"), true))
	_, verr = validate(t, stored, en(), `{"code":""}`)
	wantErrors(t, verr, map[string][]string{"code": {"The Code field is required."}})

	// Declaration checks treat enableWhen as showWhen.
	for want, build := range map[string]func(f *Form){
		"brume: Activity cycle at a": func(f *Form) {
			f.Text("a", "").EnableWhen(Eq(Root("b"), "1"))
			f.Text("b", "").ShowWhen(Eq(Root("a"), "1"))
		},
		"brume: Unknown declaration dependency: missing": func(f *Form) {
			f.Text("a", "").EnableWhen(Eq(Root("missing"), "1"))
		},
		"brume: Only an empty condition can test a keyValue field: specs": func(f *Form) {
			f.KeyValue("specs", "")
			f.Text("a", "").EnableWhen(Not(Eq(Root("specs"), "x")))
		},
	} {
		f := New("x")
		build(f)
		func() {
			defer func() {
				if r := recover(); r != want {
					t.Errorf("got %v, want %q", r, want)
				}
			}()
			f.check(false)
		}()
	}
	h := New("x")
	h.KeyValue("specs", "")
	h.Text("a", "").EnableWhen(Empty(Root("specs")))
	h.check(false)

	// Remote eligibility is checked for enabled fields only.
	r := remoteForm(nil)
	r.root().fields[1].EnableWhen(Eq(Root("region"), "s"))
	if _, verr := validateSave(t, r, remoteEnv(), `{"region":"n","customer_id":"99"}`); verr != nil {
		t.Errorf("disabled: %v", verr.Errors)
	}
	_, verr = validateSave(t, r, remoteEnv(), `{"region":"s","customer_id":"99"}`)
	wantErrors(t, verr, map[string][]string{"customer_id": {"Selection is not currently eligible."}})
}

func TestExcludeSelectedIn(t *testing.T) {
	newForm := func() *Form {
		f := New("x")
		f.Select("first", "First").Options(opts("a", "b", "c")...).ExcludeSelectedIn("second", "others", "first").Help("h")
		f.Select("second", "Second").Options(opts("a", "b", "c")...).ExcludeSelectedIn("first")
		f.MultipleSelect("others", "Others").Options(opts("a", "b", "c")...)
		return f
	}
	f := newForm()
	f.check(false)
	want := `{"type":"select","name":"first","label":"First","options":[{"value":"a","label":"A"},{"value":"b","label":"B"},{"value":"c","label":"C"}],` +
		`"excludeSelectedIn":[{"scope":"root","path":"second"},{"scope":"root","path":"others"},{"scope":"root","path":"first"}],"help":"h"}`
	if got := fieldJSON(t, f.fields[0]); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	contract.Assert(t, json.RawMessage(want), "FieldDef")

	for raw, errs := range map[string]map[string][]string{
		`{"first":"a","second":"b","others":["c"]}`: nil,
		`{"first":"a","second":"a"}`:                {"first": {"The First field has a duplicate value."}, "second": {"The Second field has a duplicate value."}},
		`{"first":"b","others":["c","b"]}`:          {"first": {"The First field has a duplicate value."}},
		`{"first":null,"second":null}`:              nil,
		`{"first":"","second":""}`:                  nil,
		`{"second":"c","others":["c"]}`:             nil, // only first excludes others
	} {
		_, verr := validate(t, newForm(), en(), raw)
		wantErrors(t, verr, errs)
	}

	// On a save (RelationPlanner's view) an inactive field is not checked itself, and others see
	// its stored value, as they do for a field not submitted or not editable.
	stored := source.Record{"id": int64(1), "first": "c", "second": nil, "others": nil}
	dup := map[string][]string{"second": {"The Second field has a duplicate value."}}
	g := newForm().ForRecord(stored)
	g.fields[0].ShowWhen(Eq(Root("second"), "b"))
	_, verr := validateSave(t, g, en(), `{"first":"a","second":"a"}`)
	wantErrors(t, verr, nil)
	_, verr = validateSave(t, g, en(), `{"first":"a","second":"c"}`)
	wantErrors(t, verr, dup)
	_, verr = validateSave(t, newForm().ForRecord(stored), en(), `{"second":"c"}`)
	wantErrors(t, verr, dup)
	h := newForm().ForRecord(stored)
	h.fields[0].ReadOnly()
	_, verr = validateSave(t, h, en(), `{"first":"b","second":"c"}`)
	wantErrors(t, verr, dup)

	// An action form (Validate: FormValidator's evaluation) reads an editable field's submitted
	// value, active or not, null when not submitted; a field the user cannot edit reads its
	// stored value.
	_, verr = validate(t, g, en(), `{"first":"a","second":"a"}`)
	wantErrors(t, verr, dup)
	_, verr = validate(t, g, en(), `{"first":"a","second":"c"}`)
	wantErrors(t, verr, nil)
	_, verr = validate(t, newForm().ForRecord(stored), en(), `{"second":"c"}`)
	wantErrors(t, verr, nil)
	_, verr = validate(t, h, en(), `{"first":"b","second":"c"}`)
	wantErrors(t, verr, dup)

	for name, c := range map[string]struct {
		want string
		fn   func(f *Form)
	}{
		"text":    {"brume: Exclusions require a choice field.", func(f *Form) { f.Text("t", "").ExcludeSelectedIn("u") }},
		"path":    {"brume: Invalid condition path.", func(f *Form) { f.Select("s", "").ExcludeSelectedIn("a..b") }},
		"unknown": {"brume: Unknown declaration dependency: missing", func(f *Form) { f.Select("s", "").ExcludeSelectedIn("missing"); f.check(false) }},
	} {
		func() {
			defer func() {
				if r := recover(); r != c.want {
					t.Errorf("%s: got %v, want %q", name, r, c.want)
				}
			}()
			c.fn(New("x"))
		}()
	}
	for _, typ := range []string{"select", "multipleSelect", "tags", "radio", "checkbox"} {
		f := New("x")
		var fld *Field
		switch typ {
		case "select":
			fld = f.Select("s", "")
		case "multipleSelect":
			fld = f.MultipleSelect("s", "")
		case "tags":
			fld = f.Tags("s", "")
		case "radio":
			fld = f.Radio("s", "")
		case "checkbox":
			fld = f.Checkbox("s", "")
		}
		fld.ExcludeSelectedIn("s")
	}
}

func TestEmptyAllEmitted(t *testing.T) {
	f := New("x")
	f.Text("a", "A").ShowWhen(All())
	want := `{"type":"text","name":"a","label":"A","showWhen":{"op":"all","conditions":[]}}`
	if got := fieldJSON(t, f.fields[0]); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	contract.Assert(t, json.RawMessage(want), "FieldDef")
	// In a branch the empty group adds nothing to the branch condition.
	g := New("x")
	g.Select("kind", "K").Options(opts("a")...).When("a", func(f *Form) { f.Text("b", "B").ShowWhen(All()) })
	if got := fieldJSON(t, g.fields[1]); got != `{"type":"text","name":"b","label":"B","showWhen":`+eqJSON("kind", `"a"`)+`}` {
		t.Errorf("branch: %s", got)
	}
}
