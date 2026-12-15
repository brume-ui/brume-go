package form

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

func TestNumericSchemas(t *testing.T) {
	numericRules := func(label, min, max string) string {
		return `{"rule":"numeric","message":"` + label + ` 必須是數字。"},` +
			`{"rule":"min","value":` + min + `,"message":"` + label + ` 至少 ` + min + `。"},` +
			`{"rule":"max","value":` + max + `,"message":"` + label + ` 不得超過 ` + max + `。"}`
	}
	months := func(labels ...string) string {
		parts := make([]string, len(labels))
		for i, l := range labels {
			parts[i] = `{"value":"` + strconv.Itoa(i+1) + `","label":"` + l + `"}`
		}
		return `[` + strings.Join(parts, ",") + `]`
	}
	zhMonths := months("一月", "二月", "三月", "四月", "五月", "六月", "七月", "八月", "九月", "十月", "十一月", "十二月")
	enMonths := months("January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December")
	ratePattern := `^[+-]?[0-9]+(?:\\.[0-9]{0,2})?$(?![\\s\\S])`
	timePattern := `^(?:[01][0-9]|2[0-3]):[0-5][0-9](?::[0-5][0-9])?$`

	cases := []struct {
		name   string
		locale string
		build  func(f *Form) *Field
		want   string
	}{
		{"slider defaults", zh, func(f *Form) *Field { return f.Slider("volume", "音量") },
			`{"rules":[` + numericRules("音量", "0", "100") + `],"type":"slider","name":"volume","label":"音量","min":0,"max":100,"step":1}`},
		{"slider min in place", zh, func(f *Form) *Field { return f.Slider("volume", "音量").Help("說明").Min(10) },
			`{"rules":[` + numericRules("音量", "10", "100") + `],"type":"slider","name":"volume","label":"音量","min":10,"max":100,"step":1,"help":"說明"}`},
		{"rate", zh, func(f *Form) *Field { return f.Rate("discount_rate", "折扣率").Decimals(2).Min(0).Max(100) },
			`{"rules":[` + numericRules("折扣率", "0", "100") + `,{"rule":"pattern","pattern":"` + ratePattern + `","message":"折扣率 格式不正確。"}],"type":"rate","name":"discount_rate","label":"折扣率","decimals":2,"min":0,"max":100}`},
		{"rate default decimals", zh, func(f *Form) *Field { return f.Rate("r", "率") },
			`{"rules":[{"rule":"numeric","message":"率 必須是數字。"},{"rule":"pattern","pattern":"^[+-]?[0-9]+(?:\\.[0-9]{0,0})?$(?![\\s\\S])","message":"率 格式不正確。"}],"type":"rate","name":"r","label":"率","decimals":0}`},
		{"time seconds", zh, func(f *Form) *Field { return f.Time("reminder_at", "提醒時間").Seconds(true) },
			`{"rules":[{"rule":"pattern","pattern":"` + timePattern + `","message":"提醒時間 格式不正確。"}],"type":"time","name":"reminder_at","label":"提醒時間","seconds":true}`},
		{"time seconds off", zh, func(f *Form) *Field { return f.Time("reminder_at", "提醒時間").Seconds(true).Seconds(false) },
			`{"rules":[{"rule":"pattern","pattern":"` + timePattern + `","message":"提醒時間 格式不正確。"}],"type":"time","name":"reminder_at","label":"提醒時間"}`},
		{"month zh_TW", zh, func(f *Form) *Field { return f.Month("birth_month", "生日月份") },
			`{"type":"select","name":"birth_month","label":"生日月份","options":` + zhMonths + `}`},
		{"month en", "en", func(f *Form) *Field { return f.Month("birth_month", "Birth month").Required() },
			`{"rules":[{"rule":"required","message":"The Birth month field is required."}],"type":"select","name":"birth_month","label":"Birth month","options":` + enMonths + `,"required":true}`},
		{"month own options", zh, func(f *Form) *Field { return f.Month("m", "月").Options(Option{Value: "1", Label: "Jan"}) },
			`{"type":"select","name":"m","label":"月","options":[{"value":"1","label":"Jan"}]}`},
		{"year", zh, func(f *Form) *Field { return f.Year("founded_year", "創立年份") },
			`{"rules":[{"rule":"integer","message":"創立年份 必須是整數。"},{"rule":"min","value":1900,"message":"創立年份 至少 1900。"},{"rule":"max","value":2100,"message":"創立年份 不得超過 2100。"}],"type":"number","name":"founded_year","label":"創立年份","min":1900,"max":2100}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			def, err := c.build(New("x")).schemaFor(render{locale: c.locale})
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(def)
			if string(b) != c.want {
				t.Errorf("\n got %s\nwant %s", b, c.want)
			}
			contract.Assert(t, json.RawMessage(b), "FieldDef")
		})
	}

	t.Run("timezone", func(t *testing.T) {
		got := fieldJSON(t, New("x").Timezone("timezone", "時區"))
		var def struct {
			Type, Name, Label string
			Options           []struct{ Value, Label string }
			Searchable        bool
			Rules             []any
		}
		if err := json.Unmarshal([]byte(got), &def); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(got, `{"type":"select","name":"timezone","label":"時區","options":[{"value":"Africa/Abidjan","label":"Africa/Abidjan"},`) ||
			!strings.HasSuffix(got, `{"value":"UTC","label":"UTC"}],"searchable":true}`) {
			t.Errorf("got %s…%s", got[:120], got[len(got)-80:])
		}
		if len(def.Options) != len(timezoneIDs) || def.Options[0].Value != timezoneIDs[0] || def.Options[len(def.Options)-1].Value != timezoneIDs[len(timezoneIDs)-1] {
			t.Errorf("%d options, first %v, last %v", len(def.Options), def.Options[0], def.Options[len(def.Options)-1])
		}
		for _, o := range def.Options {
			if o.Value != o.Label {
				t.Errorf("option %v", o)
			}
		}
		if !def.Searchable || def.Rules != nil {
			t.Errorf("searchable %v, rules %v", def.Searchable, def.Rules)
		}
		contract.Assert(t, json.RawMessage(got), "FieldDef")
	})

	t.Run("action forms take them", func(t *testing.T) {
		f := New("x")
		f.Month("m", "")
		f.Year("y", "")
		f.Timezone("tz", "")
		f.Rate("r", "")
		f.Slider("s", "")
		f.Time("t", "")
		for _, def := range f.PlainFields(Env{Locale: zh}) {
			contract.Assert(t, def, "PlainFieldDef")
		}
	})
}

func TestNumericPanics(t *testing.T) {
	cases := map[string]struct {
		fn   func(f *Form)
		want string
	}{
		"slider min not below max":    {func(f *Form) { f.Slider("s", "").Max(10).Min(10) }, "brume: A slider needs min below max."},
		"slider max below min":        {func(f *Form) { f.Slider("s", "").Min(5).Max(1) }, "brume: A slider needs min below max."},
		"slider default max at build": {func(f *Form) { fieldJSON(t, f.Slider("s", "").Min(150)) }, "brume: A slider needs min below max."},
		"slider step zero":            {func(f *Form) { f.Slider("s", "").Step(0) }, "brume: Step must be positive."},
		"time pattern":                {func(f *Form) { f.Time("t", "").Pattern(`^x$`, "") }, "brume: A time field has a fixed format."},
		"seconds on text":             {func(f *Form) { f.Text("t", "").Seconds(true) }, "brume: Seconds does not apply to a text field (t)"},
		"uncompiled built-in pattern": {func(f *Form) { f.Text("t", "").compiled(`^nope$`) }, "brume: the built-in pattern ^nope$ of a text field is not compiled (add it to builtinPatterns)"},
		"remote on a radio": {func(f *Form) { f.Radio("r", "").Remote(customersBy(customerRows(), nil), nil) },
			"brume: Remote source requires a form select, multipleSelect, tags, autocomplete or relation (r)."},
		"rate step": {func(f *Form) { f.Rate("r", "").Step(1) }, "brume: Step does not apply to a rate field (r)"},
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
	// A slider's min alone may pass the default max until the schema is built.
	New("x").Slider("s", "").Min(150).Max(200)
}

// TestSliderStepGrid is Review Focus 3: the grid check scales by the fraction digits of min and
// step, so binary float error never decides it.
func TestSliderStepGrid(t *testing.T) {
	grid := []struct {
		value, min, step float64
		on               bool
	}{
		{0.3, 0, 0.1, true},
		{0.35, 0, 0.1, false},
		{0.1 + 0.2, 0, 0.1, true}, // 0.30000000000000004
		{0.7, 0, 0.1, true},
		{1.25, 0.5, 0.25, true},
		{1.3, 0.5, 0.25, false},
		{0.5, 0.5, 0.25, true},
		{20, 0, 5, true},
		{36, 0, 5, false},
		{-5, 0, 5, true},
		{105, 0, 5, true},
		{1e-10, 0, 1, true}, // noise below 5e-10 is forgiven
		{1e-9, 0, 1, false},
		{1.005, 0, 0.005, true},
		{3, 1, 2, true},
		{4, 1, 2, false},
	}
	for _, g := range grid {
		if got := onGrid(g.value, g.min, g.step); got != g.on {
			t.Errorf("onGrid(%v, %v, %v) = %v, want %v", g.value, g.min, g.step, got, g.on)
		}
	}

	f := New("x")
	f.Slider("tenth", "").Max(1).Step(0.1)
	f.Slider("quarter", "").Min(0.5).Max(10).Step(0.25)
	if _, verr := validate(t, f, en(), `{"tenth":0.3,"quarter":"1.25"}`); verr != nil {
		t.Errorf("refused: %v", verr.Errors)
	}
	_, verr := validate(t, f, en(), `{"tenth":"0.35","quarter":1.3}`)
	wantErrors(t, verr, map[string][]string{
		"tenth":   {"Tenth must be a multiple of 0.1 from 0."},
		"quarter": {"Quarter must be a multiple of 0.25 from 0.5."},
	})
	_, verr = validate(t, f, zhTW(), `{"tenth":0.35}`)
	wantErrors(t, verr, map[string][]string{"tenth": {"Tenth 必須是 0.1 的倍數（自 0 起算）。"}})
}

// showcaseSmallFields is the fields-4 item form cut down to the numeric types
// (GridShowcaseController.php:197-205), with a complete valid payload.
func showcaseSmallFields() (*Form, map[string]any) {
	f := New("商品")
	f.Rate("discount_rate", "折扣率").Decimals(2).Min(0).Max(100)
	f.Slider("volume", "音量").Min(0).Max(100).Step(5)
	f.Time("reminder_at", "提醒時間")
	f.Month("birth_month", "生日月份")
	f.Year("founded_year", "創立年份")
	f.Timezone("timezone", "時區")
	return f, map[string]any{
		"discount_rate": "12.5", "volume": 20, "reminder_at": "07:45", "birth_month": "7",
		"founded_year": 1999, "timezone": "Asia/Tokyo",
	}
}

// TestServerCasesSmallFields ports fields-4.spec.ts serverCases (:196-225) for these types: each
// payload is complete and valid but for the named values, and fails on exactly the expected keys.
func TestServerCasesSmallFields(t *testing.T) {
	f, base := showcaseSmallFields()
	raw, _ := json.Marshal(base)
	clean, verr := validate(t, f, zhTW(), string(raw))
	if verr != nil {
		t.Fatalf("base refused: %v", verr.Errors)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	want := source.Record{"discount_rate": "12.50", "volume": int64(20), "reminder_at": "07:45:00", "birth_month": int64(7),
		"founded_year": int64(1999), "timezone": "Asia/Tokyo"}
	if !reflect.DeepEqual(write, want) {
		t.Errorf("base wrote %#v", write)
	}

	cases := []struct {
		label  string
		values map[string]any
		keys   []string
	}{
		{"rate above max", map[string]any{"discount_rate": "101"}, []string{"discount_rate"}},
		{"slider off the grid", map[string]any{"volume": 36}, []string{"volume"}},
		{"slider below min", map[string]any{"volume": -5}, []string{"volume"}},
		{"slider above max", map[string]any{"volume": 105}, []string{"volume"}},
		{"slider text", map[string]any{"volume": "abc"}, []string{"volume"}},
		{"time 24:00", map[string]any{"reminder_at": "24:00"}, []string{"reminder_at"}},
		{"time 9:5", map[string]any{"reminder_at": "9:5"}, []string{"reminder_at"}},
		{"month 13", map[string]any{"birth_month": "13"}, []string{"birth_month"}},
		{"month padded 07", map[string]any{"birth_month": "07"}, []string{"birth_month"}},
		{"year above max", map[string]any{"founded_year": 3000}, []string{"founded_year"}},
		{"unknown time zone", map[string]any{"timezone": "Mars/Base"}, []string{"timezone"}},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			f, base := showcaseSmallFields()
			maps.Copy(base, c.values)
			raw, _ := json.Marshal(base)
			_, verr := validate(t, f, zhTW(), string(raw))
			if verr == nil {
				t.Fatal("accepted")
			}
			keys := slices.Sorted(maps.Keys(verr.Errors))
			if !slices.Equal(keys, c.keys) {
				t.Errorf("keys %v, want %v (%v)", keys, c.keys, verr.Errors)
			}
		})
	}

	// The messages, in rule order: a bad zone gets in and timezone (no bail).
	f, _ = showcaseSmallFields()
	_, verr = validate(t, f, zhTW(), `{"timezone":"Mars/Base","volume":36,"discount_rate":"5.555","reminder_at":"9:5","birth_month":"07","founded_year":3000}`)
	wantErrors(t, verr, map[string][]string{
		"discount_rate": {"折扣率 格式不正確。"},
		"volume":        {"音量 必須是 5 的倍數（自 0 起算）。"},
		"reminder_at":   {"提醒時間 格式不正確。"},
		"birth_month":   {"生日月份 選擇的值無效。"},
		"founded_year":  {"創立年份 不得超過 2100。"},
		"timezone":      {"時區 選擇的值無效。", "時區 必須是有效的時區。"},
	})
	f, _ = showcaseSmallFields()
	_, verr = validate(t, f, en(), `{"timezone":5,"volume":"abc"}`)
	wantErrors(t, verr, map[string][]string{
		"timezone": {"The 時區 field must be a string.", "The selected 時區 is invalid.", "The 時區 field must be a valid timezone."},
		"volume":   {"The 音量 field must be a number."},
	})
}

func TestRateAndSliderFill(t *testing.T) {
	f := New("x")
	f.Rate("rate", "")
	f.Slider("level", "").Step(0.5)
	// "5." passes the strict check with decimals 0, and is stored canonical.
	clean, verr := validate(t, f, en(), `{"rate":"5.","level":"2.5"}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, _ := f.Fill(clean)
	if want := (source.Record{"rate": "5", "level": 2.5}); !reflect.DeepEqual(write, want) {
		t.Errorf("got %#v", write)
	}
	clean, verr = validate(t, f, en(), `{"rate":"  ","level":"  "}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, _ = f.Fill(clean)
	if want := (source.Record{"rate": nil, "level": nil}); !reflect.DeepEqual(write, want) {
		t.Errorf("blank: got %#v", write)
	}
	_, verr = validate(t, f, en(), `{"rate":"5.5"}`)
	wantErrors(t, verr, map[string][]string{"rate": {"The Rate field format is invalid."}})

	// Read back: a rate canonical, a slider a number.
	rec := source.Record{"rate": "12.6", "level": "3"}
	if v, _ := f.fields[0].valueFor(rec); v != "13" {
		t.Errorf("rate read %v", v)
	}
	if v, _ := f.fields[1].valueFor(rec); v != int64(3) {
		t.Errorf("slider read %#v", v)
	}
}

func TestMonthStoresInt(t *testing.T) {
	f := New("x")
	month := f.Month("birth_month", "")
	clean, verr := validate(t, f, en(), `{"birth_month":"7"}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, _ := f.Fill(clean)
	if want := (source.Record{"birth_month": int64(7)}); !reflect.DeepEqual(write, want) {
		t.Errorf("got %#v", write)
	}
	// Fill alone: Month::canonicalInput.
	write, _ = f.Fill(map[string]any{"birth_month": "12"})
	if write["birth_month"] != int64(12) {
		t.Errorf("12: %#v", write)
	}
	write, _ = f.Fill(map[string]any{"birth_month": ""})
	if write["birth_month"] != nil {
		t.Errorf("blank: %#v", write)
	}
	write, _ = f.Fill(map[string]any{"birth_month": "07"})
	if write["birth_month"] != "07" {
		t.Errorf("07: %#v", write)
	}
	for stored, want := range map[any]string{int64(3): "3", "3": "3", "03": "03"} {
		if v, err := month.valueFor(source.Record{"birth_month": stored}); err != nil || v != want {
			t.Errorf("stored %#v read %#v, %v", stored, v, err)
		}
	}
}

func TestTimeStorage(t *testing.T) {
	f := New("x")
	plain := f.Time("reminder_at", "")
	secs := f.Time("alarm", "").Seconds(true)
	clean, verr := validate(t, f, en(), `{"reminder_at":"07:45","alarm":"23:59:30"}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, _ := f.Fill(clean)
	if want := (source.Record{"reminder_at": "07:45:00", "alarm": "23:59:30"}); !reflect.DeepEqual(write, want) {
		t.Errorf("got %#v", write)
	}
	write, _ = f.Fill(map[string]any{"reminder_at": " \t", "alarm": int64(5)})
	if want := (source.Record{"reminder_at": nil, "alarm": int64(5)}); !reflect.DeepEqual(write, want) {
		t.Errorf("direct fill: got %#v", write)
	}
	_, verr = validate(t, f, en(), `{"reminder_at":"7:45","alarm":745}`)
	wantErrors(t, verr, map[string][]string{
		"reminder_at": {"The Reminder At field format is invalid."},
		"alarm":       {"The Alarm field format is invalid.", "The Alarm field must be a string."},
	})

	at := time.Date(2026, 1, 2, 9, 5, 0, 0, time.UTC)
	reads := []struct {
		stored    any
		plain, on any
	}{
		{"09:05:30", "09:05:30", "09:05:30"}, // fields-4.spec.ts:142: kept without Seconds
		{"09:05:00", "09:05", "09:05:00"},
		{"09:05", "09:05", "09:05:00"},
		{"09:05:00.000000", "09:05", "09:05:00"},
		{"09:05:30.5", "09:05:30.5", "09:05:30.5"},
		{at, "09:05", "09:05:00"},
		{[]byte("18:00:00"), "18:00", "18:00:00"},
		{"  ", nil, nil},
		{"later", "later", "later"},
		{int64(900), nil, nil},
		{nil, nil, nil},
	}
	for _, r := range reads {
		rec := source.Record{"reminder_at": r.stored, "alarm": r.stored}
		if v, err := plain.valueFor(rec); err != nil || v != r.plain {
			t.Errorf("%#v read %#v, want %#v", r.stored, v, r.plain)
		}
		if v, err := secs.valueFor(rec); err != nil || v != r.on {
			t.Errorf("%#v with seconds read %#v, want %#v", r.stored, v, r.on)
		}
	}
}

func TestNumericConditionOperands(t *testing.T) {
	// slider is numeric, rate decimal-canonical, time a string: a wrong shape makes the condition
	// hold (fail-open), a right one is compared.
	cases := []struct {
		build func(f *Form)
		cond  Condition
		raw   string
		held  bool
	}{
		{func(f *Form) { f.Slider("ctl", "") }, Eq(Root("ctl"), 20), `{"ctl":"20"}`, true},
		{func(f *Form) { f.Slider("ctl", "") }, Eq(Root("ctl"), 20), `{"ctl":30}`, false},
		{func(f *Form) { f.Rate("ctl", "").Decimals(1) }, Eq(Root("ctl"), "5"), `{"ctl":"5.0"}`, true},
		{func(f *Form) { f.Rate("ctl", "").Decimals(1) }, Eq(Root("ctl"), "5"), `{"ctl":"6"}`, false},
		{func(f *Form) { f.Time("ctl", "") }, Eq(Root("ctl"), "x"), `{"ctl":["x"]}`, true},
	}
	for i, c := range cases {
		f := New("x")
		c.build(f)
		f.Text("note", "").Required().ShowWhen(c.cond)
		_, verr := validate(t, f, en(), c.raw)
		if held := verr != nil && len(verr.Errors["note"]) > 0; held != c.held {
			t.Errorf("case %d: held %v, want %v (%v)", i, held, c.held, verr)
		}
	}
}
