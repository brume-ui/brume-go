package form

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// showcaseStructural is the fields-5 item form's structural fields (GridShowcaseController.php:209-224).
func showcaseStructural() *Form {
	f := New("商品")
	f.KeyValue("specs", "商品規格").KeyLabel("項目").ValueLabel("內容").MaxPairs(20).Help("例如材質、尺寸、產地；項目不可重複。")
	f.List("selling_points", "賣點").MaxItems(6).MaxLength(40).Help("每行一個賣點，空白行會被略過。")
	f.Listbox("badges", "商品標章").Options(Option{Value: "new", Label: "新品"}, Option{Value: "hot", Label: "熱銷"})
	return f
}

func TestStructuralSchemas(t *testing.T) {
	required := func(label string) string {
		return `"rules":[{"rule":"required","message":"` + label + ` 為必填。"}],`
	}
	badges := `"options":[{"value":"new","label":"新品"},{"value":"hot","label":"熱銷"}]`
	cases := []struct {
		name  string
		build func(f *Form) *Field
		want  string
	}{
		{"keyValue", func(f *Form) *Field { return showcaseStructural().fields[0] },
			`{"defaultValue":[],"type":"keyValue","name":"specs","label":"商品規格","keyLabel":"項目","valueLabel":"內容","max":20,"help":"例如材質、尺寸、產地；項目不可重複。"}`},
		{"keyValue required", func(f *Form) *Field {
			return f.KeyValue("settings", "Settings").KeyLabel("Name").ValueLabel("Content").MaxPairs(10).Required()
		}, `{"defaultValue":[],` + required("Settings") + `"type":"keyValue","name":"settings","label":"Settings","keyLabel":"Name","valueLabel":"Content","max":10,"required":true}`},
		{"list", func(f *Form) *Field { return showcaseStructural().fields[1] },
			`{"defaultValue":[],"type":"list","name":"selling_points","label":"賣點","sortable":true,"max":6,"maxLength":40,"help":"每行一個賣點，空白行會被略過。"}`},
		{"list plain", func(f *Form) *Field { return f.List("plain", "Plain") },
			`{"defaultValue":[],"type":"list","name":"plain","label":"Plain","sortable":true}`},
		{"list settings", func(f *Form) *Field {
			return f.List("labels", "Labels").MinItems(1).MaxItems(5).MaxLength(20).Sortable(false).Required()
		}, `{"defaultValue":[],` + required("Labels") + `"type":"list","name":"labels","label":"Labels","sortable":false,"min":1,"max":5,"maxLength":20,"required":true}`},
		{"listbox", func(f *Form) *Field { return showcaseStructural().fields[2] },
			`{"defaultValue":[],"type":"multipleSelect","name":"badges","label":"商品標章",` + badges + `,"appearance":"listbox"}`},
		{"listbox empty", func(f *Form) *Field { return f.Listbox("b", "B") },
			`{"defaultValue":[],"type":"multipleSelect","name":"b","label":"B","options":[],"appearance":"listbox"}`},
		{"listbox max required", func(f *Form) *Field {
			return f.Listbox("badges", "商品標章").MaxSelections(2).Options(Option{Value: "new", Label: "新品"}, Option{Value: "hot", Label: "熱銷"}).Required()
		}, `{"defaultValue":[],` + required("商品標章") + `"type":"multipleSelect","name":"badges","label":"商品標章",` + badges + `,"appearance":"listbox","max":2,"required":true}`},
		{"upload sortable off", func(f *Form) *Field { return f.MultipleImage("g", "G").Sortable(true).Sortable(false) },
			`{"defaultValue":[],"type":"upload","name":"g","label":"G","kind":"image","multiple":true,"accept":["image/jpeg","image/png","image/webp","image/gif"],"maxSize":10485760,"sortable":false}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := fieldJSON(t, c.build(New("x")))
			if got != c.want {
				t.Errorf("\n got %s\nwant %s", got, c.want)
			}
			contract.Assert(t, json.RawMessage(got), "FieldDef")
		})
	}

	t.Run("server rules", func(t *testing.T) {
		f := New("x")
		kv := f.KeyValue("kv", "KV").Required().MaxPairs(3)
		list := f.List("l", "L").Required().MinItems(1).MaxItems(2).MaxLength(5)
		box := f.Listbox("b", "B").Options(Option{Value: "a", Label: "A"}).MaxSelections(2).Required()
		for _, c := range []struct {
			fld  *Field
			want []ruleSpec
		}{
			{kv, []ruleSpec{{name: "required"}, {name: "array"}, {name: "list"}}},
			{list, []ruleSpec{{name: "required"}, {name: "array"}, {name: "list"}}},
			{box, []ruleSpec{{name: "array"}, {name: "list"}, {name: "required"}, {"max", []string{"2"}}}},
		} {
			if got := c.fld.impliedRules(); !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s: %v, want %v", c.fld.name, got, c.want)
			}
		}
	})

	t.Run("long and not plain", func(t *testing.T) {
		f := showcaseStructural()
		for _, fld := range f.fields {
			if !fld.isLong() {
				t.Errorf("%s is a long field", fld.name)
			}
		}
		if New("x").MultipleSelect("m", "M").isLong() {
			t.Error("a multiple select is not a long field")
		}
		for name, build := range map[string]func(f *Form){
			"keyValue": func(f *Form) { f.KeyValue("kv", "") },
			"list":     func(f *Form) { f.List("l", "") },
			"listbox":  func(f *Form) { f.Listbox("b", "").Options(Option{Value: "a", Label: "A"}) },
			// Form::plainFields refuses excludeSelectedIn too.
			"exclude": func(f *Form) {
				f.Select("a", "").Options(Option{Value: "x", Label: "X"}).ExcludeSelectedIn("b")
				f.Select("b", "").Options(Option{Value: "x", Label: "X"})
			},
		} {
			t.Run(name, func(t *testing.T) {
				f := New("")
				build(f)
				defer func() {
					if r := recover(); r != "brume: action and quick-create forms take flat fields only (no layout, upload, listbox, keyValue, list, dotted name, remote options, ExcludeSelectedIn, relation picker or repeater)" {
						t.Errorf("panic %v", r)
					}
				}()
				f.PlainFields(Env{})
			})
		}
	})

	t.Run("edit values", func(t *testing.T) {
		f := showcaseStructural()
		rec := source.Record{"id": int64(1), "specs": `{"材質":"棉","1":"a"}`, "selling_points": `["好用","耐用"]`, "badges": `["hot"]`}
		page, err := f.ForRecord(rec).Envelope(Env{Locale: zh, SubmitURL: "/x"}, "edit")
		if err != nil {
			t.Fatal(err)
		}
		assertPage(t, page)
		values := page["values"].(map[string]any)
		want := map[string]any{
			"specs":          []any{map[string]any{"key": "材質", "value": "棉"}, map[string]any{"key": "1", "value": "a"}},
			"selling_points": []string{"好用", "耐用"},
			"badges":         []string{"hot"},
		}
		if !reflect.DeepEqual(values, want) {
			t.Errorf("values %#v", values)
		}
	})
}

func TestStructuralDeclarationPanics(t *testing.T) {
	cases := map[string]struct {
		fn   func(f *Form)
		want string
	}{
		"pairs 0":            {func(f *Form) { f.KeyValue("kv", "").MaxPairs(0) }, "brume: Max pairs must be between 1 and 200."},
		"pairs 201":          {func(f *Form) { f.KeyValue("kv", "").MaxPairs(201) }, "brume: Max pairs must be between 1 and 200."},
		"keyValue minLength": {func(f *Form) { f.KeyValue("kv", "").MinLength(1) }, "brume: A keyValue has no minimum length."},
		"keyValue maxLength": {func(f *Form) { f.KeyValue("kv", "").MaxLength(1) }, "brume: A keyValue has no maximum length."},
		"list min":           {func(f *Form) { f.List("l", "").MinItems(-1) }, "brume: Minimum must be nonnegative."},
		"list max":           {func(f *Form) { f.List("l", "").MaxItems(501) }, "brume: Max items must be between 0 and 500."},
		"list max negative":  {func(f *Form) { f.List("l", "").MaxItems(-1) }, "brume: Max items must be between 0 and 500."},
		"list maxLength":     {func(f *Form) { f.List("l", "").MaxLength(0) }, "brume: Max length must be positive."},
		"list minLength":     {func(f *Form) { f.List("l", "").MinLength(1) }, "brume: A list has no minimum item length."},
		"listbox max":        {func(f *Form) { f.Listbox("b", "").MaxSelections(0) }, "brume: Max selections must be positive."},
		"listbox minLength":  {func(f *Form) { f.Listbox("b", "").MinLength(1) }, "brume: A listbox has no minimum length."},
		"listbox maxLength":  {func(f *Form) { f.Listbox("b", "").MaxLength(1) }, "brume: A listbox has no maximum length."},
		"remote listbox exclusions": {func(f *Form) {
			f.Listbox("b", "").Remote(customersBy(customerRows(), nil), nil).ExcludeSelectedIn("other")
		}, "brume: A listbox cannot declare ExcludeSelectedIn."},
		"listbox static then remote": {func(f *Form) {
			f.Listbox("b", "").Options(Option{Value: "1", Label: "One"}).Remote(customersBy(customerRows(), nil), nil)
		}, "brume: Remote options cannot be combined with static options (b)."},
		"listbox empty static then remote": {func(f *Form) { f.Listbox("b", "").Options().Remote(customersBy(customerRows(), nil), nil) }, "brume: Remote options cannot be combined with static options (b)."},
		"listbox remote then static":       {func(f *Form) { f.Listbox("b", "").Remote(customersBy(customerRows(), nil), nil).Options() }, "brume: Remote options cannot be combined with static options (b)."},
		"selections on select":             {func(f *Form) { f.MultipleSelect("m", "").MaxSelections(2) }, "brume: MaxSelections does not apply to a multipleSelect field (m)"},
		"min items on keyValue":            {func(f *Form) { f.KeyValue("kv", "").MinItems(1) }, "brume: MinItems does not apply to a keyValue field (kv)"},
		"pairs on list":                    {func(f *Form) { f.List("l", "").MaxPairs(1) }, "brume: MaxPairs does not apply to a list field (l)"},
		"sortable on text":                 {func(f *Form) { f.Text("t", "").Sortable(true) }, "brume: Sortable does not apply to a text field (t)"},
		"list min above max": {func(f *Form) {
			f.List("l", "").MinItems(7).MaxItems(6)
			f.Envelope(Env{SubmitURL: "/x"}, "create")
		}, "brume: List minimum exceeds maximum."},
		"eq on keyValue": {func(f *Form) {
			f.KeyValue("specs", "")
			f.Text("t", "").ShowWhen(Eq(Root("specs"), "a"))
			f.Envelope(Env{SubmitURL: "/x"}, "create")
		}, "brume: Only an empty condition can test a keyValue field: specs"},
		"not in on list": {func(f *Form) {
			f.List("points", "")
			f.Text("t", "").ShowWhen(Any(Empty(Root("points")), Not(In(Root("points"), "a"))))
			f.Validate(context.Background(), Env{}, map[string]any{})
		}, "brume: Only an empty condition can test a list field: points"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != c.want {
					t.Errorf("panic %v, want %q", r, c.want)
				}
			}()
			c.fn(New("x"))
		})
	}
}

// pairsJSON is a keyValue's wire value for keys and values given in turn.
func pairsJSON(kv ...string) string {
	rows := make([]string, 0, len(kv)/2)
	for i := 0; i < len(kv); i += 2 {
		k, _ := json.Marshal(kv[i])
		v, _ := json.Marshal(kv[i+1])
		rows = append(rows, `{"key":`+string(k)+`,"value":`+string(v)+`}`)
	}
	return "[" + strings.Join(rows, ",") + "]"
}

func TestKeyValueKeysKeepOrder(t *testing.T) {
	// fields-5:171 (Review Focus 1): keys that look special stay keys, in order, never merged.
	pairs := []string{"1", "a", "0", "b", "__proto__", "c", "a.b", "d", "empty", ""}
	submitted := slices.Clone(pairs)
	submitted[0] = "  1  "
	f := showcaseStructural()
	clean, verr := validate(t, f, zhTW(), `{"specs":`+pairsJSON(submitted...)+`}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	const stored = `{"1":"a","0":"b","__proto__":"c","a.b":"d","empty":""}`
	if write["specs"] != stored {
		t.Errorf("stored %#v, want %s", write["specs"], stored)
	}
	got, err := f.fields[0].valueFor(source.Record{"specs": write["specs"]})
	if err != nil {
		t.Fatal(err)
	}
	var want []any
	for i := 0; i < len(pairs); i += 2 {
		want = append(want, map[string]any{"key": pairs[i], "value": pairs[i+1]})
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hydrated %#v", got)
	}

	// A duplicate, also after trimming, is refused on the later row's key only.
	for _, dup := range []string{"1", "  1  ", "a.b"} {
		_, verr := validate(t, showcaseStructural(), zhTW(), `{"specs":`+pairsJSON(append(slices.Clone(pairs), dup, "again")...)+`}`)
		wantErrors(t, verr, map[string][]string{"specs.5.key": {"鍵不可重複"}})
	}
	_, verr = validate(t, showcaseStructural(), zhTW(), `{"specs":`+pairsJSON("", "no key")+`}`)
	wantErrors(t, verr, map[string][]string{"specs.0.key": {"請輸入鍵"}})

	// No pairs are stored as an empty object; blank rows are dropped first.
	f = showcaseStructural()
	clean, verr = validate(t, f, zhTW(), `{"specs":[{"key":"  ","value":null},{"key":null,"value":""}],"selling_points":null}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, _ = f.Fill(clean)
	if write["specs"] != "{}" || write["selling_points"] != "[]" {
		t.Errorf("wrote %#v", write)
	}

	// Hydration: a stored list reads by index, scalars as PHP prints them, containers as JSON.
	kv := New("x").KeyValue("kv", "")
	for _, c := range []struct {
		stored any
		want   []any
	}{
		{`["a"]`, []any{map[string]any{"key": "0", "value": "a"}}},
		{`{"n":1.5,"i":10,"e":1e2,"t":true,"f":false,"z":null,"o":{"b":"/é","a":1},"l":[1,"x"],"d":"1","d":"2"}`, []any{
			map[string]any{"key": "n", "value": "1.5"}, map[string]any{"key": "i", "value": "10"},
			map[string]any{"key": "e", "value": "100"}, map[string]any{"key": "t", "value": "true"},
			map[string]any{"key": "f", "value": "false"}, map[string]any{"key": "z", "value": ""},
			map[string]any{"key": "o", "value": "{\"b\":\"\\/\\u00e9\",\"a\":1}"}, map[string]any{"key": "l", "value": `[1,"x"]`},
			map[string]any{"key": "d", "value": "2"},
		}},
		{map[string]any{"b": "2", "a": int64(1)}, []any{map[string]any{"key": "a", "value": "1"}, map[string]any{"key": "b", "value": "2"}}},
		{[]byte(`{}`), []any{}},
		{"not json", []any{}},
		{`5`, []any{}},
		{nil, []any{}},
	} {
		got, err := kv.valueFor(source.Record{"kv": c.stored})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: got %#v", c.stored, got)
		}
	}
}

func TestKeyValueErrors(t *testing.T) {
	form := func() *Form {
		f := New("x")
		f.KeyValue("specs", "規格")
		return f
	}
	long := strings.Repeat("鍵", 256)
	for _, c := range []struct {
		name string
		body string
		want map[string][]string
	}{
		{"empty key", pairsJSON("a", "1", "", "v"), map[string][]string{"specs.1.key": {"請輸入鍵"}}},
		{"256-character key", pairsJSON(long, "v"), map[string][]string{"specs.0.key": {"鍵不可超過 255 個字"}}},
		{"255-character key", pairsJSON(long[len("鍵"):], "v"), nil},
		{"duplicate after trim", pairsJSON("a", "1", " a　", "2"), map[string][]string{"specs.1.key": {"鍵不可重複"}}},
		{"65536-character value", pairsJSON("k", strings.Repeat("x", 65536)), map[string][]string{"specs.0.value": {"值不可超過 65535 個字"}}},
		{"65535-character value", pairsJSON("k", strings.Repeat("值", 65535)), nil},
		{"key and value", pairsJSON("", strings.Repeat("x", 65536)), map[string][]string{"specs.0.key": {"請輸入鍵"}, "specs.0.value": {"值不可超過 65535 個字"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, verr := validate(t, form(), zhTW(), `{"specs":`+c.body+`}`)
			wantErrors(t, verr, c.want)
		})
	}

	t.Run("201 pairs", func(t *testing.T) {
		var kv []string
		for i := range 201 {
			kv = append(kv, "k"+strings.Repeat("0", i%3)+string(rune('a'+i%26))+strings.Repeat("z", i/26), "v")
		}
		kv = append(kv[:2*200], "", "no key") // the 201st row also has a row error
		_, verr := validate(t, form(), zhTW(), `{"specs":`+pairsJSON(kv...)+`}`)
		wantErrors(t, verr, map[string][]string{"specs": {"最多 200 組"}, "specs.200.key": {"請輸入鍵"}})
		if verr != nil && !reflect.DeepEqual(verr.Order(), []string{"specs", "specs.200.key"}) {
			t.Errorf("order %v", verr.Order())
		}
		// The showcase's own max (20) is the stricter limit; English messages.
		_, verr = validate(t, showcaseStructural(), en(), `{"specs":`+pairsJSON(kv[:2*21]...)+`}`)
		wantErrors(t, verr, map[string][]string{"specs": {"Too many pairs (limit 20)."}})
	})

	t.Run("a leading NUL", func(t *testing.T) {
		// The host middleware's Str::trim strips a leading NUL, so a submitted "\x00k" is "k"...
		f := form()
		clean, verr := validate(t, f, zhTW(), `{"specs":[{"key":"\u0000k","value":"v"}]}`)
		if verr != nil {
			t.Fatal(verr.Errors)
		}
		if write, _ := f.Fill(clean); write["specs"] != `{"k":"v"}` {
			t.Errorf("wrote %#v", write)
		}
		// ...and the check that refuses one still holds for a row that reaches it.
		got := structuralErrors(f.fields[0], "en", []any{map[string]any{"key": "\x00k", "value": ""}, map[string]any{"key": "\x00k", "value": ""}})
		want := []structuralError{{"0.key", "This key cannot be stored"}, {"1.key", "Keys must be unique"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("errors %#v", got)
		}
	})

	t.Run("required", func(t *testing.T) {
		f := New("x")
		f.KeyValue("specs", "規格").Required()
		for _, body := range []string{`{}`, `{"specs":null}`, `{"specs":[]}`, `{"specs":[{"key":" ","value":null}]}`} {
			_, verr := validate(t, f, zhTW(), body)
			wantErrors(t, verr, map[string][]string{"specs": {"規格 為必填。"}})
		}
		// A value with no key is not blank: the row error, not required.
		_, verr := validate(t, f, zhTW(), `{"specs":`+pairsJSON(" ", "v")+`}`)
		wantErrors(t, verr, map[string][]string{"specs.0.key": {"請輸入鍵"}})
	})
}

func TestListLimits(t *testing.T) {
	// fields-5:289 (Review Focus 6), on the showcase's selling points: max 6, items up to 40.
	items := func(n int) string {
		list := make([]string, n)
		for i := range list {
			list[i] = `"x` + strings.Repeat("y", i%5) + `"`
		}
		return "[" + strings.Join(list, ",") + "]"
	}
	_, verr := validate(t, showcaseStructural(), zhTW(), `{"selling_points":`+items(501)+`}`)
	wantErrors(t, verr, map[string][]string{"selling_points": {"最多 6 項"}})
	_, verr = validate(t, showcaseStructural(), zhTW(), `{"selling_points":`+items(7)+`}`)
	wantErrors(t, verr, map[string][]string{"selling_points": {"最多 6 項"}})
	_, verr = validate(t, showcaseStructural(), zhTW(), `{"selling_points":["ok","`+strings.Repeat("x", 300)+`"]}`)
	wantErrors(t, verr, map[string][]string{"selling_points.1": {"每項不可超過 40 個字"}})

	// Without a declared limit: 500 items of 255 characters.
	plain := func() *Form {
		f := New("x")
		f.List("points", "要點")
		return f
	}
	_, verr = validate(t, plain(), en(), `{"points":`+items(501)+`}`)
	wantErrors(t, verr, map[string][]string{"points": {"Too many items (limit 500)."}})
	if _, verr := validate(t, plain(), en(), `{"points":`+items(500)+`}`); verr != nil {
		t.Errorf("500 items refused: %v", verr.Errors)
	}
	_, verr = validate(t, plain(), en(), `{"points":["`+strings.Repeat("項", 255)+`","`+strings.Repeat("項", 256)+`"]}`)
	wantErrors(t, verr, map[string][]string{"points.1": {"Each item must not exceed 255 characters"}})

	// Blanks are dropped (a non-string item is a wrong shape, refused before that); items are
	// stored as sent.
	f := showcaseStructural()
	clean, verr := validate(t, f, zhTW(), `{"selling_points":["","  ",null,"a","　","b"]}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	if !reflect.DeepEqual(clean["selling_points"], []any{"a", "b"}) {
		t.Errorf("clean %#v", clean["selling_points"])
	}
	if write, _ := f.Fill(clean); write["selling_points"] != `["a","b"]` {
		t.Errorf("wrote %#v", write)
	}
	_, verr = validate(t, showcaseStructural(), zhTW(), `{"selling_points":[1]}`)
	wantErrors(t, verr, map[string][]string{"selling_points": {"賣點 必須是陣列。"}})

	// A minimum applies to an empty list, not to a missing one.
	g := New("x")
	g.List("points", "要點").MinItems(2)
	_, verr = validate(t, g, zhTW(), `{"points":["a"," "]}`)
	wantErrors(t, verr, map[string][]string{"points": {"至少需要 2 項"}})
	_, verr = validate(t, g, zhTW(), `{"points":[]}`)
	wantErrors(t, verr, map[string][]string{"points": {"至少需要 2 項"}})
	if _, verr := validate(t, g, zhTW(), `{"points":null}`); verr != nil {
		t.Errorf("null refused: %v", verr.Errors)
	}
	g = New("x")
	g.List("points", "要點").Required()
	_, verr = validate(t, g, zhTW(), `{"points":[" ",null]}`)
	wantErrors(t, verr, map[string][]string{"points": {"要點 為必填。"}})

	// Hydration: each item as its text.
	l := New("x").List("l", "")
	for _, c := range []struct {
		stored any
		want   []string
	}{
		{`["a",1,true,null,2.50]`, []string{"a", "1", "true", "", "2.5"}},
		{`{"b":"x","a":"y"}`, []string{"x", "y"}},
		{[]any{"a", int64(2)}, []string{"a", "2"}},
		{"oops", []string{}},
		{nil, []string{}},
	} {
		got, err := l.valueFor(source.Record{"l": c.stored})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: got %#v", c.stored, got)
		}
	}
}

func TestListboxMembership(t *testing.T) {
	_, verr := validate(t, showcaseStructural(), zhTW(), `{"badges":["nope"]}`)
	wantErrors(t, verr, map[string][]string{"badges.0": {"商品標章 選擇的值無效。"}})
	_, verr = validate(t, showcaseStructural(), zhTW(), `{"badges":["new","NEW"]}`)
	wantErrors(t, verr, map[string][]string{"badges.1": {"商品標章 選擇的值無效。"}})

	f := New("x")
	f.Listbox("badges", "Badges").Options(Option{Value: "new", Label: "N"}, Option{Value: "hot", Label: "H"}).MaxSelections(1)
	_, verr = validate(t, f, en(), `{"badges":["new","hot"]}`)
	wantErrors(t, verr, map[string][]string{"badges": {"The Badges field must not have more than 1 items."}})

	f = showcaseStructural()
	clean, verr := validate(t, f, zhTW(), `{"badges":["hot","new"]}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	if write, _ := f.Fill(clean); write["badges"] != `["hot","new"]` {
		t.Errorf("wrote %#v", write)
	}
}

func TestStructuralShapePosts(t *testing.T) {
	// fields-5:460: a wrong shape is refused on the field's own key, with validation.array.
	for _, c := range []struct {
		path, value string
	}{
		{"specs", `{"a":"b"}`},
		{"specs", `{}`},
		{"specs", `"text"`},
		{"specs", `[{"key":"a"}]`},
		{"specs", `[{"key":1,"value":"x"}]`},
		{"specs", `[{"key":"a","value":["x"]}]`},
		{"specs", `[["a","b"]]`},
		{"specs", `["a"]`},
		{"selling_points", `{"0":"a"}`},
		{"selling_points", `{}`},
		{"selling_points", `"text"`},
		{"selling_points", `[1]`},
		{"selling_points", `[{}]`},
		{"selling_points", `[["a"]]`},
		{"selling_points", `[true]`},
		{"badges", `{"0":"new"}`},
		{"badges", `"new"`},
	} {
		t.Run(c.path+" "+c.value, func(t *testing.T) {
			f := showcaseStructural()
			_, verr := validate(t, f, zhTW(), `{"`+c.path+`":`+c.value+`}`)
			if verr == nil {
				t.Fatal("accepted")
			}
			if !reflect.DeepEqual(verr.Order(), []string{c.path}) {
				t.Errorf("keys %v", verr.Order())
			}
			var label string
			for _, fld := range f.fields {
				if fld.name == c.path {
					label = fld.label
				}
			}
			if !slices.Contains(verr.Errors[c.path], label+" 必須是陣列。") {
				t.Errorf("messages %v", verr.Errors[c.path])
			}
		})
	}
}

func TestStructuralEmptyCondition(t *testing.T) {
	// Empty reads the value as normalized: a list of blanks is empty.
	f := New("x")
	f.List("points", "要點")
	f.KeyValue("specs", "規格")
	f.Text("why", "原因").Required().ShowWhen(All(Empty(Root("points")), Empty(Root("specs"))))
	for body, shown := range map[string]bool{
		`{}`: true,
		`{"points":[" ",null],"specs":[{"key":" ","value":null}]}`: true,
		`{"points":["a"]}`:                   false,
		`{"specs":[{"key":"k","value":""}]}`: false,
	} {
		_, verr := validate(t, f, zhTW(), body)
		if got := verr != nil && verr.Errors["why"] != nil; got != shown {
			t.Errorf("%s: shown %v", body, got)
		}
	}
	// On a save, a stored value counts when the controller is not submitted.
	g := New("x").ForRecord(source.Record{"id": 1, "points": `["a"]`})
	g.List("points", "要點")
	g.Text("why", "原因").Required().ShowWhen(Empty(Root("points")))
	if _, verr := validateSave(t, g, zhTW(), `{}`); verr != nil {
		t.Errorf("hidden field refused: %v", verr.Errors)
	}
	// An action form (Validate) reads an editable controller not submitted as null, so empty,
	// whatever is stored; a read-only one counts with its stored value.
	if _, verr := validate(t, g, zhTW(), `{}`); verr == nil || verr.Errors["why"] == nil {
		t.Errorf("shown field not required: %v", verr)
	}
	h := New("x").ForRecord(source.Record{"id": 1, "points": `["a"]`})
	h.List("points", "要點").ReadOnly()
	h.Text("why", "原因").Required().ShowWhen(Empty(Root("points")))
	if _, verr := validate(t, h, zhTW(), `{}`); verr != nil {
		t.Errorf("hidden field refused: %v", verr.Errors)
	}
}

func TestRemoteListboxEnvelope(t *testing.T) {
	f := New("Order")
	f.Select("region", "Region").Options(Option{Value: "n", Label: "North"})
	f.Listbox("customers", "Customers").RemoteWith(customersBy(customerRows(), nil), map[string]Path{"region": Root("region")}).MaxSelections(2)
	pg := mustEnvelope(t, f, remoteEnv())
	field := fieldDef(t, pg, "customers")
	var shape map[string]any
	if err := json.Unmarshal([]byte(field), &shape); err != nil {
		t.Fatal(err)
	}
	if _, ok := shape["options"]; ok || shape["remote"] == nil || shape["type"] != "multipleSelect" || shape["appearance"] != "listbox" {
		t.Fatal(field)
	}
}
