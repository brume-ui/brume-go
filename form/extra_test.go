package form

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/upload"
)

// galleryForm is the workbench 商品 gallery (C§1.2: multipleImage('gallery','相簿')->sortable()
// ->max(8)->extra(fn ($extra) => $extra->url('link','連結'))), plus a time and a read-only note
// in each item.
func galleryForm(rec source.Record) *Form {
	f := New("商品").ForRecord(rec)
	f.MultipleImage("gallery", "相簿").Sortable(true).MaxFiles(8).Extra(func(e *Form) {
		e.URL("link", "連結")
		e.Time("at", "時間")
		e.Text("note", "備註").ReadOnly()
	})
	f.Image("cover", "封面").Extra(func(e *Form) { e.Text("alt", "替代文字").Required() })
	f.MultipleFile("files", "附件")
	return f
}

func TestExtraSchema(t *testing.T) {
	f := New("商品")
	gallery := f.MultipleImage("gallery", "相簿").Sortable(true).MaxFiles(8).Extra(func(e *Form) { e.URL("link", "連結") })
	images := `"accept":["image/jpeg","image/png","image/webp","image/gif"],"maxSize":10485760`
	link := `{"rules":[{"rule":"url","message":"連結 必須是有效的網址。"}],"type":"url","name":"link","label":"連結"}`
	want := `{"defaultValue":[],"rules":[{"rule":"maxFiles","value":8,"message":"相簿 不得超過 8 個項目。"}],` +
		`"type":"upload","name":"gallery","label":"相簿","kind":"image","multiple":true,` + images +
		`,"sortable":true,"maxFiles":8,"extra":[` + link + `]}`
	if got := fieldJSON(t, gallery); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	contract.Assert(t, json.RawMessage(fieldJSON(t, gallery)), "FieldDef")

	// extra comes after readOnly; each child keeps its own rules and default.
	g := New("商品")
	cover := g.Image("cover", "封面").ReadOnly().Extra(func(e *Form) {
		e.URL("link", "連結")
		e.Switch("main", "主圖").Default(true)
	})
	want = `{"type":"upload","name":"cover","label":"封面","kind":"image","multiple":false,` + images + `,"readOnly":true,"extra":[` + link +
		`,{"defaultValue":true,"type":"switch","name":"main","label":"主圖"}]}`
	if got := fieldJSON(t, cover); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	contract.Assert(t, json.RawMessage(fieldJSON(t, cover)), "FieldDef")

	// Children must be flat plain fields.
	bad := map[string]func(e *Form){
		"upload":   func(e *Form) { e.Image("x", "X") },
		"keyValue": func(e *Form) { e.KeyValue("x", "X") },
		"list":     func(e *Form) { e.List("x", "X") },
		"listbox":  func(e *Form) { e.Listbox("x", "X").Options(opts("a")...) },
		"remote":   func(e *Form) { e.Select("x", "X").Remote(customersBy(customerRows(), nil), nil) },
		"dotted":   func(e *Form) { e.Text("a.b", "X") },
		"layout":   func(e *Form) { e.Row(func(r *Form) { r.Text("x", "X") }) },
		"exclude": func(e *Form) {
			e.Select("x", "X").Options(opts("a")...).ExcludeSelectedIn("y")
			e.Select("y", "Y").Options(opts("a")...)
		},
	}
	for name, declare := range bad {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != "brume: Upload extras must be flat non-upload fields." {
					t.Errorf("panic %v", r)
				}
			}()
			New("x").MultipleImage("g", "G").Extra(declare)
		})
	}
	func() {
		defer func() {
			if r := recover(); r != "brume: Extra does not apply to a text field (t)" {
				t.Errorf("panic %v", r)
			}
		}()
		New("x").Text("t", "T").Extra(func(e *Form) { e.Text("a", "A") })
	}()
	// The child form's declaration checks run when Extra is declared: its values are stored.
	for want, declare := range map[string]func(e *Form){
		`brume: password field "secret" needs Hash(...) to store its value`: func(e *Form) { e.Password("secret", "S") },
		"brume: Unknown declaration dependency: missing":                    func(e *Form) { e.Text("a", "A").ShowWhen(Eq(Root("missing"), "1")) },
	} {
		func() {
			defer func() {
				if r := recover(); r != want {
					t.Errorf("got %v, want %q", r, want)
				}
			}()
			New("x").MultipleImage("g", "G").Extra(declare)
		}()
	}
}

func TestSortableFalse(t *testing.T) {
	// Upload::sortable(false) sends "sortable":false (Upload.php:88-93), whether or not it was on.
	f := New("商品")
	g := f.MultipleImage("gallery", "相簿").Sortable(false)
	want := `{"defaultValue":[],"type":"upload","name":"gallery","label":"相簿","kind":"image","multiple":true,` +
		`"accept":["image/jpeg","image/png","image/webp","image/gif"],"maxSize":10485760,"sortable":false}`
	if got := fieldJSON(t, g); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	contract.Assert(t, json.RawMessage(fieldJSON(t, g)), "FieldDef")
	// Without a call there is no key.
	if got := fieldJSON(t, f.MultipleFile("files", "附件")); strings.Contains(got, "sortable") {
		t.Errorf("default %s", got)
	}
}

// storedItems decodes a stored upload column.
func storedItems(t *testing.T, v any) []map[string]any {
	t.Helper()
	s, ok := v.(string)
	if !ok {
		t.Fatalf("stored %#v is not a JSON string", v)
	}
	var items []map[string]any
	if s != "" && s[0] == '{' {
		var one map[string]any
		if err := json.Unmarshal([]byte(s), &one); err != nil {
			t.Fatal(err)
		}
		return []map[string]any{one}
	}
	if err := json.Unmarshal([]byte(s), &items); err != nil {
		t.Fatal(err)
	}
	return items
}

func TestUploadExtraStaysInItem(t *testing.T) {
	k := newUploadKit(t)
	rec := source.Record{"id": int64(5), "gallery": `[{"path":"brume/brume.products/old.png","extra":{"link":"https://a.tw","note":"server"}}]`, "cover": "brume/brume.products/cover.png"}
	k.put(t, "brume/brume.products/old.png")
	k.put(t, "brume/brume.products/cover.png")
	c := upload.Claims{User: "1", Form: "brume.products", Field: "gallery", Record: ptrTo("5")}
	kept := map[string]any{"path": "brume/brume.products/old.png"}
	with := func(item map[string]any, extra any) map[string]any {
		out := map[string]any{"extra": extra}
		for k, v := range item {
			out[k] = v
		}
		return out
	}

	// Each of these is a 422 at its key, and no file moves.
	for key, clean := range map[string]map[string]any{
		"gallery.0.extra":      {"gallery": []any{with(kept, "x")}},
		"gallery.0.extra#":     {"gallery": []any{with(kept, []any{"https://b.tw"})}},
		"gallery.1.extra":      {"gallery": []any{kept, with(kept, 3)}},
		"files.0.extra":        {"files": []any{map[string]any{"token": "t", "extra": map[string]any{"link": "x"}}}},
		"gallery.0.extra.link": {"gallery": []any{with(kept, map[string]any{"link": "not a url"})}},
		"cover.extra":          {"cover": with(map[string]any{"path": "brume/brume.products/cover.png"}, "x")},
	} {
		if key == "files.0.extra" {
			fc := c
			fc.Field = "files"
			tok, _ := k.stage(t, "x", "pdf", fc)
			clean["files"].([]any)[0].(map[string]any)["token"] = tok
		}
		_, err := archive(galleryForm(rec), archiveEnv(k, "5"), clean, nil)
		want := "This file does not belong to this record. Please upload it again."
		if key == "gallery.0.extra.link" {
			want = "The 連結 field must be a valid URL."
		}
		var v *page.ValidationError
		trimmed := strings.TrimRight(key, "#")
		if !errors.As(err, &v) || !reflect.DeepEqual(v.Errors, map[string][]string{trimmed: {want}}) {
			t.Errorf("%s: got %v", key, err)
		}
	}
	if !k.stored(t, "brume/brume.products/old.png") {
		t.Error("kept file deleted by a refused save")
	}

	// An unknown child key is dropped, a read-only child keeps its stored value, and a new
	// file's extra holds only the declared, editable children sent.
	tok, _ := k.stage(t, "x", "png", c)
	cols, err := archive(galleryForm(rec), archiveEnv(k, "5"), map[string]any{"gallery": []any{
		with(kept, map[string]any{"link": "https://b.tw", "note": "forged", "evil": "x"}),
		map[string]any{"token": tok, "extra": map[string]any{"at": "22:00", "note": "forged", "__proto__": "x"}},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := storedItems(t, cols["gallery"])
	if len(items) != 2 || items[0]["path"] != "brume/brume.products/old.png" || !finalPath.MatchString(items[1]["path"].(string)) {
		t.Fatalf("stored %#v", items)
	}
	if want := map[string]any{"link": "https://b.tw", "note": "server"}; !reflect.DeepEqual(items[0]["extra"], want) {
		t.Errorf("kept extra %#v, want %#v", items[0]["extra"], want)
	}
	if want := map[string]any{"at": "22:00:00"}; !reflect.DeepEqual(items[1]["extra"], want) {
		t.Errorf("new extra %#v, want %#v", items[1]["extra"], want)
	}
	for _, it := range items {
		if len(it) != 2 {
			t.Errorf("item keys %#v", it)
		}
	}

	// A stored key no child declares any more (a child removed from the declaration) is dropped
	// when the item is saved; a declared child not sent keeps its stored value.
	stale := source.Record{"id": int64(5), "gallery": `[{"path":"brume/brume.products/old.png","extra":{"link":"https://a.tw","old":"x"}}]`}
	cols, err = archive(galleryForm(stale), archiveEnv(k, "5"), map[string]any{"gallery": []any{kept}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if items := storedItems(t, cols["gallery"]); len(items) != 1 || !reflect.DeepEqual(items[0]["extra"], map[string]any{"link": "https://a.tw"}) {
		t.Errorf("stale key kept: %s", cols["gallery"])
	}

	// A field without extra still stores bare paths (G3 shape); extra: null is not sent.
	fc := c
	fc.Field = "files"
	ftok, _ := k.stage(t, "x", "pdf", fc)
	cols, err = archive(galleryForm(rec), archiveEnv(k, "5"), map[string]any{"files": []any{map[string]any{"token": ftok, "extra": nil}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	if err := json.Unmarshal([]byte(cols["files"].(string)), &paths); err != nil || len(paths) != 1 {
		t.Errorf("files %#v", cols["files"])
	}
}

func TestExtraRoundTrip(t *testing.T) {
	k := newUploadKit(t)
	ctx := t.Context()
	env := archiveEnv(k, "")
	c := upload.Claims{User: "1", Form: "brume.products", Field: "gallery", Mime: "image/png"}
	tok, _ := k.stage(t, "png", "png", c)
	c.Field = "cover"
	ctok, _ := k.stage(t, "png", "png", c)

	// Create: through Validate (trimmed), Archive and Fill.
	f := galleryForm(nil)
	clean, err := f.Validate(ctx, env, decodeValues(t, `{"gallery":[{"token":"`+tok+`","extra":{"link":" https://a.tw ","at":"09:30"}}],`+
		`"cover":{"token":"`+ctok+`","extra":{"alt":"封面圖"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	cols, err := archive(f, env, clean, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := storedItems(t, cols["gallery"])
	if len(items) != 1 || !reflect.DeepEqual(items[0]["extra"], map[string]any{"link": "https://a.tw", "at": "09:30:00"}) {
		t.Fatalf("stored gallery %s", cols["gallery"])
	}
	path := items[0]["path"].(string)
	cover := storedItems(t, cols["cover"])
	if len(cover) != 1 || !reflect.DeepEqual(cover[0]["extra"], map[string]any{"alt": "封面圖"}) {
		t.Fatalf("stored cover %s", cols["cover"])
	}
	coverPath := cover[0]["path"].(string)

	// Hydration: {path, url, extra}, extra always an object of every declared child.
	rec := source.Record{"id": int64(5), "gallery": cols["gallery"], "cover": cols["cover"]}
	env = archiveEnv(k, "5")
	values := func() map[string]any {
		t.Helper()
		pg, err := galleryForm(rec).Envelope(env, "edit")
		if err != nil {
			t.Fatal(err)
		}
		contract.Assert(t, plainJSON(t, map[string]any{"schemaVersion": "0.4.0", "page": pg}), "PageEnvelope")
		return pg["values"].(map[string]any)
	}
	got := values()
	wantGallery := []any{map[string]any{"path": path, "url": "/storage/" + path, "extra": map[string]any{"link": "https://a.tw", "at": "09:30", "note": nil}}}
	if !reflect.DeepEqual(got["gallery"], wantGallery) {
		t.Errorf("gallery %#v\nwant %#v", got["gallery"], wantGallery)
	}
	wantCover := map[string]any{"path": coverPath, "url": "/storage/" + coverPath, "extra": map[string]any{"alt": "封面圖"}}
	if !reflect.DeepEqual(got["cover"], wantCover) {
		t.Errorf("cover %#v", got["cover"])
	}

	// A required child is checked on every save, whatever is stored (FormValidator::validateFields
	// on the item's extra input): a kept cover sent without extra is refused.
	f = galleryForm(rec)
	clean, err = f.Validate(ctx, env, decodeValues(t, `{"cover":{"path":"`+coverPath+`"}}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = archive(f, env, clean, nil)
	var verr *page.ValidationError
	if !errors.As(err, &verr) || !reflect.DeepEqual(verr.Errors, map[string][]string{"cover.extra.alt": {"The 替代文字 field is required."}}) {
		t.Errorf("cover without alt: %v", err)
	}

	// Edit: keep the path, change one child; a child not sent keeps its stored value.
	f = galleryForm(rec)
	clean, err = f.Validate(ctx, env, decodeValues(t, `{"gallery":[{"path":"`+path+`","url":"x","extra":{"link":"https://b.tw"}}],`+
		`"cover":{"path":"`+coverPath+`","extra":{"alt":"封面圖"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if cols, err = archive(f, env, clean, nil); err != nil {
		t.Fatal(err)
	}
	if items = storedItems(t, cols["gallery"]); len(items) != 1 || items[0]["path"] != path ||
		!reflect.DeepEqual(items[0]["extra"], map[string]any{"link": "https://b.tw", "at": "09:30:00"}) {
		t.Errorf("edited gallery %s", cols["gallery"])
	}
	if cover = storedItems(t, cols["cover"]); cover[0]["path"] != coverPath || !reflect.DeepEqual(cover[0]["extra"], map[string]any{"alt": "封面圖"}) {
		t.Errorf("edited cover %s", cols["cover"])
	}
	rec["gallery"], rec["cover"] = cols["gallery"], cols["cover"]
	got = values()
	wantGallery[0].(map[string]any)["extra"] = map[string]any{"link": "https://b.tw", "at": "09:30", "note": nil}
	if !reflect.DeepEqual(got["gallery"], wantGallery) || !reflect.DeepEqual(got["cover"], wantCover) {
		t.Errorf("edited values %#v", got)
	}
	if !k.stored(t, path) || !k.stored(t, coverPath) {
		t.Error("kept files deleted")
	}

	// A path stored before extra was declared (a bare string) reads with an empty-valued extra.
	rec = source.Record{"id": int64(5), "gallery": `["` + path + `"]`, "cover": coverPath}
	got = values()
	if want := []any{map[string]any{"path": path, "url": "/storage/" + path, "extra": map[string]any{"link": nil, "at": nil, "note": nil}}}; !reflect.DeepEqual(got["gallery"], want) {
		t.Errorf("legacy gallery %#v", got["gallery"])
	}
	if want := map[string]any{"path": coverPath, "url": "/storage/" + coverPath, "extra": map[string]any{"alt": nil}}; !reflect.DeepEqual(got["cover"], want) {
		t.Errorf("legacy cover %#v", got["cover"])
	}
}

// An upload extra's value lives in the item's extra object under the child's name: a dotted
// column would be written into an object that is never read back, so it panics (finding 7).
func TestExtraDottedColumnPanics(t *testing.T) {
	want := "brume: Upload extras store their values under their own names: no dotted Column (alt)."
	for name, fn := range map[string]func(f *Form){
		"root": func(f *Form) {
			f.Image("cover", "").Extra(func(e *Form) { e.Text("alt", "").Column("meta.alt") })
		},
		"in a row": func(f *Form) {
			f.Repeater("items", "項目", func(r *Form) {
				r.Image("cover", "").Extra(func(e *Form) { e.Text("alt", "").Column("meta.alt") })
			})
		},
		"in embeds": func(f *Form) {
			f.Embeds("meta", "Meta", func(m *Form) {
				m.Image("cover", "").Extra(func(e *Form) { e.Text("alt", "").Column("x.alt") })
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != want {
					t.Errorf("panic %v, want %q", r, want)
				}
			}()
			fn(New("x"))
		})
	}
}
