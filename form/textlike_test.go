package form

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// The patterns as they appear in the encoded JSON (backslashes doubled; non-ASCII as is, the way
// encoding/json writes every label).
const (
	colorPatternJSON = `^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`
	alphaPatternJSON = `^#(?:[0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`
	telPatternJSON   = `^(?:\\+886[- ]?|\\(?0)[0-9]{1,3}\\)?[- ]?[0-9]{2,4}[- ]?[0-9]{3,4}(?:(?:#| ?ext\\.? ?| ?分機 ?| ?轉 ?)[0-9]{1,6})?$`
	iconPatternJSON  = `^[a-z0-9]+(?:-[a-z0-9]+)*$`
)

func TestTextLikeSchemas(t *testing.T) {
	colorRule := func(label, pattern string) string {
		return `{"rule":"pattern","pattern":"` + pattern + `","message":"` + label + ` 格式不正確。"}`
	}
	iconRules := colorRule("圖示", iconPatternJSON) + `,{"rule":"maxLength","value":64,"message":"圖示 不得超過 64 個字元。"}`
	cases := []struct {
		name  string
		build func(f *Form) *Field
		want  string
	}{
		{"color", func(f *Form) *Field { return f.Color("tint", "顏色") },
			`{"rules":[` + colorRule("顏色", colorPatternJSON) + `],"type":"color","name":"tint","label":"顏色"}`},
		{"color alpha on then off", func(f *Form) *Field { return f.Color("tint", "顏色").Alpha(true).Alpha(false) },
			`{"rules":[` + colorRule("顏色", colorPatternJSON) + `],"type":"color","name":"tint","label":"顏色"}`},
		{"color swatches", func(f *Form) *Field { return f.Color("tint", "顏色").Swatches("F00", " #00FF00 ", "#abcdef") },
			`{"rules":[` + colorRule("顏色", colorPatternJSON) + `],"type":"color","name":"tint","label":"顏色","swatches":["#ff0000","#00ff00","#abcdef"]}`},
		// Swatches before Alpha is fine: the alpha check runs when the schema is built.
		{"color alpha swatches", func(f *Form) *Field {
			return f.Color("tint", "顏色").Swatches("#F008", "#00ff0080").Required().Alpha(true)
		},
			`{"rules":[{"rule":"required","message":"顏色 為必填。"},` + colorRule("顏色", alphaPatternJSON) + `],"type":"color","name":"tint","label":"顏色","swatches":["#ff000088","#00ff0080"],"required":true,"alpha":true}`},
		{"color default as declared", func(f *Form) *Field { return f.Color("tint", "顏色").Default("F00") },
			`{"defaultValue":"F00","rules":[` + colorRule("顏色", colorPatternJSON) + `],"type":"color","name":"tint","label":"顏色"}`},
		{"tel", func(f *Form) *Field { return f.Tel("phone", "電話") },
			`{"rules":[` + colorRule("電話", telPatternJSON) + `],"type":"tel","name":"phone","label":"電話"}`},
		{"tel own pattern", func(f *Form) *Field { return f.Tel("phone", "電話").Pattern(`^[0-9]+$`, "只能是數字") },
			`{"rules":[{"rule":"pattern","pattern":"^[0-9]+$","message":"只能是數字"}],"type":"tel","name":"phone","label":"電話"}`},
		{"mobile", func(f *Form) *Field { return f.Mobile("cell", "手機").Required() },
			`{"rules":[{"rule":"required","message":"手機 為必填。"},` + colorRule("手機", `^09[0-9]{8}$`) + `],"type":"mobile","name":"cell","label":"手機","required":true}`},
		{"ip", func(f *Form) *Field { return f.Ip("addr", "IP") }, `{"type":"ip","name":"addr","label":"IP"}`},
		{"ip v4 then v6 in place", func(f *Form) *Field { return f.Ip("addr", "IP").V4().Help("說明").V6() },
			`{"type":"ip","name":"addr","label":"IP","version":6,"help":"說明"}`},
		{"ip required, length rule only", func(f *Form) *Field { return f.Ip("addr", "IP").Required().MaxLength(45) },
			`{"rules":[{"rule":"required","message":"IP 為必填。"},{"rule":"maxLength","value":45,"message":"IP 不得超過 45 個字元。"}],"type":"ip","name":"addr","label":"IP","required":true}`},
		{"icon", func(f *Form) *Field { return f.Icon("icon", "圖示") },
			`{"rules":[` + iconRules + `],"type":"icon","name":"icon","label":"圖示"}`},
		{"icon list", func(f *Form) *Field { return f.Icon("icon", "圖示").Icons("house", "user-round", "a1") },
			`{"rules":[` + iconRules + `],"type":"icon","name":"icon","label":"圖示","icons":["house","user-round","a1"]}`},
		{"autocomplete none", func(f *Form) *Field { return f.Autocomplete("city", "城市") },
			`{"type":"autocomplete","name":"city","label":"城市"}`},
		{"autocomplete static, options last", func(f *Form) *Field {
			return f.Autocomplete("city", "城市").Suggestions("台北", "台中").Required().MinLength(2).MaxLength(20)
		},
			`{"rules":[{"rule":"required","message":"城市 為必填。"},{"rule":"minLength","value":2,"message":"城市 至少 2 個字元。"},{"rule":"maxLength","value":20,"message":"城市 不得超過 20 個字元。"}],"type":"autocomplete","name":"city","label":"城市","required":true,"minLength":2,"maxLength":20,"options":["台北","台中"]}`},
		{"autocomplete options after readOnly", func(f *Form) *Field {
			return f.Autocomplete("city", "城市").Suggestions().ReadOnly()
		},
			`{"type":"autocomplete","name":"city","label":"城市","readOnly":true,"options":[]}`},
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

	t.Run("autocomplete remote first", func(t *testing.T) {
		f := New("x")
		f.Text("region", "地區")
		fld := f.Autocomplete("customer", "客戶").Remote(customersBy(customerRows(), nil), map[string]string{"region": "region"}).Default("Ann").Placeholder("輸入")
		def, err := fld.schemaFor(zh, nil, false, optionsURL)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(def)
		want := `{"remote":{"url":"/admin/orders/_brume/form-options?field=customer","dependsOn":{"region":{"scope":"root","path":"region"}}},"defaultValue":"Ann","type":"autocomplete","name":"customer","label":"客戶","placeholder":"輸入"}`
		if string(b) != want {
			t.Errorf("\n got %s\nwant %s", b, want)
		}
		contract.Assert(t, json.RawMessage(b), "FieldDef")
	})

	t.Run("action forms take them", func(t *testing.T) {
		f := New("x")
		f.Color("tint", "")
		f.Tel("phone", "")
		f.Mobile("cell", "")
		f.Ip("addr", "")
		f.Icon("icon", "")
		f.Autocomplete("city", "城市").Suggestions("台北")
		for _, def := range f.PlainFields(Env{Locale: zh}) {
			contract.Assert(t, def, "PlainFieldDef")
		}
	})
}

func TestTextLikePanics(t *testing.T) {
	src := customersBy(customerRows(), nil)
	many := func(n int, s string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = s
		}
		return out
	}
	cases := map[string]struct {
		fn   func(f *Form)
		want string
	}{
		"25 swatches":              {func(f *Form) { f.Color("c", "").Swatches(many(25, "#fff")...) }, "brume: A colour field takes at most 24 swatches."},
		"bad swatch":               {func(f *Form) { f.Color("c", "").Swatches("#fff", "red") }, "brume: Invalid colour swatch."},
		"5-digit swatch":           {func(f *Form) { f.Color("c", "").Swatches("#fffff") }, "brume: Invalid colour swatch."},
		"alpha swatch, no alpha":   {func(f *Form) { fieldJSON(t, f.Color("c", "").Swatches("#ff000080")) }, "brume: Alpha swatches need alpha() on the colour field."},
		"alpha swatch, alpha off":  {func(f *Form) { fieldJSON(t, f.Color("c", "").Alpha(true).Swatches("#F008").Alpha(false)) }, "brume: Alpha swatches need alpha() on the colour field."},
		"color pattern":            {func(f *Form) { f.Color("c", "").Pattern(`^x$`, "") }, "brume: A colour field has a fixed format; use alpha() to allow transparency."},
		"201 icons":                {func(f *Form) { f.Icon("i", "").Icons(many(201, "house")...) }, "brume: An icon field takes at most 200 icons."},
		"icon name case":           {func(f *Form) { f.Icon("i", "").Icons("House") }, "brume: Icon names are kebab-case lucide names of at most 64 characters."},
		"icon name dashes":         {func(f *Form) { f.Icon("i", "").Icons("a--b") }, "brume: Icon names are kebab-case lucide names of at most 64 characters."},
		"icon name 65":             {func(f *Form) { f.Icon("i", "").Icons(strings.Repeat("a", 65)) }, "brume: Icon names are kebab-case lucide names of at most 64 characters."},
		"icon pattern":             {func(f *Form) { f.Icon("i", "").Pattern(`^x$`, "") }, "brume: An icon field has a fixed name format; use icons() to restrict the choice."},
		"suggestions after remote": {func(f *Form) { f.Autocomplete("a", "A").Remote(src, nil).Suggestions("x") }, "brume: Remote suggestions cannot also declare static ones."},
		"remote after suggestions": {func(f *Form) { f.Autocomplete("a", "A").Suggestions().Remote(src, nil) }, "brume: Static suggestions cannot also declare a remote source."},
		"501 suggestions":          {func(f *Form) { f.Autocomplete("a", "A").Suggestions(many(501, "x")...) }, "brume: Autocomplete takes at most 500 string suggestions."},
		"autocomplete label":       {func(f *Form) { f.Autocomplete("a", "") }, "brume: an autocomplete field needs a label (a)"},
		"alpha on text":            {func(f *Form) { f.Text("a", "").Alpha(true) }, "brume: Alpha does not apply to a text field (a)"},
		"swatches on tel":          {func(f *Form) { f.Tel("a", "").Swatches() }, "brume: Swatches does not apply to a tel field (a)"},
		"v4 on text":               {func(f *Form) { f.Text("a", "").V4() }, "brume: V4 does not apply to a text field (a)"},
		"v6 on mobile":             {func(f *Form) { f.Mobile("a", "").V6() }, "brume: V6 does not apply to a mobile field (a)"},
		"icons on text":            {func(f *Form) { f.Text("a", "").Icons("x") }, "brume: Icons does not apply to a text field (a)"},
		"suggestions on tags":      {func(f *Form) { f.Tags("a", "").Suggestions("x") }, "brume: Suggestions does not apply to a tags field (a)"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				r := recover()
				if r == nil {
					t.Fatalf("no panic")
				}
				if r != c.want {
					t.Errorf("panic %v, want %q", r, c.want)
				}
			}()
			c.fn(New("x"))
		})
	}
	// 24 swatches and 200 icons are fine.
	New("x").Color("c", "").Swatches(many(24, "#fff")...)
	New("x").Icon("i", "").Icons(many(200, strings.Repeat("a", 64))...)
	New("x").Autocomplete("a", "A").Suggestions(many(500, "x")...)
}

func TestColorFill(t *testing.T) {
	f := New("x")
	f.Color("plain", "")
	f.Color("clear", "").Alpha(true)
	f.Color("blank", "")
	f.Color("short", "")
	clean, verr := validate(t, f, en(), `{"plain":"#ABC","clear":"#ABCD","blank":"   ","short":"#A1B2C3"}`)
	if verr != nil {
		t.Fatal(verr)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	want := source.Record{"plain": "#aabbcc", "clear": "#aabbccdd", "blank": nil, "short": "#a1b2c3"}
	if !reflect.DeepEqual(write, want) {
		t.Errorf("got %v, want %v", write, want)
	}

	// Fill on its own canonicalises as Color::canonicalInput: PHP trim, a required #.
	write, err = f.Fill(map[string]any{"plain": " #FfF \n", "clear": "\t", "blank": "abc", "short": int64(5)})
	if err != nil {
		t.Fatal(err)
	}
	want = source.Record{"plain": "#ffffff", "clear": nil, "blank": nil, "short": int64(5)}
	if !reflect.DeepEqual(write, want) {
		t.Errorf("direct fill: got %v, want %v", write, want)
	}

	// The stored value is shown as stored.
	if v, _ := f.fields[0].valueFor(source.Record{"plain": "#ABC"}); v != "#ABC" {
		t.Errorf("hydrated %v", v)
	}

	// Alpha forms are refused without Alpha; anything else is a format error.
	_, verr = validate(t, f, en(), `{"plain":"#ABCD","clear":"#12345","short":"red"}`)
	wantErrors(t, verr, map[string][]string{
		"plain": {"The Plain field format is invalid."},
		"clear": {"The Clear field format is invalid."},
		"short": {"The Short field format is invalid."},
	})
}

func TestTelMobileValidateAndFill(t *testing.T) {
	f := New("x")
	f.Tel("phone", "")
	f.Mobile("cell", "")
	clean, verr := validate(t, f, en(), `{"phone":" (02) 2345-6789 分機 123 ","cell":"0912345678"}`)
	if verr != nil {
		t.Fatal(verr)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	if want := (source.Record{"phone": "(02) 2345-6789 分機 123", "cell": "0912345678"}); !reflect.DeepEqual(write, want) {
		t.Errorf("got %v", write)
	}
	// Tel trims with PHP trim only: U+3000 stays.
	write, _ = f.Fill(map[string]any{"phone": "\u3000+886 2 2345 6789 ", "cell": " "})
	if want := (source.Record{"phone": "\u3000+886 2 2345 6789", "cell": " "}); !reflect.DeepEqual(write, want) {
		t.Errorf("direct fill: got %q", write)
	}
	_, verr = validate(t, f, en(), `{"phone":"12345","cell":"912345678"}`)
	wantErrors(t, verr, map[string][]string{
		"phone": {"The Phone field format is invalid."},
		"cell":  {"The Cell field format is invalid."},
	})
}

func TestIPMatchesFilterVar(t *testing.T) {
	newForm := func() *Form {
		f := New("x")
		f.Ip("addr", "")
		f.Ip("v4", "").V4()
		f.Ip("v6", "").V6()
		f.Ip("own", "").Messages(map[string]string{"ip": ":attribute 不是 IP"})
		return f
	}
	for _, bad := range []string{"010.0.0.1", "fe80::1%eth0", "[::1]", "10.0.0.1:80", "10.0.0.0/8", "1.2.3", "256.0.0.1", "::1::", "localhost"} {
		_, verr := validate(t, newForm(), en(), `{"addr":`+quote(bad)+`}`)
		wantErrors(t, verr, map[string][]string{"addr": {"The Addr field must be a valid IP address."}})
	}
	for _, good := range []string{"::ffff:1.2.3.4", "10.0.0.1", "0.0.0.0", "::", "::1", "2001:db8::8a2e:370:7334", "FE80::1"} {
		if _, verr := validate(t, newForm(), en(), `{"addr":`+quote(good)+`}`); verr != nil {
			t.Errorf("%s refused: %v", good, verr.Errors)
		}
	}

	_, verr := validate(t, newForm(), en(), `{"v4":"::1","v6":"1.2.3.4","own":"x"}`)
	wantErrors(t, verr, map[string][]string{
		"v4":  {"The V4 field must be a valid IPv4 address."},
		"v6":  {"The V6 field must be a valid IPv6 address."},
		"own": {"Own 不是 IP"},
	})
	// A value that is not a string gets the catalog line, not the field's own.
	_, verr = validate(t, newForm(), zhTW(), `{"own":5,"v6":true}`)
	wantErrors(t, verr, map[string][]string{
		"own": {"Own 必須是有效的 IP 位址。"},
		"v6":  {"V6 必須是有效的 IPv6 位址。"},
	})

	// Blank is null; a valid address is stored trimmed.
	f := newForm()
	clean, verr := validate(t, f, en(), `{"addr":"  ","v4":" 10.0.0.1 "}`)
	if verr != nil {
		t.Fatal(verr)
	}
	write, _ := f.Fill(clean)
	if want := (source.Record{"addr": nil, "v4": "10.0.0.1"}); !reflect.DeepEqual(write, want) {
		t.Errorf("got %v", write)
	}
	write, _ = f.Fill(map[string]any{"addr": "\u00a0::1\u3000", "v4": "\ufeff"})
	if want := (source.Record{"addr": "::1", "v4": nil}); !reflect.DeepEqual(write, want) {
		t.Errorf("direct fill: got %q", write)
	}
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestIconAndTimeFidelity(t *testing.T) {
	f := New("x")
	icon := f.Icon("icon", "")
	limited := f.Icon("limited", "").Icons("house", "user")
	rec := source.Record{"icon": "zzz-not-real", "limited": "zzz-not-real"}
	for _, fld := range []*Field{icon, limited} {
		if v, err := fld.valueFor(rec); err != nil || v != "zzz-not-real" {
			t.Errorf("%s hydrated %v, %v", fld.name, v, err)
		}
	}
	// An unknown name is kept unless Icons restricts the choice.
	clean, verr := validate(t, f, en(), `{"icon":"zzz-not-real","limited":"house"}`)
	if verr != nil {
		t.Fatal(verr)
	}
	write, _ := f.Fill(clean)
	if want := (source.Record{"icon": "zzz-not-real", "limited": "house"}); !reflect.DeepEqual(write, want) {
		t.Errorf("got %v", write)
	}
	_, verr = validate(t, f, en(), `{"icon":"Not_Kebab","limited":"zzz-not-real"}`)
	wantErrors(t, verr, map[string][]string{
		"icon":    {"The Icon field format is invalid."},
		"limited": {"The selected Limited is invalid."},
	})
	long := strings.Repeat("a", 65)
	_, verr = validate(t, f, en(), `{"icon":"`+long+`","limited":5}`)
	wantErrors(t, verr, map[string][]string{
		"icon":    {"The Icon field must not be greater than 64 characters."},
		"limited": {"The Limited field must be a string.", "The selected Limited is invalid."},
	})
	write, _ = f.Fill(map[string]any{"icon": " \t", "limited": "\u3000"})
	if want := (source.Record{"icon": nil, "limited": "\u3000"}); !reflect.DeepEqual(write, want) {
		t.Errorf("direct fill: got %q", write)
	}
}

func TestAutocompleteNoInRule(t *testing.T) {
	f := New("x")
	f.Autocomplete("city", "城市").Suggestions("台北", "台中").Required()
	f.Autocomplete("customer", "客戶").Remote(customersBy(customerRows(), nil), nil)
	clean, verr := validate(t, f, en(), `{"city":"高雄","customer":"Nobody"}`)
	if verr != nil {
		t.Fatal(verr)
	}
	if err := f.CheckEligibility(context.Background(), remoteEnv(), clean); err != nil {
		t.Fatalf("eligibility: %v", err)
	}
	write, _ := f.Fill(clean)
	if want := (source.Record{"city": "高雄", "customer": "Nobody"}); !reflect.DeepEqual(write, want) {
		t.Errorf("got %v", write)
	}

	// Its remote source answers the options endpoint as a select's does.
	q := map[string][]string{"field": {"customer"}, "q": {"Ann"}}
	res, err := f.RemoteOptions(context.Background(), remoteEnv(), q)
	if err != nil {
		t.Fatal(err)
	}
	if data := res["data"].([]map[string]any); len(data) != 2 || data[0]["label"] != "Ann" {
		t.Errorf("options %v", res)
	}
}

func TestTextLikeConditionsNeedStrings(t *testing.T) {
	// A non-string value of a string-typed controller does not read as a value: the condition
	// holds (fail-open), so the gated field is active.
	for _, typ := range []string{"color", "tel", "mobile", "ip", "icon", "autocomplete"} {
		t.Run(typ, func(t *testing.T) {
			f := New("x")
			f.add(newField(typ, "ctl", "Ctl"))
			f.Text("note", "").Required().ShowWhen(Eq(Root("ctl"), "x"))
			_, verr := validate(t, f, en(), `{"ctl":["x"]}`)
			if verr == nil || len(verr.Errors["note"]) == 0 {
				t.Errorf("note not required: %v", verr)
			}
		})
	}
}
