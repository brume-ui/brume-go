package form

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

var (
	testScript  = regexp.MustCompile(`(?is)<script\b.*?</script>`)
	testOnerror = regexp.MustCompile(`(?i)\s+onerror=("[^"]*"|'[^']*'|[^\s>]*)`)
)

// testSanitize drops scripts and onerror attributes; everything else is kept as written.
func testSanitize(html string) string {
	return testOnerror.ReplaceAllString(testScript.ReplaceAllString(html, ""), "")
}

func richEnv(locale string) Env {
	return Env{Locale: locale, SubmitURL: "/admin/posts", FormID: "brume.posts", Sanitize: testSanitize}
}

func nestedDivs(n int) string {
	return strings.Repeat("<div>", n) + "x" + strings.Repeat("</div>", n)
}

func TestRichTextSchema(t *testing.T) {
	images := `"images":{"accept":["image/jpeg","image/png","image/gif","image/webp"],"maxSize":10485760}`
	cases := []struct {
		name  string
		build func(f *Form) *Field
		want  string
	}{
		{"default", func(f *Form) *Field { return f.RichText("body", "內容") },
			`{"type":"richText","name":"body","label":"內容",` + images + `}`},
		{"without images, height", func(f *Form) *Field { return f.RichText("body", "內容").WithoutImages().Height(520) },
			`{"type":"richText","name":"body","label":"內容","height":520}`},
		{"content css", func(f *Form) *Field {
			return f.RichText("body", "內容").ContentCSS(" /css/a.css ", "", "https://x/b.css")
		},
			`{"type":"richText","name":"body","label":"內容","contentCss":["/css/a.css","https://x/b.css"],` + images + `}`},
		{"content css blank", func(f *Form) *Field { return f.RichText("body", "內容").ContentCSS("a.css").ContentCSS(" ", "") },
			`{"type":"richText","name":"body","label":"內容",` + images + `}`},
		{"protocol-relative and relative css", func(f *Form) *Field {
			return f.RichText("body", "內容").ContentCSS("//cdn/x.css", "css/y.css", "HTTP://z/c.css")
		},
			`{"type":"richText","name":"body","label":"內容","contentCss":["//cdn/x.css","css/y.css","HTTP://z/c.css"],` + images + `}`},
		{"required, read-only", func(f *Form) *Field { return f.RichText("body", "內容").Required().Height(300).ReadOnly() },
			`{"type":"richText","name":"body","label":"內容","required":true,"height":300,"readOnly":true,` + images + `}`},
		{"required", func(f *Form) *Field { return f.RichText("body", "內容").Required().Accept("image/png").MaxSize(1024) },
			`{"rules":[{"rule":"required","message":"內容 為必填。"}],"type":"richText","name":"body","label":"內容","required":true,"images":{"accept":["image/png"],"maxSize":1048576}}`},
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

	t.Run("editor images", func(t *testing.T) {
		fld := New("x").RichText("body", "")
		on, accept, maxBytes, dir := fld.EditorImages()
		if !on || dir != "" || maxBytes != 10485760 || !reflect.DeepEqual(accept, []string{"image/jpeg", "image/png", "image/gif", "image/webp"}) {
			t.Errorf("default %v %v %v %q", on, accept, maxBytes, dir)
		}
		if got := fld.imageDirFor("brume.posts"); got != "brume/brume.posts/editor" {
			t.Errorf("default dir %q", got)
		}
	})

	t.Run("form id needed", func(t *testing.T) {
		f := New("x")
		f.RichText("body", "")
		defer func() {
			want := "brume: Configure Env.FormID with a stable identity before using uploads or editor images (or call WithoutImages() on the editor)."
			if r := recover(); r != want {
				t.Errorf("panic %v, want %q", r, want)
			}
		}()
		env := richEnv(zh)
		env.FormID = ""
		_, _ = f.Envelope(env, "create")
	})

	t.Run("envelope", func(t *testing.T) {
		f := New("x")
		f.RichText("body", "").Default(`<p onerror="x">hi</p><script>alert(1)</script>`)
		f.RichText("notes", "").WithoutImages()
		page, err := f.Envelope(richEnv(zh), "create")
		if err != nil {
			t.Fatal(err)
		}
		contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": page}, "PageEnvelope")
		if v := page["values"].(map[string]any)["body"]; v != "<p>hi</p>" {
			t.Errorf("default value %q", v)
		}
		b, _ := json.Marshal(page)
		if bytes.Contains(b, []byte("alert")) || bytes.Contains(b, []byte("onerror")) {
			t.Errorf("unsanitised default in the page: %s", b)
		}
		// Without images, no form id is needed.
		g := New("x")
		g.RichText("body", "").WithoutImages()
		env := richEnv(zh)
		env.FormID = ""
		if _, err := g.Envelope(env, "create"); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRichTextPanics(t *testing.T) {
	cases := map[string]struct {
		fn   func(f *Form)
		want string
	}{
		"javascript css":    {func(f *Form) { f.RichText("r", "").ContentCSS("javascript:x") }, "brume: RichText::contentCss 的網址「javascript:x」用了不允許的協定：只能是 http、https 或相對網址。"},
		"spaced javascript": {func(f *Form) { f.RichText("r", "").ContentCSS(" java\tscript:x") }, "brume: RichText::contentCss 的網址「java\tscript:x」用了不允許的協定：只能是 http、https 或相對網址。"},
		"mailto css":        {func(f *Form) { f.RichText("r", "").ContentCSS("mailto:a@b") }, "brume: RichText::contentCss 的網址「mailto:a@b」用了不允許的協定：只能是 http、https 或相對網址。"},
		"tel css":           {func(f *Form) { f.RichText("r", "").ContentCSS("TEL:1") }, "brume: RichText::contentCss 的網址「TEL:1」用了不允許的協定：只能是 http、https 或相對網址。"},
		"data css":          {func(f *Form) { f.RichText("r", "").ContentCSS("/ok.css", "data:text/css,x") }, "brume: RichText::contentCss 的網址「data:text/css,x」用了不允許的協定：只能是 http、https 或相對網址。"},
		"height 2001":       {func(f *Form) { f.RichText("r", "").Height(2001) }, "brume: Editor height must be between 120 and 2000."},
		"height 119":        {func(f *Form) { f.RichText("r", "").Height(119) }, "brume: Editor height must be between 120 and 2000."},
		"attributes":        {func(f *Form) { f.RichText("r", "").Attributes("a", "b") }, "brume: Rich text fields store one HTML string and cannot map attributes."},
		"attributes text":   {func(f *Form) { f.Text("t", "").Attributes("a") }, "brume: Attributes does not apply to a text field (t)"},
		"css on markdown":   {func(f *Form) { f.Markdown("m", "").ContentCSS("/a.css") }, "brume: ContentCSS does not apply to a markdown field (m)"},
		"images on rich":    {func(f *Form) { f.RichText("r", "").Images() }, "brume: Images does not apply to a richText field (r)"},
		"accept none":       {func(f *Form) { f.RichText("r", "").Accept() }, "brume: Editor image types cannot be empty; use withoutImages() to disable images."},
		"directory dots":    {func(f *Form) { f.RichText("r", "").ImageDirectory("../x") }, `brume: Editor image directory must be a relative path without "." or ".." segments.`},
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
	New("x").RichText("r", "").Height(120).Height(2000).ContentCSS().ImageDirectory("posts/img")
}

func TestIsEmptyHTML(t *testing.T) {
	empty := []string{"", "<p></p>", "<p>&nbsp;</p>", "<p>&#xA0;</p>", "<p>&#Xa0;</p>", "<p>&#160;</p>", "<p><br></p>",
		"<!-- x --><p> </p>", "<p> </p>", "<p> \t\n\r\f\v</p>", "<!--\n<img src=x>\n-->", "<div><span></span></div>"}
	notEmpty := []string{"<img src=x>", "<hr/>", "<p>a</p>", "<IMG\nsrc=x>", "<iframe>", "<table>", "<p>&NBSP;</p>",
		"<p>　</p>", "<!-- x", "<p>&amp;</p>", "< p>", "<svg/>"}
	for _, s := range empty {
		if !isEmptyHTML(s) {
			t.Errorf("%q: not empty, want empty", s)
		}
	}
	for _, s := range notEmpty {
		if isEmptyHTML(s) {
			t.Errorf("%q: empty, want content", s)
		}
	}
}

func TestRichTextLimits(t *testing.T) {
	f := func() *Form {
		f := New("x")
		f.RichText("body", "內容")
		f.RichText("intro", "引言").Required()
		return f
	}
	env := richEnv("zh_TW")

	over := "<p>" + strings.Repeat("a", 300001-7) + "</p>"
	if len(over) != 300001 {
		t.Fatal(len(over))
	}
	_, verr := validateSave(t, f(), env, `{"body":"`+over+`","intro":"<p>x</p>"}`)
	wantErrors(t, verr, map[string][]string{"body": {"內容 的內容過大，無法儲存。"}})
	// 300000 bytes is fine.
	if _, verr = validateSave(t, f(), env, `{"body":"`+over[1:]+`","intro":"<p>x</p>"}`); verr != nil {
		t.Errorf("300000 bytes refused: %v", verr.Errors)
	}

	_, verr = validateSave(t, f(), env, `{"body":"`+nestedDivs(251)+`","intro":"<p>x</p>"}`)
	wantErrors(t, verr, map[string][]string{"body": {"內容 的內容巢狀過深，無法儲存。"}})
	_, verr = validateSave(t, f(), env, `{"intro":"`+strings.Repeat("<i>x</i>", 20001)+`"}`)
	wantErrors(t, verr, map[string][]string{"intro": {"引言 的內容元素過多，無法儲存。"}})
	_, verr = validateSave(t, f(), Env{Locale: "en", Sanitize: testSanitize}, `{"intro":"<p title='`+strings.Repeat("a", 8193)+`'>x</p>"}`)
	wantErrors(t, verr, map[string][]string{"intro": {"The 引言 content has an attribute that is too long, or too many classes on one element, to save."}})

	// An empty document is no value: required reports it, and it is saved as null.
	_, verr = validateSave(t, f(), env, `{"body":"<p>&nbsp;</p>","intro":"<p><br></p>"}`)
	wantErrors(t, verr, map[string][]string{"intro": {"引言 為必填。"}})
	// So is one that sanitises to nothing.
	_, verr = validateSave(t, f(), env, `{"intro":"<script>alert(1)</script>"}`)
	wantErrors(t, verr, map[string][]string{"intro": {"引言 為必填。"}})
	// Not a string.
	_, verr = validateSave(t, f(), env, `{"body":["x"],"intro":"<p>x</p>"}`)
	wantErrors(t, verr, map[string][]string{"body": {"內容 必須是字串。"}})

	// The limits are the host's: 0 is the default, -1 no limit.
	lenient := env
	lenient.HTMLLimits = HTMLLimits{MaxBytes: -1, MaxDepth: -1}
	if _, verr = validateSave(t, f(), lenient, `{"body":"`+over+nestedDivs(400)+`","intro":"<p>x</p>"}`); verr != nil {
		t.Errorf("no limit refused: %v", verr.Errors)
	}
	strict := env
	strict.HTMLLimits = HTMLLimits{MaxBytes: 30, MaxElements: 2}
	_, verr = validateSave(t, f(), strict, `{"body":"<p>a</p><p>b</p><p>c</p>","intro":"<p>`+strings.Repeat("x", 28)+`</p>"}`)
	wantErrors(t, verr, map[string][]string{"body": {"內容 的內容元素過多，無法儲存。"}, "intro": {"引言 的內容過大，無法儲存。"}})

	// The result is measured too: a sanitiser that grows the HTML past the limit is refused.
	growing := env
	growing.Sanitize = func(s string) string { return s + strings.Repeat("<p>x</p>", 30) }
	growing.HTMLLimits = HTMLLimits{MaxBytes: 100}
	_, verr = validateSave(t, f(), growing, `{"intro":"<p>x</p>"}`)
	wantErrors(t, verr, map[string][]string{"intro": {"引言 的內容過大，無法儲存。"}})
}

func TestRichTextHydrateAndFill(t *testing.T) {
	var logs bytes.Buffer
	env := richEnv(zh)
	env.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	stored := source.Record{"id": 1, "body": `<img src=x onerror=alert(1)>`, "big": nestedDivs(300), "num": int64(7)}
	f := New("x").ForRecord(stored)
	f.RichText("body", "")
	f.RichText("big", "")
	f.RichText("num", "")
	f.RichText("computed", "").Value(func(source.Record) any { return `<b onerror="y">v</b>` })
	page, err := f.Envelope(env, "edit")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"body": `<img src=x>`, "big": nil, "num": "7", "computed": `<b>v</b>`}
	if got := page["values"]; !reflect.DeepEqual(got, want) {
		t.Errorf("values %#v", got)
	}
	if !strings.Contains(logs.String(), `level=WARN msg="Brume rich text value over the brume.html limits was not sent to the editor." field=big reason=depth`) {
		t.Errorf("no warning logged: %s", logs.String())
	}

	// Fill writes the clean HTML; an empty value never overwrites a stored over-limit value.
	clean, verr := validateSave(t, f, env, `{"body":"<p>a</p><script>x</script>","big":"<p> </p>","num":"12"}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	if want := (source.Record{"body": "<p>a</p>", "num": "12"}); !reflect.DeepEqual(write, want) {
		t.Errorf("write %#v", write)
	}
	// A non-empty value replaces it; an empty one over an in-limit value writes null.
	clean, _ = validateSave(t, f, env, `{"big":"<p>new</p>","body":"<p><br></p>"}`)
	if write, _ = f.Fill(clean); !reflect.DeepEqual(write, source.Record{"big": "<p>new</p>", "body": nil}) {
		t.Errorf("write %#v", write)
	}
	// Anything but a string, number or Stringer is written as null.
	if write, _ = f.Fill(map[string]any{"body": true, "num": 1.5}); !reflect.DeepEqual(write, source.Record{"body": nil, "num": "1.5"}) {
		t.Errorf("write %#v", write)
	}

	// Validation and fill share one clean: the sanitiser runs once per value.
	calls := 0
	counting := env
	counting.Sanitize = func(s string) string { calls++; return s }
	g := New("x")
	g.RichText("body", "")
	clean, _ = validateSave(t, g, counting, `{"body":"<p>once</p>"}`)
	if _, err := g.Fill(clean); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("sanitiser ran %d times", calls)
	}
}

func TestRichTextNeedsSanitizerForm(t *testing.T) {
	f := New("x")
	f.RichText("body", "")
	env := richEnv(zh)
	env.Sanitize = nil
	want := "brume: RichText fields need Config.RichText.Sanitize"
	if _, err := f.Envelope(env, "create"); err == nil || err.Error() != want {
		t.Errorf("envelope error %v", err)
	}
	if _, err := f.ValidateSave(context.Background(), env, map[string]any{}); err == nil || err.Error() != want {
		t.Errorf("save error %v", err)
	}
	if _, err := New("x").Fill(map[string]any{}); err != nil {
		t.Errorf("a form without rich text: %v", err)
	}
	if _, err := f.Fill(map[string]any{"body": "<p>x</p>"}); !errors.Is(err, errNoSanitizer) {
		t.Errorf("fill error %v", err)
	}
}

func TestRichTextNotPlain(t *testing.T) {
	f := New("x")
	f.Text("title", "")
	f.RichText("body", "").WithoutImages()
	defer func() {
		want := "brume: action and quick-create forms take flat fields only (no layout, upload, listbox, keyValue, list, dotted name, remote options, ExcludeSelectedIn, relation picker or repeater)"
		if r := recover(); r != want {
			t.Errorf("panic %v, want %q", r, want)
		}
	}()
	f.PlainFields(Env{Locale: zh})
}

func TestRichTextConditionNeedsString(t *testing.T) {
	f := New("x")
	f.RichText("ctl", "").WithoutImages()
	f.Text("note", "").Required().ShowWhen(Eq(Root("ctl"), "x"))
	_, verr := validate(t, f, Env{Locale: "en", Sanitize: testSanitize}, `{"ctl":["x"]}`)
	if verr == nil || len(verr.Errors["note"]) == 0 {
		t.Errorf("note not required: %v", verr)
	}
}
