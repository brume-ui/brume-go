package form

import (
	"encoding/json"
	"testing"
)

// TestCanonicalInput: an action form's handler gets each validated value as Field::canonicalInput
// leaves it (Action::validateInput), for every type PlainFields allows. Only color, tel, ip,
// icon, month, slider, time, range and time range have a canonical form; every other value is
// handed over as validated (a decimal unrounded, a datetime with its "T").
func TestCanonicalInput(t *testing.T) {
	cases := []struct {
		name    string
		declare func(f *Form)
		raw     string
		want    string // the canonical values as JSON
	}{
		{"text", func(f *Form) { f.Text("v", "V") }, `{"v":" a "}`, `{"v":"a"}`},
		{"textarea", func(f *Form) { f.Textarea("v", "V") }, `{"v":"a\nb"}`, `{"v":"a\nb"}`},
		{"email", func(f *Form) { f.Email("v", "V") }, `{"v":"a@b.tw"}`, `{"v":"a@b.tw"}`},
		{"url", func(f *Form) { f.URL("v", "V") }, `{"v":"https://b.tw"}`, `{"v":"https://b.tw"}`},
		{"password", func(f *Form) { f.Password("v", "V") }, `{"v":"secret"}`, `{"v":"secret"}`},
		{"hidden", func(f *Form) { f.Hidden("v", "V") }, `{"v":"h"}`, `{"v":"h"}`},
		{"display", func(f *Form) { f.Display("v", "V") }, `{"v":"forged"}`, `{}`},
		{"number", func(f *Form) { f.Number("v", "V") }, `{"v":"3"}`, `{"v":"3"}`},
		{"year", func(f *Form) { f.Year("v", "V") }, `{"v":2026}`, `{"v":2026}`},
		{"decimal", func(f *Form) { f.Decimal("v", "V").Decimals(2) }, `{"v":"1.5"}`, `{"v":"1.5"}`},
		{"currency", func(f *Form) { f.Currency("v", "V") }, `{"v":"2"}`, `{"v":"2"}`},
		{"rate", func(f *Form) { f.Rate("v", "V").Decimals(1) }, `{"v":"4"}`, `{"v":"4"}`},
		{"date", func(f *Form) { f.Date("v", "V") }, `{"v":"2026-12-13"}`, `{"v":"2026-12-13"}`},
		{"datetime", func(f *Form) { f.Datetime("v", "V") }, `{"v":"2026-12-13T10:00"}`, `{"v":"2026-12-13T10:00"}`},
		{"dateRange", func(f *Form) { f.DateRange("v", "V", "a", "b") },
			`{"v":{"start":"2026-01-01","end":"2026-01-02"}}`, `{"v":{"end":"2026-01-02","start":"2026-01-01"}}`},
		{"datetimeRange", func(f *Form) { f.DatetimeRange("v", "V", "a", "b") },
			`{"v":{"start":"2026-01-01T09:00","end":null}}`, `{"v":{"end":null,"start":"2026-01-01T09:00"}}`},
		{"select", func(f *Form) { f.Select("v", "V").Options(opts("a", "b")...) }, `{"v":"a"}`, `{"v":"a"}`},
		{"month", func(f *Form) { f.Month("v", "V") }, `{"v":"7"}`, `{"v":7}`},
		{"month blank", func(f *Form) { f.Month("v", "V") }, `{"v":""}`, `{"v":null}`},
		{"timezone", func(f *Form) { f.Timezone("v", "V") }, `{"v":"Asia/Taipei"}`, `{"v":"Asia/Taipei"}`},
		{"multipleSelect", func(f *Form) { f.MultipleSelect("v", "V").Options(opts("a", "b")...) }, `{"v":["b","a"]}`, `{"v":["b","a"]}`},
		{"radio", func(f *Form) { f.Radio("v", "V").Options(opts("a", "b")...) }, `{"v":"b"}`, `{"v":"b"}`},
		{"checkbox", func(f *Form) { f.Checkbox("v", "V").Options(opts("a", "b")...) }, `{"v":["a"]}`, `{"v":["a"]}`},
		{"switch", func(f *Form) { f.Switch("v", "V") }, `{"v":true}`, `{"v":true}`},
		{"tags", func(f *Form) { f.Tags("v", "V") }, `{"v":["x","y"]}`, `{"v":["x","y"]}`},
		{"mobile", func(f *Form) { f.Mobile("v", "V") }, `{"v":"0912345678"}`, `{"v":"0912345678"}`},
		{"autocomplete", func(f *Form) { f.Autocomplete("v", "V").Suggestions("a") }, `{"v":"free"}`, `{"v":"free"}`},
		{"color", func(f *Form) { f.Color("v", "V") }, `{"v":"#ABC"}`, `{"v":"#aabbcc"}`},
		{"color blank", func(f *Form) { f.Color("v", "V") }, `{"v":" "}`, `{"v":null}`},
		{"tel", func(f *Form) { f.Tel("v", "V") }, `{"v":" 02-1234-5678 "}`, `{"v":"02-1234-5678"}`},
		{"ip", func(f *Form) { f.Ip("v", "V") }, `{"v":"10.0.0.1"}`, `{"v":"10.0.0.1"}`},
		{"ip blank", func(f *Form) { f.Ip("v", "V") }, `{"v":"　"}`, `{"v":null}`},
		{"icon", func(f *Form) { f.Icon("v", "V") }, `{"v":"user-round"}`, `{"v":"user-round"}`},
		{"icon blank", func(f *Form) { f.Icon("v", "V") }, `{"v":"  "}`, `{"v":null}`},
		{"slider", func(f *Form) { f.Slider("v", "V") }, `{"v":"50"}`, `{"v":50}`},
		{"slider fraction", func(f *Form) { f.Slider("v", "V").Step(0.5) }, `{"v":"2.5"}`, `{"v":2.5}`},
		{"time", func(f *Form) { f.Time("v", "V") }, `{"v":"22:00"}`, `{"v":"22:00:00"}`},
		{"time blank", func(f *Form) { f.Time("v", "V") }, `{"v":""}`, `{"v":null}`},
		{"range", func(f *Form) { f.Range("v", "V", "a", "b").Decimals(2) },
			`{"v":{"start":"1.5","end":"2"}}`, `{"v":{"end":"2.00","start":"1.50"}}`},
		{"range blank bound", func(f *Form) { f.Range("v", "V", "a", "b").Decimals(2) },
			`{"v":{"start":"","end":"3"}}`, `{"v":{"end":"3.00","start":null}}`},
		{"timeRange", func(f *Form) { f.TimeRange("v", "V", "a", "b") },
			`{"v":{"start":"22:00","end":"06:00:30"}}`, `{"v":{"end":"06:00:30","start":"22:00:00"}}`},
	}
	seen := map[string]bool{}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := New("x")
			c.declare(f)
			f.PlainFields(Env{}) // an action form takes it
			seen[f.fields[0].typ] = true
			clean, verr := validate(t, f, zhTW(), c.raw)
			if verr != nil {
				t.Fatalf("refused: %v", verr.Errors)
			}
			got, err := json.Marshal(f.CanonicalInput(clean))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
	for _, typ := range plainTypes {
		if !seen[typ] {
			t.Errorf("no case for %s", typ)
		}
	}
}
