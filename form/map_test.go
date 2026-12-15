package form

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// mapJSON is fld's FieldDef on a create page for env's map settings and geocoder URL, encoded.
func mapJSON(t *testing.T, fld *Field, env Env) string {
	t.Helper()
	def, err := fld.schemaFor(render{locale: zh, mapSettings: env.Map, geocodeURL: env.GeocodeURL})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMapSchema(t *testing.T) {
	head := `{"type":"map","name":"place","label":"地點",`
	center := `"center":{"lat":25.0339,"lng":121.5645}`
	tiles := `"tiles":{"url":"https://tile.openstreetmap.org/{z}/{x}/{y}.png","attribution":"© OpenStreetMap contributors","maxZoom":19}`
	geocoder := Env{GeocodeURL: "/admin/_brume/geocode"}
	google := Env{Map: MapSettings{Provider: "google", Google: MapGoogle{Key: "k", MapID: "m"}}}
	cases := []struct {
		name  string
		build func(f *Form) *Field
		env   Env
		want  string
	}{
		{"default leaflet, no geocoder", func(f *Form) *Field { return f.Map("place", "地點", "lat", "lng") }, Env{},
			head + `"provider":"leaflet",` + center + `,"zoom":15,` + tiles + `}`},
		{"leaflet with a geocoder", func(f *Form) *Field { return f.Map("place", "地點", "lat", "lng") }, geocoder,
			head + `"provider":"leaflet",` + center + `,"zoom":15,` + tiles + `,"search":{"url":"/admin/_brume/geocode"}}`},
		{"zoom and center keep their call position", func(f *Form) *Field {
			return f.Map("place", "地點", "lat", "lng").Zoom(12).Center(25, 121).Height(320)
		}, Env{}, head + `"zoom":12,"center":{"lat":25,"lng":121},"height":320,"provider":"leaflet",` + tiles + `}`},
		{"google with key and map id", func(f *Form) *Field { return f.Map("place", "地點", "lat", "lng").Required() }, google,
			`{"rules":[{"rule":"required","message":"地點 為必填。"}],"type":"map","name":"place","label":"地點","required":true,` +
				`"provider":"google",` + center + `,"zoom":15,"google":{"key":"k","mapId":"m"},"search":{}}`},
		{"google without map id or search", func(f *Form) *Field {
			return f.Map("place", "地點", "lat", "lng").WithoutSearch()
		}, Env{Map: MapSettings{Provider: "google", Google: MapGoogle{Key: "k"}}},
			head + `"provider":"google",` + center + `,"zoom":15,"google":{"key":"k"}}`},
		{"field provider over config", func(f *Form) *Field { return f.Map("place", "地點", "lat", "lng").Provider("leaflet") }, google,
			head + `"provider":"leaflet",` + center + `,"zoom":15,` + tiles + `}`},
		{"withoutSearch", func(f *Form) *Field { return f.Map("place", "地點", "lat", "lng").WithoutSearch() }, geocoder,
			head + `"provider":"leaflet",` + center + `,"zoom":15,` + tiles + `}`},
		{"config tiles, center and zoom", func(f *Form) *Field { return f.Map("place", "地點", "lat", "lng") },
			Env{Map: MapSettings{Center: &LatLng{Lat: 22.5, Lng: 120.25}, Zoom: 9, Tiles: MapTiles{URL: "/tiles/{z}/{x}/{y}.png"}}},
			head + `"provider":"leaflet","center":{"lat":22.5,"lng":120.25},"zoom":9,"tiles":{"url":"/tiles/{z}/{x}/{y}.png","attribution":""}}`},
		{"read-only, then the map keys", func(f *Form) *Field {
			return f.Map("place", "地點", "lat", "lng").ReadOnly().Default(map[string]any{"lat": "25.0339000", "lng": 121.5})
		}, Env{}, `{"defaultValue":{"lat":"25.0339","lng":"121.5"},` + head[1:] + `"readOnly":true,"provider":"leaflet",` + center + `,"zoom":15,` + tiles + `}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := mapJSON(t, c.build(New("x")), c.env)
			if got != c.want {
				t.Errorf("\n got %s\nwant %s", got, c.want)
			}
			contract.Assert(t, json.RawMessage(got), "FieldDef")
		})
	}

	t.Run("google without a key", func(t *testing.T) {
		f := New("x")
		f.Map("place", "地點", "lat", "lng")
		_, err := f.Envelope(Env{Locale: zh, SubmitURL: "/x", Map: MapSettings{Provider: "google"}}, "create")
		if err == nil || err.Error() != "brume: The google map provider needs Config.Map.Google.Key." {
			t.Errorf("err %v", err)
		}
	})

	t.Run("envelope", func(t *testing.T) {
		f := New("x")
		f.Map("place", "地點", "lat", "lng")
		rec := source.Record{"id": int64(1), "lat": 25.03390000000001, "lng": "121.5645000"}
		page, err := f.ForRecord(rec).Envelope(Env{Locale: zh, SubmitURL: "/x", GeocodeURL: "/admin/_brume/geocode"}, "edit")
		if err != nil {
			t.Fatal(err)
		}
		assertPage(t, page)
		want := map[string]any{"place": map[string]any{"lat": "25.0339", "lng": "121.5645"}}
		if !reflect.DeepEqual(page["values"], want) {
			t.Errorf("values %#v", page["values"])
		}
	})
}

func TestMapPanics(t *testing.T) {
	center := "brume: Map center must be within latitude ±90 and longitude ±180."
	cases := map[string]struct {
		fn   func(f *Form)
		want string
	}{
		"provider":        {func(f *Form) { f.Map("p", "P", "a", "b").Provider("bing") }, "brume: Map provider must be leaflet or google."},
		"height 159":      {func(f *Form) { f.Map("p", "P", "a", "b").Height(159) }, "brume: Map height must be between 160 and 800."},
		"height 801":      {func(f *Form) { f.Map("p", "P", "a", "b").Height(801) }, "brume: Map height must be between 160 and 800."},
		"editor height":   {func(f *Form) { f.Markdown("m", "M").Height(119) }, "brume: Editor height must be between 120 and 2000."},
		"zoom 0":          {func(f *Form) { f.Map("p", "P", "a", "b").Zoom(0) }, "brume: Map zoom must be between 1 and 20."},
		"zoom 21":         {func(f *Form) { f.Map("p", "P", "a", "b").Zoom(21) }, "brume: Map zoom must be between 1 and 20."},
		"center 91":       {func(f *Form) { f.Map("p", "P", "a", "b").Center(91, 0) }, center},
		"center lng -181": {func(f *Form) { f.Map("p", "P", "a", "b").Center(0, -181) }, center},
		"center NaN":      {func(f *Form) { f.Map("p", "P", "a", "b").Center(math.NaN(), 0) }, center},
		"center Inf":      {func(f *Form) { f.Map("p", "P", "a", "b").Center(0, math.Inf(1)) }, center},
		"attributes":      {func(f *Form) { f.Map("p", "P", "a", "b").Attributes("x") }, "brume: Map fields name their two columns in Form::map()."},
		"rich attributes": {func(f *Form) { f.RichText("r", "R").Attributes("x") }, "brume: Rich text fields store one HTML string and cannot map attributes."},
		"unsafe column":   {func(f *Form) { f.Map("p", "P", "a", "__proto__") }, "brume: Unsafe form path: __proto__"},
		"zoom on text":    {func(f *Form) { f.Text("t", "T").Zoom(3) }, "brume: Zoom does not apply to a text field (t)"},
		"search on text":  {func(f *Form) { f.Text("t", "T").WithoutSearch() }, "brume: WithoutSearch does not apply to a text field (t)"},
		"config provider": {func(f *Form) {
			fld := f.Map("p", "P", "a", "b")
			_, _ = fld.schemaFor(render{locale: zh, mapSettings: MapSettings{Provider: "bing"}})
		}, "brume: Config.Map.Provider must be leaflet or google."},
		"eq on a map": {func(f *Form) {
			f.Map("p", "P", "a", "b")
			f.Text("t", "T").ShowWhen(Eq(Root("p"), "x"))
			f.check(false)
		}, "brume: Only an empty condition can test a map field: p"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if r := panicOf(func() { c.fn(New("x")) }); r != c.want {
				t.Errorf("panic %v, want %q", r, c.want)
			}
		})
	}
	// The bounds themselves are fine.
	f := New("x")
	f.Map("p", "P", "a", "b").Height(160).Height(800).Zoom(1).Zoom(20).Center(-90, 180).Center(90, -180)
	f.Markdown("m", "M").Height(2000)
}

func TestMapValidation(t *testing.T) {
	form := func() *Form {
		f := New("x")
		f.Map("place", "地點", "lat", "lng")
		return f
	}
	shape := "地點 的格式不正確。"
	for _, c := range []struct {
		body string
		want map[string][]string
	}{
		{`{"place":{"lat":"25.1"}}`, map[string][]string{"place.lng": {"請輸入經度"}}},
		{`{"place":{"lng":"121"}}`, map[string][]string{"place.lat": {"請輸入緯度"}}},
		{`{"place":{"lat":"91","lng":"0"}}`, map[string][]string{"place.lat": {"緯度須介於 -90 到 90 之間"}}},
		{`{"place":{"lat":"-90.0000001","lng":"180.0000001"}}`, map[string][]string{
			"place.lat": {"緯度須介於 -90 到 90 之間"}, "place.lng": {"經度須介於 -180 到 180 之間"}}},
		{`{"place":{"lat":"1.12345678","lng":"0"}}`, map[string][]string{"place.lat": {"請輸入小數最多 7 位的數字，例如 25.0339"}}},
		{`{"place":{"lat":"1e2","lng":".5"}}`, map[string][]string{
			"place.lat": {"請輸入小數最多 7 位的數字，例如 25.0339"}, "place.lng": {"請輸入小數最多 7 位的數字，例如 25.0339"}}},
		{`{"place":{"lat":1,"lng":2}}`, map[string][]string{"place.lat": {shape}, "place.lng": {shape}}},
		{`{"place":["1","2"]}`, map[string][]string{"place": {shape}}},
		{`{"place":{"x":"1"}}`, map[string][]string{"place": {shape}}},
		{`{"place":{"lat":"1","lng":"2","x":null}}`, map[string][]string{"place": {shape}}},
		{`{"place":"25,121"}`, map[string][]string{"place": {shape}}},
	} {
		_, verr := validate(t, form(), zhTW(), c.body)
		if verr == nil {
			t.Errorf("%s accepted", c.body)
			continue
		}
		wantErrors(t, verr, c.want)
	}
	_, verr := validate(t, form(), en(), `{"place":{"lat":"x","lng":true}}`)
	wantErrors(t, verr, map[string][]string{
		"place.lat": {"Enter a decimal number with at most 7 decimal places, such as 25.0339"},
		"place.lng": {"地點 is invalid."},
	})

	for _, ok := range []string{
		`{}`, `{"place":null}`, `{"place":{}}`, `{"place":[]}`, `{"place":{"lat":null,"lng":"  "}}`,
		`{"place":{"lat":"+90","lng":"-180"}}`, `{"place":{"lat":"-0","lng":"0.0000000"}}`, `{"place":{"lat":" 25.0339 ","lng":"121.5645"}}`,
	} {
		if _, verr := validate(t, form(), zhTW(), ok); verr != nil {
			t.Errorf("%s refused: %v", ok, verr.Errors)
		}
	}

	// Required: both bounds blank is the one field error, and the bound checks do not run.
	r := New("x")
	r.Map("place", "地點", "lat", "lng").Required()
	r.Map("spot", "位置", "a", "b").Required().Messages(map[string]string{"required": "請選位置"})
	for _, body := range []string{
		`{"place":{"lat":"","lng":""},"spot":{"lat":null}}`,
		`{"place":{"lat":" ","lng":null},"spot":{}}`,
		`{"place":null}`,
	} {
		_, verr = validate(t, r, zhTW(), body)
		wantErrors(t, verr, map[string][]string{"place": {"地點 為必填。"}, "spot": {"請選位置"}})
	}
	_, verr = validate(t, r, zhTW(), `{"place":{"lat":"1"},"spot":{"lat":"1","lng":"2"}}`)
	wantErrors(t, verr, map[string][]string{"place.lng": {"請輸入經度"}})
	// Any error on the field already (a host rule's) keeps the bounds unchecked.
	h := New("x")
	h.Map("place", "地點", "lat", "lng").Rules(func(string, string, any) string { return "不行" })
	_, verr = validate(t, h, zhTW(), `{"place":{"lat":"91","lng":"x"}}`)
	wantErrors(t, verr, map[string][]string{"place": {"不行"}})

	// Not required, both blank saves nulls over a stored point.
	f := New("x").ForRecord(source.Record{"id": int64(1), "lat": "25.0339", "lng": 121.5645})
	f.Map("place", "地點", "lat", "lng")
	clean, verr := validate(t, f, zhTW(), `{"place":{"lat":"","lng":""}}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	if want := (source.Record{"lat": nil, "lng": nil}); !reflect.DeepEqual(write, want) {
		t.Errorf("wrote %#v", write)
	}
	// So does null, and a new record with no point writes nothing.
	clean, _ = validate(t, f, zhTW(), `{"place":null}`)
	if write, _ = f.Fill(clean); !reflect.DeepEqual(write, source.Record{"lat": nil, "lng": nil}) {
		t.Errorf("null wrote %#v", write)
	}
	g := New("x")
	g.Map("place", "地點", "lat", "lng")
	clean, _ = validate(t, g, zhTW(), `{"place":null}`)
	if write, _ = g.Fill(clean); len(write) != 0 {
		t.Errorf("create wrote %#v", write)
	}
}

func TestMapFormatAndNoDirtyWrite(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
		ok   bool
	}{
		{25.03390000000001, "25.0339", true},
		{"+025.033900", "25.0339", true},
		{"-0", "0", true},
		{"-0.0000000", "0", true},
		{"-0.0000001", "-0.0000001", true},
		{"25.0339000", "25.0339", true},
		{[]byte("121.5645000"), "121.5645", true},
		{json.Number("-33.5"), "-33.5", true},
		{int64(121), "121", true},
		{121, "121", true},
		{float32(0.5), "0.5", true},
		{-180.0, "-180", true},
		{"1.0E-7", "0.0000001", true},
		{"1e-8", "0", true},
		{"-1e-8", "0", true},
		{" 25.5 ", "25.5", true},
		{".5", "0.5", true},
		{"5.", "5", true},
		{"25.12345678", "25.1234568", true},
		{"-25.123456749", "-25.1234567", true},
		{"0.00000005", "0.0000001", true},
		{"1e999", "", false},
		{math.Inf(1), "", false},
		{math.NaN(), "", false},
		{"abc", "", false},
		{"", "", false},
		{nil, "", false},
		{true, "", false},
		{"0x1A", "", false},
	} {
		got, ok := FormatCoordinate(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("FormatCoordinate(%#v) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}

	stored := source.Record{"id": int64(1), "lat": 25.03390000000001, "lng": []byte("121.5645000")}
	f := New("x").ForRecord(stored)
	place := f.Map("place", "地點", "lat", "lng")
	v, err := place.valueFor(stored)
	if err != nil {
		t.Fatal(err)
	}
	hydrated := map[string]any{"lat": "25.0339", "lng": "121.5645"}
	if !reflect.DeepEqual(v, hydrated) {
		t.Fatalf("hydrated %#v", v)
	}
	if v, _ := place.valueFor(source.Record{"lat": nil, "lng": ""}); v != nil {
		t.Errorf("an empty point hydrated %#v", v)
	}
	if v, _ := place.valueFor(source.Record{"lat": "1"}); !reflect.DeepEqual(v, map[string]any{"lat": "1", "lng": nil}) {
		t.Errorf("one bound hydrated %#v", v)
	}

	// The hydrated value saved back writes nothing.
	body, _ := json.Marshal(map[string]any{"place": hydrated})
	clean, verr := validate(t, f, zhTW(), string(body))
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	if len(write) != 0 {
		t.Errorf("an unchanged point wrote %#v", write)
	}
	// Only the changed bound is written, canonical.
	for _, c := range []struct {
		body string
		want source.Record
	}{
		{`{"place":{"lat":"+025.033900","lng":"1"}}`, source.Record{"lng": "1"}},
		{`{"place":{"lat":"-0","lng":"121.5645"}}`, source.Record{"lat": "0"}},
		{`{"place":{"lat":"25.0339","lng":"-0.50"}}`, source.Record{"lng": "-0.5"}},
	} {
		clean, verr := validate(t, f, zhTW(), c.body)
		if verr != nil {
			t.Fatal(verr.Errors)
		}
		write, err := f.Fill(clean)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(write, c.want) {
			t.Errorf("%s wrote %#v, want %#v", c.body, write, c.want)
		}
	}
	// A new record writes both bounds.
	g := New("x")
	g.Map("place", "地點", "lat", "lng")
	clean, _ = validate(t, g, zhTW(), `{"place":{"lat":"+025.033900","lng":"-0"}}`)
	if write, _ = g.Fill(clean); !reflect.DeepEqual(write, source.Record{"lat": "25.0339", "lng": "0"}) {
		t.Errorf("create wrote %#v", write)
	}
	// A Value reader is hydrated the same way.
	h := New("x")
	read := h.Map("place", "地點", "lat", "lng").Value(func(source.Record) any {
		return map[string]any{"lat": 1.5, "lng": "002.000"}
	})
	if v, _ := read.valueFor(stored); !reflect.DeepEqual(v, map[string]any{"lat": "1.5", "lng": "2"}) {
		t.Errorf("value reader hydrated %#v", v)
	}
}

func TestMapConditions(t *testing.T) {
	f := New("x")
	f.Map("place", "地點", "lat", "lng")
	f.Text("note", "備註").Required().ShowWhen(Empty(Root("place")))
	for _, c := range []struct {
		body  string
		shown bool
	}{
		{`{}`, true},
		{`{"place":null}`, true},
		{`{"place":{"lat":null,"lng":"  "}}`, true},
		{`{"place":{"lat":"1","lng":null}}`, false},
		{`{"place":{"lat":"1","lng":"2"}}`, false},
	} {
		_, verr := validate(t, f, zhTW(), c.body)
		shown := verr != nil && len(verr.Errors["note"]) > 0
		if shown != c.shown {
			t.Errorf("%s: note shown %v, want %v", c.body, shown, c.shown)
		}
	}
	place := f.root().fields[0]
	for _, c := range []struct {
		v  any
		ok bool
	}{
		{nil, true},
		{map[string]any{"lat": "1", "lng": nil}, true},
		{map[string]any{"lat": "1"}, true},
		{map[string]any{"lat": "1", "x": "2"}, false},
		{map[string]any{"lat": int64(1)}, false},
		{map[string]any{}, false},
		{[]any{"1", "2"}, false},
		{"1", false},
	} {
		if ok, _ := canonical(place, c.v); ok != c.ok {
			t.Errorf("canonical(%#v) = %v, want %v", c.v, ok, c.ok)
		}
	}
}

func TestMapNotPlain(t *testing.T) {
	plain := "brume: action and quick-create forms take flat fields only (no layout, upload, listbox, keyValue, list, dotted name, remote options, ExcludeSelectedIn, relation picker or repeater)"
	f := New("x")
	f.Map("place", "地點", "lat", "lng")
	if r := panicOf(func() { f.PlainFields(Env{Locale: zh}) }); r != plain {
		t.Errorf("plain fields: panic %v", r)
	}
	r := panicOf(func() {
		New("x").Image("photo", "照片").Extra(func(e *Form) { e.Map("place", "地點", "lat", "lng") })
	})
	if s, _ := r.(string); !strings.Contains(s, "Upload extras must be flat non-upload fields.") {
		t.Errorf("extra: panic %v", r)
	}
	if !f.root().fields[0].isLong() {
		t.Error("a map is a long field")
	}
}
