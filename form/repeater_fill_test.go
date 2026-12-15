package form

import (
	"context"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/source"
)

// rowEnv is the environment of the fill tests: record key "1" (the legacy row hash).
func rowEnv() Env { return Env{Locale: "zh_TW", RecordKey: "1"} }

// fillSave judges raw as a Resource does (ValidateSave twice, the second time on the clean
// values) and returns Fill's columns. A refusal or an error fails the test.
func fillSave(t *testing.T, f *Form, env Env, raw string) source.Record {
	t.Helper()
	clean, verr := validateSave(t, f, env, raw)
	if verr != nil {
		t.Fatalf("refused: %v", verr.Errors)
	}
	clean, err := f.ValidateSave(context.Background(), env, clean)
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	out, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// storedRowKey is the key a stored row without _brume gets.
func storedRowKey(t *testing.T, f *Form, stored string, template string, ancestors []rowRef, index int) string {
	t.Helper()
	rk := "1"
	rows, err := hydrateRows(stored, f, &rk, template, ancestors)
	if err != nil {
		t.Fatal(err)
	}
	return rows[index]["_brume"].(map[string]any)["key"].(string)
}

func itemsRepeater(f *Form) *Field {
	return f.Repeater("items", "項目", func(r *Form) {
		r.Text("name", "名稱")
		r.Number("qty", "數量")
	})
}

func TestRepeaterRowsMatchByKey(t *testing.T) {
	stored := source.Record{"id": int64(1), "items": `[` +
		`{"_brume":{"key":"A"},"name":"a","x":"ax"},` +
		`{"_brume":{"key":"B"},"name":"b","x":"bx"},` +
		`{"_brume":{"key":"C"},"x":"cx","name":"c","qty":3}]`}
	build := func(extra func(*Field)) *Form {
		f := New("x").ForRecord(stored)
		fld := itemsRepeater(f)
		if extra != nil {
			extra(fld)
		}
		return f
	}

	t.Run("reordered and removed rows keep their own data", func(t *testing.T) {
		out := fillSave(t, build(nil), rowEnv(), `{"items":[`+
			`{"_brume":{"key":"C"},"name":"c2"},`+
			`{"_brume":{"key":"A"},"name":"a2","qty":5},`+
			`{"_brume":{"key":"N"},"qty":1,"name":"n"}]}`)
		want := `[{"_brume":{"key":"C"},"x":"cx","name":"c2","qty":3},` +
			`{"_brume":{"key":"A"},"name":"a2","x":"ax","qty":5},` +
			`{"_brume":{"key":"N"},"name":"n","qty":1}]`
		if len(out) != 1 || out["items"] != want {
			t.Errorf("columns %#v\nwant items %s", out, want)
		}
	})

	t.Run("a submitted key that matches no stored row is a new row", func(t *testing.T) {
		out := fillSave(t, build(nil), rowEnv(), `{"items":[{"_brume":{"key":"b"},"name":"b2"}]}`)
		if want := `[{"_brume":{"key":"b"},"name":"b2"}]`; out["items"] != want {
			t.Errorf("items %v, want %s", out["items"], want)
		}
	})

	t.Run("omitted or read-only writes nothing", func(t *testing.T) {
		if out := fillSave(t, build(nil), rowEnv(), `{}`); len(out) != 0 {
			t.Errorf("omitted: %#v", out)
		}
		out := fillSave(t, build(func(fld *Field) { fld.ReadOnly() }), rowEnv(),
			`{"items":[{"_brume":{"key":"Z"},"name":"forged"}]}`)
		if len(out) != 0 {
			t.Errorf("read-only: %#v", out)
		}
	})

	t.Run("inactive writes nothing", func(t *testing.T) {
		f := New("x").ForRecord(stored)
		f.Switch("on", "On")
		itemsRepeater(f).ShowWhen(Eq(Root("on"), true))
		if out := fillSave(t, f, rowEnv(), `{"on":false,"items":[{"_brume":{"key":"A"},"name":"x"}]}`); len(out) != 1 || out["on"] != false {
			t.Errorf("columns %#v", out)
		}
	})

	t.Run("a legacy row is matched by its hash and gets its key stored", func(t *testing.T) {
		legacy := `[{"name":"old","x":1},{"name":"two"}]`
		f := New("x").ForRecord(source.Record{"id": int64(1), "items": legacy})
		itemsRepeater(f)
		k0, k1 := storedRowKey(t, f, legacy, "items", nil, 0), storedRowKey(t, f, legacy, "items", nil, 1)
		if !strings.HasPrefix(k0, "legacy:") || k0 == k1 {
			t.Fatalf("keys %s %s", k0, k1)
		}
		out := fillSave(t, f, rowEnv(), `{"items":[{"_brume":{"key":"`+k1+`"},"name":"two"},{"_brume":{"key":"`+k0+`"},"name":"new"}]}`)
		want := `[{"_brume":{"key":"` + k1 + `"},"name":"two"},{"_brume":{"key":"` + k0 + `"},"name":"new","x":1}]`
		if out["items"] != want {
			t.Errorf("items %v\nwant %s", out["items"], want)
		}
	})
}

func TestRepeaterFillKeyOrder(t *testing.T) {
	storedItems := `[{"z":"/","name":"old","_brume":{"key":"k"},"meta":{"q":1,"color":"red"},` +
		`"lines":[{"sku":"s1","w":true},{"_brume":{"key":"L2"},"sku":"s2"}],"pw":"oldhash","shown":"kept"}]`
	build := func() *Form {
		f := New("x").ForRecord(source.Record{"id": int64(1), "items": storedItems})
		f.Repeater("items", "項目", func(r *Form) {
			r.Text("name", "名稱")
			r.Display("shown", "Shown")
			r.Tags("tags", "Tags")
			r.KeyValue("kv", "KV")
			r.Decimal("price", "Price")
			r.Switch("on", "On")
			r.Embeds("meta", "Meta", func(e *Form) {
				e.Text("color", "Color")
				e.Text("size", "Size")
			})
			r.Password("pw", "PW").Hash(func(s string) (string, error) { return "h:" + s, nil })
			r.Repeater("lines", "Lines", func(l *Form) { l.Text("sku", "SKU") })
		})
		return f
	}
	f := build()
	nested := storedRowKey(t, f, `[{"sku":"s1","w":true},{"_brume":{"key":"L2"},"sku":"s2"}]`, "items.*.lines", []rowRef{{Path: "items", Key: "k"}}, 0)
	submitted := func(pw string) string {
		return `{"items":[{"_brume":{"key":"k"},"name":"new","shown":"forged","tags":["b","a"],` +
			`"kv":[{"key":"k2","value":"v"},{"key":"k1","value":"w"}],"price":"1.5","on":true,` +
			`"meta":{"size":"L","color":"blue"},"pw":` + pw + `,` +
			`"lines":[{"_brume":{"key":"L2"},"sku":"s2b"},{"_brume":{"key":"` + nested + `"},"sku":"s1b"}]}]}`
	}
	rest := `"meta":{"q":1,"color":"blue","size":"L"},` +
		`"lines":[{"_brume":{"key":"L2"},"sku":"s2b"},{"_brume":{"key":"` + nested + `"},"sku":"s1b","w":true}],`
	tail := `"shown":"kept","tags":["b","a"],"kv":{"k2":"v","k1":"w"},"price":"1.50","on":true}]`

	t.Run("stored order, then declaration order; a blank password keeps the stored hash", func(t *testing.T) {
		out := fillSave(t, f, rowEnv(), submitted(`""`))
		want := `[{"_brume":{"key":"k"},"z":"\/","name":"new",` + rest + `"pw":"oldhash",` + tail
		if out["items"] != want {
			t.Errorf("items\n%v\nwant\n%s", out["items"], want)
		}
	})

	t.Run("a password is hashed in place", func(t *testing.T) {
		out := fillSave(t, build(), rowEnv(), submitted(`"secret"`))
		want := `[{"_brume":{"key":"k"},"z":"\/","name":"new",` + rest + `"pw":"h:secret",` + tail
		if out["items"] != want {
			t.Errorf("items\n%v\nwant\n%s", out["items"], want)
		}
	})

	t.Run("a repeater in an embeds block is a list in the object", func(t *testing.T) {
		f := New("x").ForRecord(source.Record{"id": int64(1), "meta": `{"x":1,"items":[{"_brume":{"key":"a"},"u":1,"name":"a"}]}`})
		f.Embeds("meta", "Meta", func(e *Form) {
			e.Repeater("items", "Items", func(r *Form) { r.Text("name", "Name") })
		})
		out := fillSave(t, f, rowEnv(), `{"meta":{"items":[{"_brume":{"key":"b"},"name":"b"},{"_brume":{"key":"a"},"name":"a2"}]}}`)
		want := `{"x":1,"items":[{"_brume":{"key":"b"},"name":"b"},{"_brume":{"key":"a"},"u":1,"name":"a2"}]}`
		if len(out) != 1 || out["meta"] != want {
			t.Errorf("columns %#v\nwant meta %s", out, want)
		}
	})

	t.Run("an inactive nested repeater keeps its stored rows", func(t *testing.T) {
		f := New("x").ForRecord(source.Record{"id": int64(1), "items": `[{"_brume":{"key":"k"},"kind":"a","lines":[{"_brume":{"key":"l"},"sku":"s","u":2}]}]`})
		f.Repeater("items", "項目", func(r *Form) {
			r.Select("kind", "Kind").Options(Option{Value: "a", Label: "A"}, Option{Value: "b", Label: "B"}).
				When("b", func(r *Form) {
					r.Repeater("lines", "Lines", func(l *Form) { l.Text("sku", "SKU") })
				})
		})
		out := fillSave(t, f, rowEnv(), `{"items":[{"_brume":{"key":"k"},"kind":"a","lines":[{"_brume":{"key":"x"},"sku":"forged"}]}]}`)
		if len(out) != 0 {
			t.Errorf("columns %#v", out)
		}
	})
}

func TestRepeaterUntouchedWritesNothing(t *testing.T) {
	build := func(stored any) *Form {
		f := New("x").ForRecord(source.Record{"id": int64(1), "items": stored})
		f.Repeater("items", "項目", func(r *Form) {
			r.Text("name", "名稱")
			r.Number("qty", "數量")
			r.Repeater("lines", "Lines", func(l *Form) { l.Text("sku", "SKU") })
		})
		return f
	}
	same := `{"items":[{"_brume":{"key":"a"},"name":"x","qty":2,"lines":[{"_brume":{"key":"l"},"sku":"s"}]}]}`
	for _, stored := range []any{
		` [ {"_brume": {"key":"a"}, "name": "x", "qty": 2.0, "lines": [{"_brume":{"key":"l"},"sku":"s"}]} ] `,
		[]byte(`[{"qty":2,"name":"x","_brume":{"key":"a"},"lines":[{"sku":"s","_brume":{"key":"l"}}]}]`),
		[]any{map[string]any{"_brume": map[string]any{"key": "a"}, "name": "x", "qty": 2, "lines": []any{map[string]any{"_brume": map[string]any{"key": "l"}, "sku": "s"}}}},
	} {
		if out := fillSave(t, build(stored), rowEnv(), same); len(out) != 0 {
			t.Errorf("stored %#v: %#v", stored, out)
		}
	}

	t.Run("a changed nested row is written", func(t *testing.T) {
		out := fillSave(t, build(`[{"_brume":{"key":"a"},"name":"x","qty":2,"lines":[{"_brume":{"key":"l"},"sku":"s"}]}]`), rowEnv(),
			`{"items":[{"_brume":{"key":"a"},"name":"x","qty":2,"lines":[{"_brume":{"key":"l"},"sku":"t"}]}]}`)
		if want := `[{"_brume":{"key":"a"},"name":"x","qty":2,"lines":[{"_brume":{"key":"l"},"sku":"t"}]}]`; out["items"] != want {
			t.Errorf("items %v", out["items"])
		}
	})

	t.Run("an untouched legacy row is written with its key", func(t *testing.T) {
		legacy := `[{"name":"x"}]`
		f := build(legacy)
		k := storedRowKey(t, f, legacy, "items", nil, 0)
		out := fillSave(t, f, rowEnv(), `{"items":[{"_brume":{"key":"`+k+`"},"name":"x"}]}`)
		if want := `[{"_brume":{"key":"` + k + `"},"name":"x"}]`; out["items"] != want {
			t.Errorf("items %v", out["items"])
		}
	})

	t.Run("no rows over a null column writes an empty list", func(t *testing.T) {
		for _, stored := range []any{nil, ""} {
			if out := fillSave(t, build(stored), rowEnv(), `{"items":[]}`); out["items"] != "[]" {
				t.Errorf("stored %#v: %#v", stored, out)
			}
		}
		if out := fillSave(t, build("[]"), rowEnv(), `{"items":[]}`); len(out) != 0 {
			t.Errorf("stored []: %#v", out)
		}
	})

	t.Run("create", func(t *testing.T) {
		f := New("x")
		itemsRepeater(f)
		out := fillSave(t, f, Env{Locale: "zh_TW"}, `{"items":[{"_brume":{"key":"n"},"qty":1,"name":"n"}]}`)
		if want := `[{"_brume":{"key":"n"},"name":"n","qty":1}]`; out["items"] != want {
			t.Errorf("items %v", out["items"])
		}
	})
}

func TestRowRichTextSanitised(t *testing.T) {
	calls := map[string]int{}
	env := rowEnv()
	env.SubmitURL, env.FormID = "/admin/products/1", "brume.products"
	env.Sanitize = func(s string) string {
		calls[s]++
		return testSanitize(s)
	}
	build := func() *Form {
		f := New("x").ForRecord(source.Record{"id": int64(1), "faqs": `[{"_brume":{"key":"q1"},"question":"Q","answer":"<img src=x onerror=alert(1)>"}]`})
		f.Repeater("faqs", "常見問題", func(r *Form) {
			r.Text("question", "問題").Required()
			r.RichText("answer", "回答").Required()
		})
		return f
	}

	t.Run("a stored answer is sanitised on read", func(t *testing.T) {
		values := envelopeJSON(t, build(), env, "edit")["values"].(map[string]any)
		row := values["faqs"].([]any)[0].(map[string]any)
		if row["answer"] != "<img src=x>" {
			t.Errorf("answer %v", row["answer"])
		}
	})

	t.Run("a saved answer is sanitised once", func(t *testing.T) {
		input := `<p>hi<script>bad()</script></p>`
		out := fillSave(t, build(), env, `{"faqs":[{"_brume":{"key":"q1"},"question":"Q","answer":"`+input+`"}]}`)
		if want := `[{"_brume":{"key":"q1"},"question":"Q","answer":"<p>hi<\/p>"}]`; out["faqs"] != want {
			t.Errorf("faqs %v, want %s", out["faqs"], want)
		}
		if calls[input] != 1 {
			t.Errorf("sanitised %d times", calls[input])
		}
	})

	t.Run("an empty answer is required", func(t *testing.T) {
		_, verr := validateSave(t, build(), env, `{"faqs":[{"_brume":{"key":"q1"},"question":"Q","answer":"<p>&nbsp;</p>"}]}`)
		wantErrors(t, verr, map[string][]string{"faqs.0.answer": {"回答 為必填。"}})
	})
}

// A row number past 2^53 that changes is written (finding 1).
func TestRepeaterBigNumberChangeWritten(t *testing.T) {
	stored := `[{"_brume":{"key":"a"},"name":"x","qty":9007199254740993}]`
	f := New("x").ForRecord(source.Record{"id": int64(1), "items": stored})
	itemsRepeater(f)
	out := fillSave(t, f, rowEnv(), `{"items":[{"_brume":{"key":"a"},"name":"x","qty":9007199254740992}]}`)
	if want := `[{"_brume":{"key":"a"},"name":"x","qty":9007199254740992}]`; out["items"] != want {
		t.Errorf("items %#v", out["items"])
	}
	g := New("x").ForRecord(source.Record{"id": int64(1), "items": stored})
	itemsRepeater(g)
	if out := fillSave(t, g, rowEnv(), `{"items":[{"_brume":{"key":"a"},"name":"x","qty":9007199254740993}]}`); len(out) != 0 {
		t.Errorf("unchanged: %#v", out)
	}
}

// A refused ValidateSave leaves no row plan behind: Fill then fails (finding 10).
func TestRefusedSaveLeavesNoPlan(t *testing.T) {
	f := New("x").ForRecord(source.Record{"id": int64(1), "items": `[{"_brume":{"key":"a"},"name":"x"}]`})
	f.Repeater("items", "項目", func(r *Form) { r.Text("name", "名稱").Required() })
	good := `{"items":[{"_brume":{"key":"a"},"name":"y"}]}`
	clean, verr := validateSave(t, f, rowEnv(), good)
	if verr != nil {
		t.Fatal(verr)
	}
	if _, verr := validateSave(t, f, rowEnv(), `{"items":[{"_brume":{"key":"a"},"name":""}]}`); verr == nil {
		t.Fatal("not refused")
	}
	if _, err := f.Fill(clean); err == nil || !strings.Contains(err.Error(), "no row plan") {
		t.Errorf("fill after a refusal: %v", err)
	}
}
