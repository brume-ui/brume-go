package form

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

func TestRangeSchemas(t *testing.T) {
	pair := `"defaultValue":{"start":null,"end":null},`
	cases := []struct {
		name  string
		build func(f *Form) *Field
		want  string
	}{
		{"range", func(f *Form) *Field { return f.Range("weight", "重量範圍（kg）", "weight_min", "weight_max") },
			`{` + pair + `"type":"range","name":"weight","label":"重量範圍（kg）","decimals":0}`},
		{"range decimals", func(f *Form) *Field {
			return f.Range("weight", "重量範圍（kg）", "weight_min", "weight_max").Help("說明").Decimals(2)
		}, `{` + pair + `"type":"range","name":"weight","label":"重量範圍（kg）","decimals":2,"help":"說明"}`},
		{"range required", func(f *Form) *Field { return f.Range("weight", "重量", "a", "b").Required() },
			`{` + pair + `"rules":[{"rule":"required","message":"重量 為必填。"}],"type":"range","name":"weight","label":"重量","decimals":0,"required":true}`},
		{"timeRange", func(f *Form) *Field { return f.TimeRange("business_hours", "營業時間", "opens_at", "closes_at") },
			`{` + pair + `"type":"timeRange","name":"business_hours","label":"營業時間"}`},
		{"timeRange seconds", func(f *Form) *Field { return f.TimeRange("h", "時段", "a", "b").Seconds(true).Required() },
			`{` + pair + `"rules":[{"rule":"required","message":"時段 為必填。"}],"type":"timeRange","name":"h","label":"時段","seconds":true,"required":true}`},
		{"timeRange seconds off", func(f *Form) *Field { return f.TimeRange("h", "時段", "a", "b").Seconds(true).Seconds(false) },
			`{` + pair + `"type":"timeRange","name":"h","label":"時段"}`},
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

	t.Run("edit values", func(t *testing.T) {
		f := New("x")
		weight := f.Range("weight", "重量", "weight_min", "weight_max").Decimals(2)
		hours := f.TimeRange("hours", "時段", "opens_at", "closes_at")
		secs := f.TimeRange("secs", "時段", "opens_at", "closes_at").Seconds(true)
		rec := source.Record{"id": int64(1), "weight_min": "1.5", "weight_max": 3, "opens_at": "22:00:00", "closes_at": "06:00:30"}
		for _, c := range []struct {
			fld  *Field
			rec  source.Record
			want map[string]any
		}{
			{weight, rec, map[string]any{"start": "1.50", "end": "3.00"}},
			{weight, source.Record{"weight_min": "", "weight_max": nil}, map[string]any{"start": nil, "end": nil}},
			{weight, source.Record{"weight_min": []byte("007.005")}, map[string]any{"start": "7.01", "end": nil}},
			{hours, rec, map[string]any{"start": "22:00", "end": "06:00:30"}},
			{secs, rec, map[string]any{"start": "22:00:00", "end": "06:00:30"}},
			{hours, source.Record{"opens_at": "  "}, map[string]any{"start": nil, "end": nil}},
		} {
			got, err := c.fld.valueFor(c.rec)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s %v: got %#v, want %#v", c.fld.name, c.rec, got, c.want)
			}
		}
		page, err := f.ForRecord(rec).Envelope(Env{Locale: zh, SubmitURL: "/x"}, "edit")
		if err != nil {
			t.Fatal(err)
		}
		assertPage(t, page)
	})

	t.Run("long and plain", func(t *testing.T) {
		f := New("x")
		r := f.Range("r", "R", "a", "b")
		tr := f.TimeRange("t", "T", "c", "d")
		if !r.isLong() || !tr.isLong() {
			t.Error("a range is a long field")
		}
		defs := f.PlainFields(Env{Locale: zh})
		if len(defs) != 2 {
			t.Fatalf("%d plain fields", len(defs))
		}
		for _, def := range defs {
			contract.Assert(t, def, "PlainFieldDef")
		}
	})
}

func TestRangePanics(t *testing.T) {
	cases := map[string]struct {
		fn   func(f *Form)
		want string
	}{
		"range without label":     {func(f *Form) { f.Range("w", "", "a", "b") }, "brume: a range field needs a label (w)"},
		"timeRange without label": {func(f *Form) { f.TimeRange("h", "", "a", "b") }, "brume: a timeRange field needs a label (h)"},
		"negative decimals":       {func(f *Form) { f.Range("w", "W", "a", "b").Decimals(-1) }, "brume: Decimals must be non-negative."},
		"too many range decimals": {func(f *Form) { f.Range("w", "W", "a", "b").Decimals(1001) }, "brume: A range takes at most 1000 decimals (w)."},
		"seconds on range":        {func(f *Form) { f.Range("w", "W", "a", "b").Seconds(true) }, "brume: Seconds does not apply to a range field (w)"},
		"decimals on timeRange":   {func(f *Form) { f.TimeRange("h", "H", "a", "b").Decimals(1) }, "brume: Decimals does not apply to a timeRange field (h)"},
		"min on range":            {func(f *Form) { f.Range("w", "W", "a", "b").Min(1) }, "brume: Min does not apply to a range field (w)"},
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
	// The most a range takes still validates.
	f := New("x")
	f.Range("w", "W", "a", "b").Decimals(1000)
	if _, verr := validate(t, f, en(), `{"w":{"start":"1.5","end":"2"}}`); verr != nil {
		t.Errorf("1000 decimals: %v", verr.Errors)
	}
}

// showcaseRanges is the fields-4 item form's two-bound fields (GridShowcaseController.php:166-249).
func showcaseRanges() *Form {
	f := New("商品")
	f.Range("weight", "重量範圍（kg）", "weight_min", "weight_max").Decimals(2)
	f.TimeRange("business_hours", "營業時間", "opens_at", "closes_at")
	return f
}

func TestRangeBounds(t *testing.T) {
	// fields-4 serverCases: an end below the start is flagged on the end, with the form line.
	_, verr := validate(t, showcaseRanges(), zhTW(), `{"weight":{"start":"5","end":"1"}}`)
	wantErrors(t, verr, map[string][]string{"weight.end": {"結束值不可小於起始值。"}})
	_, verr = validate(t, showcaseRanges(), en(), `{"weight":{"start":"5","end":"1"}}`)
	wantErrors(t, verr, map[string][]string{"weight.end": {"The end must not be before the start."}})

	// fields-4 item 30: 1.5 and 3 are stored with the declared fraction digits.
	f := showcaseRanges()
	clean, verr := validate(t, f, zhTW(), `{"weight":{"start":"1.5","end":"3"},"business_hours":{"start":"09:00","end":"18:00"}}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	want := source.Record{"weight_min": "1.50", "weight_max": "3.00", "opens_at": "09:00:00", "closes_at": "18:00:00"}
	if !reflect.DeepEqual(write, want) {
		t.Errorf("wrote %#v", write)
	}

	// The order check compares exact decimal strings: -0 equals 0, padding does not count.
	for _, ok := range []string{
		`{"start":"-0","end":"0"}`, `{"start":"0","end":"-0"}`, `{"start":"1.50","end":"1.5"}`,
		`{"start":"-2","end":"-1.99"}`, `{"start":"007","end":"7"}`, `{"start":"5","end":null}`,
		`{"start":null,"end":"-3"}`, `{"start":"9007199254740993.01","end":"9007199254740993.02"}`,
	} {
		if _, verr := validate(t, showcaseRanges(), zhTW(), `{"weight":`+ok+`}`); verr != nil {
			t.Errorf("%s refused: %v", ok, verr.Errors)
		}
	}
	for _, c := range []struct{ a, b string }{
		{"-0", "0"}, {"0", "-0.000"}, {"1.50", "1.5"}, {"007", "7"}, {"00", "0.0"},
	} {
		if got := compareDecimal(c.a, c.b); got != 0 {
			t.Errorf("compare(%s, %s) = %d, want 0", c.a, c.b, got)
		}
	}
	for _, c := range []struct{ a, b string }{
		{"10", "9"}, {"0.10", "0.09"}, {"-1", "-2"}, {"0", "-0.5"}, {"1", "-1"}, {"9007199254740993.02", "9007199254740993.01"},
	} {
		if got := compareDecimal(c.a, c.b); got != 1 {
			t.Errorf("compare(%s, %s) = %d, want 1", c.a, c.b, got)
		}
		if got := compareDecimal(c.b, c.a); got != -1 {
			t.Errorf("compare(%s, %s) = %d, want -1", c.b, c.a, got)
		}
	}

	// The bound pattern: no "+", no trailing ".", at most `decimals` fraction digits. A bound that
	// does not read as a decimal gets no order message.
	_, verr = validate(t, showcaseRanges(), zhTW(), `{"weight":{"start":"+1","end":"1."}}`)
	wantErrors(t, verr, map[string][]string{
		"weight.start": {"重量範圍（kg） 格式不正確。"},
		"weight.end":   {"重量範圍（kg） 格式不正確。"},
	})
	_, verr = validate(t, showcaseRanges(), zhTW(), `{"weight":{"start":"1.234","end":"abc"}}`)
	wantErrors(t, verr, map[string][]string{
		"weight.start": {"重量範圍（kg） 格式不正確。"},
		"weight.end":   {"重量範圍（kg） 格式不正確。"},
	})
	g := New("x")
	g.Range("n", "N", "a", "b")
	_, verr = validate(t, g, en(), `{"n":{"start":"1.5","end":5}}`)
	wantErrors(t, verr, map[string][]string{
		"n.start": {"The N field format is invalid."},
		"n.end":   {"The N field must be a string."},
	})
	_, verr = validate(t, g, en(), `{"n":["1","2"]}`)
	wantErrors(t, verr, map[string][]string{"n": {"The N field must be an array."}})

	// A blank bound is stored as null; a null range nulls both columns.
	f = showcaseRanges()
	clean, verr = validate(t, f, zhTW(), `{"weight":{"start":"  ","end":"-0"},"business_hours":null}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, _ = f.Fill(clean)
	want = source.Record{"weight_min": nil, "weight_max": "0.00", "opens_at": nil, "closes_at": nil}
	if !reflect.DeepEqual(write, want) {
		t.Errorf("wrote %#v", write)
	}

	// A required range fails, on its own key, when every bound is blank; the field's own
	// required message replaces the catalog's.
	r := New("x")
	r.Range("weight", "重量", "a", "b").Required()
	r.TimeRange("hours", "時段", "c", "d").Required().Messages(map[string]string{"required": "請填時段"})
	for _, body := range []string{
		`{"weight":{"start":null,"end":"  "},"hours":{"start":"","end":null}}`,
		`{"weight":{"end":null},"hours":{"start":null}}`,
		`{}`,
		`{"weight":null,"hours":{}}`,
	} {
		_, verr = validate(t, r, zhTW(), body)
		wantErrors(t, verr, map[string][]string{"weight": {"重量 為必填。"}, "hours": {"請填時段"}})
	}
	if _, verr := validate(t, r, zhTW(), `{"weight":{"start":"1","end":null},"hours":{"start":null,"end":"06:00"}}`); verr != nil {
		t.Errorf("one bound refused: %v", verr.Errors)
	}
	// A list has no bounds: refused as an array, and as missing.
	_, verr = validate(t, r, zhTW(), `{"weight":["1","2"],"hours":{"start":"06:00"}}`)
	wantErrors(t, verr, map[string][]string{"weight": {"重量 必須是陣列。", "重量 為必填。"}})
}

func TestTimeRangeOvernight(t *testing.T) {
	f := showcaseRanges()
	clean, verr := validate(t, f, zhTW(), `{"business_hours":{"start":"22:00","end":"06:00"}}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	if want := (source.Record{"opens_at": "22:00:00", "closes_at": "06:00:00"}); !reflect.DeepEqual(write, want) {
		t.Errorf("wrote %#v", write)
	}
	// Seconds are kept whatever Seconds says.
	clean, _ = validate(t, f, zhTW(), `{"business_hours":{"start":"22:00:15","end":null}}`)
	write, _ = f.Fill(clean)
	if want := (source.Record{"opens_at": "22:00:15", "closes_at": nil}); !reflect.DeepEqual(write, want) {
		t.Errorf("wrote %#v", write)
	}
}

func TestTimeRangeBoundKeys(t *testing.T) {
	// fields-4 serverCases: a bad bound is keyed by its own path.
	base := map[string]any{"weight": map[string]any{"start": "1.5", "end": "3"}, "business_hours": map[string]any{"start": "22:00", "end": "06:00"}}
	for _, c := range []struct {
		label string
		value map[string]any
		keys  []string
	}{
		{"weight end below start", map[string]any{"weight": map[string]any{"start": "5", "end": "1"}}, []string{"weight.end"}},
		{"business_hours start 25:00", map[string]any{"business_hours": map[string]any{"start": "25:00", "end": "06:00"}}, []string{"business_hours.start"}},
	} {
		t.Run(c.label, func(t *testing.T) {
			values := maps.Clone(base)
			maps.Copy(values, c.value)
			raw, _ := json.Marshal(values)
			_, verr := validate(t, showcaseRanges(), zhTW(), string(raw))
			if verr == nil {
				t.Fatal("accepted")
			}
			if keys := slices.Sorted(maps.Keys(verr.Errors)); !slices.Equal(keys, c.keys) {
				t.Errorf("keys %v, want %v (%v)", keys, c.keys, verr.Errors)
			}
		})
	}
	_, verr := validate(t, showcaseRanges(), zhTW(), `{"business_hours":{"start":"25:00","end":"9:5"}}`)
	wantErrors(t, verr, map[string][]string{
		"business_hours.start": {"營業時間 格式不正確。"},
		"business_hours.end":   {"營業時間 格式不正確。"},
	})
}

// TestRangeConditionOperand: a two-bound value reads as a condition operand only as an object of
// string or null bounds (Conditions::canonical).
func TestRangeConditionOperand(t *testing.T) {
	f := New("x")
	r := f.Range("r", "R", "a", "b")
	tr := f.TimeRange("t", "T", "c", "d")
	for _, fld := range []*Field{r, tr} {
		for _, c := range []struct {
			v  any
			ok bool
		}{
			{nil, true},
			{map[string]any{"start": "1", "end": nil}, true},
			{map[string]any{"start": "1"}, true},
			{map[string]any{"start": int64(1), "end": nil}, false},
			{map[string]any{}, false},
			{[]any{"1", "2"}, false},
			{"1", false},
		} {
			if ok, _ := canonical(fld, c.v); ok != c.ok {
				t.Errorf("%s canonical(%#v) = %v, want %v", fld.typ, c.v, ok, c.ok)
			}
		}
	}
}
