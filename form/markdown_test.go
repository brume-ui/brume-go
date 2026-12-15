package form

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

func TestMarkdownSchema(t *testing.T) {
	maxRule := func(n string) string {
		return `{"rule":"maxLength","value":` + n + `,"message":"內容 不得超過 ` + n + ` 個字元。"}`
	}
	images := `"images":{"accept":["image/jpeg","image/png","image/gif","image/webp"],"maxSize":10485760}`
	cases := []struct {
		name  string
		build func(f *Form) *Field
		want  string
	}{
		// The client maxLength rule is always there: 65535 unless MaxLength says less.
		{"plain", func(f *Form) *Field { return f.Markdown("body", "內容") },
			`{"rules":[` + maxRule("65535") + `],"type":"markdown","name":"body","label":"內容"}`},
		{"height", func(f *Form) *Field { return f.Markdown("body", "內容").Height(280) },
			`{"rules":[` + maxRule("65535") + `],"type":"markdown","name":"body","label":"內容","height":280}`},
		{"max length", func(f *Form) *Field { return f.Markdown("body", "內容").Required().MaxLength(500) },
			`{"rules":[{"rule":"required","message":"內容 為必填。"},` + maxRule("500") + `],"type":"markdown","name":"body","label":"內容","required":true,"maxLength":500}`},
		{"images after readOnly", func(f *Form) *Field { return f.Markdown("body", "內容").Images().Height(300).ReadOnly() },
			`{"type":"markdown","name":"body","label":"內容","height":300,"readOnly":true,` + images + `}`},
		{"images", func(f *Form) *Field { return f.Markdown("body", "內容").Images() },
			`{"rules":[` + maxRule("65535") + `],"type":"markdown","name":"body","label":"內容",` + images + `}`},
		{"accept normalised", func(f *Form) *Field {
			return f.Markdown("body", "內容").Images().Accept("IMAGE/PNG ", "image/png").MaxSize(2048)
		},
			`{"rules":[` + maxRule("65535") + `],"type":"markdown","name":"body","label":"內容","images":{"accept":["image/png"],"maxSize":2097152}}`},
		// Image options without Images() are kept but not sent.
		{"options without images", func(f *Form) *Field {
			return f.Markdown("body", "內容").Accept("image/gif").MaxSize(1).ImageDirectory("docs/img")
		},
			`{"rules":[` + maxRule("65535") + `],"type":"markdown","name":"body","label":"內容"}`},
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
		f := New("x")
		off := f.Markdown("a", "")
		on, accept, maxBytes, dir := off.EditorImages()
		if on || dir != "" || maxBytes != 10485760 || !reflect.DeepEqual(accept, []string{"image/jpeg", "image/png", "image/gif", "image/webp"}) {
			t.Errorf("default %v %v %v %q", on, accept, maxBytes, dir)
		}
		if got := off.imageDirFor("brume.posts"); got != "brume/brume.posts/markdown" {
			t.Errorf("default dir %q", got)
		}
		set := f.Markdown("b", "").Images().Accept("image/webp", " Image/JPEG").MaxSize(5).ImageDirectory("docs/img")
		on, accept, maxBytes, dir = set.EditorImages()
		if !on || dir != "docs/img" || maxBytes != 5120 || !reflect.DeepEqual(accept, []string{"image/webp", "image/jpeg"}) {
			t.Errorf("set %v %v %v %q", on, accept, maxBytes, dir)
		}
		if got := set.imageDirFor("brume.posts"); got != "docs/img" {
			t.Errorf("declared dir %q", got)
		}
		// The accept list handed out is a copy.
		accept[0] = "image/svg+xml"
		if _, again, _, _ := set.EditorImages(); again[0] != "image/webp" {
			t.Errorf("accept list shared: %v", again)
		}
	})

	t.Run("form id needed with images", func(t *testing.T) {
		f := New("x")
		f.Markdown("body", "").Images()
		defer func() {
			want := "brume: Configure Env.FormID with a stable identity before using uploads or editor images (or call WithoutImages() on the editor)."
			if r := recover(); r != want {
				t.Errorf("panic %v, want %q", r, want)
			}
		}()
		_, _ = f.Envelope(Env{Locale: zh, SubmitURL: "/admin/posts"}, "create")
	})

	t.Run("envelope", func(t *testing.T) {
		f := New("x")
		f.Markdown("body", "")
		f.Markdown("notes", "").Images()
		env := Env{Locale: zh, SubmitURL: "/admin/posts", FormID: "brume.posts"}
		page, err := f.Envelope(env, "create")
		if err != nil {
			t.Fatal(err)
		}
		if page["size"] == "sm" {
			t.Errorf("a markdown field is long: size %v", page["size"])
		}
		contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": page}, "PageEnvelope")
	})
}

func TestMarkdownPanics(t *testing.T) {
	cases := map[string]struct {
		fn   func(f *Form)
		want string
	}{
		"height 119":         {func(f *Form) { f.Markdown("m", "").Height(119) }, "brume: Editor height must be between 120 and 2000."},
		"height 2001":        {func(f *Form) { f.Markdown("m", "").Height(2001) }, "brume: Editor height must be between 120 and 2000."},
		"max length 0":       {func(f *Form) { f.Markdown("m", "").MaxLength(0) }, "brume: Markdown max length must be between 1 and 65535."},
		"max length 65536":   {func(f *Form) { f.Markdown("m", "").MaxLength(65536) }, "brume: Markdown max length must be between 1 and 65535."},
		"min length":         {func(f *Form) { f.Markdown("m", "").MinLength(1) }, "brume: A markdown field has no minimum length; only maxLength() is supported."},
		"pattern":            {func(f *Form) { f.Markdown("m", "").Pattern(`^x$`, "") }, "brume: A markdown field cannot declare a pattern."},
		"accept none":        {func(f *Form) { f.Markdown("m", "").Images().Accept() }, "brume: Editor image types cannot be empty; leave out images() to disable them."},
		"accept rich none":   {func(f *Form) { f.add(newEditorField("richText", "r", "", true)).Accept() }, "brume: Editor image types cannot be empty; use withoutImages() to disable images."},
		"accept svg":         {func(f *Form) { f.Markdown("m", "").Accept("image/svg+xml") }, "brume: Editor images must be image/jpeg, image/png, image/gif or image/webp; SVG is never accepted."},
		"accept avif":        {func(f *Form) { f.Markdown("m", "").Accept("image/png", "image/avif") }, "brume: Editor images must be image/jpeg, image/png, image/gif or image/webp; SVG is never accepted."},
		"max size 0":         {func(f *Form) { f.Markdown("m", "").MaxSize(0) }, "brume: Max upload size must be positive."},
		"directory dots":     {func(f *Form) { f.Markdown("m", "").ImageDirectory("../x") }, `brume: Editor image directory must be a relative path without "." or ".." segments.`},
		"directory absolute": {func(f *Form) { f.Markdown("m", "").ImageDirectory("/var/x") }, `brume: Editor image directory must be a relative path without "." or ".." segments.`},
		"directory empty":    {func(f *Form) { f.Markdown("m", "").ImageDirectory("") }, `brume: Editor image directory must be a relative path without "." or ".." segments.`},
		"height on text":     {func(f *Form) { f.Text("t", "").Height(200) }, "brume: Height does not apply to a text field (t)"},
		"images on text":     {func(f *Form) { f.Text("t", "").Images() }, "brume: Images does not apply to a text field (t)"},
		"without on md":      {func(f *Form) { f.Markdown("m", "").WithoutImages() }, "brume: WithoutImages does not apply to a markdown field (m)"},
		"directory on text":  {func(f *Form) { f.Text("t", "").ImageDirectory("x") }, "brume: ImageDirectory does not apply to a text field (t)"},
		"accept on text":     {func(f *Form) { f.Text("t", "").Accept("image/png") }, "brume: Accept does not apply to a text field (t)"},
		"max size on text":   {func(f *Form) { f.Text("t", "").MaxSize(1) }, "brume: MaxSize does not apply to a text field (t)"},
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
	// The bounds themselves are fine.
	New("x").Markdown("m", "").Height(120).Height(2000).MaxLength(1).MaxLength(65535).MaxSize(1)
	// Upload keeps its own Accept and MaxSize.
	New("x").Image("i", "").Accept("image/svg+xml").MaxSize(1)
}

func TestMarkdownNormalize(t *testing.T) {
	f := New("x")
	f.Markdown("body", "")
	f.Markdown("short", "").MaxLength(5)
	f.Markdown("blank", "")
	clean, verr := validate(t, f, en(), `{"body":"a\r\nb\rc","short":"ab\r\ncd","blank":"  　 "}`)
	if verr != nil {
		t.Fatal(verr.Errors)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	want := source.Record{"body": "a\nb\nc", "short": "ab\ncd", "blank": nil}
	if !reflect.DeepEqual(write, want) {
		t.Errorf("got %q, want %q", write, want)
	}

	// Fill on its own canonicalises too; inner whitespace is kept.
	write, _ = f.Fill(map[string]any{"body": "# T\r\n\r\n    code\r", "short": "　\r\n", "blank": int64(5)})
	if want := (source.Record{"body": "# T\n\n    code\n", "short": nil, "blank": int64(5)}); !reflect.DeepEqual(write, want) {
		t.Errorf("direct fill: got %q", write)
	}

	// Six characters after normalising are too many.
	_, verr = validate(t, f, en(), `{"short":"ab\r\ncde"}`)
	wantErrors(t, verr, map[string][]string{"short": {"The Short field must not be greater than 5 characters."}})
	// The default ceiling.
	_, verr = validate(t, f, en(), `{"body":"`+strings.Repeat("字", 65536)+`"}`)
	wantErrors(t, verr, map[string][]string{"body": {"The Body field must not be greater than 65535 characters."}})
	// Not a string: bail stops at the first failure.
	_, verr = validate(t, f, en(), `{"body":["x"]}`)
	wantErrors(t, verr, map[string][]string{"body": {"The Body field must be a string."}})

	// Invalid UTF-8 (only a Go caller can send it) is refused first, and alone.
	f.fields[1].Rules(func(string, string, any) string { return "host rule ran" })
	_, err = f.Validate(context.Background(), zhTW(), map[string]any{"short": "ab\xffcdefgh"})
	verr2 := asValidation(t, err)
	wantErrors(t, verr2, map[string][]string{"short": {"Short 的文字不是有效的 UTF-8。"}})
	_, err = f.Validate(context.Background(), en(), map[string]any{"body": "\xc3"})
	wantErrors(t, asValidation(t, err), map[string][]string{"body": {"The Body text is not valid UTF-8."}})

	// Hydration: a string as stored, a number as a string, anything else null.
	for stored, want := range map[any]any{"a\r\nb": "a\r\nb", int64(7): "7", 1.5: "1.5", true: nil, nil: nil} {
		if v, err := f.fields[0].valueFor(source.Record{"body": stored}); err != nil || v != want {
			t.Errorf("stored %v hydrated %#v, %v", stored, v, err)
		}
	}
	if v, _ := f.fields[0].valueFor(source.Record{"body": []byte("bytes")}); v != "bytes" {
		t.Errorf("bytes hydrated %#v", v)
	}
	if v, _ := f.fields[0].valueFor(source.Record{"body": []any{"x"}}); v != nil {
		t.Errorf("list hydrated %#v", v)
	}
}

func TestMarkdownNotPlain(t *testing.T) {
	f := New("x")
	f.Text("title", "")
	f.Markdown("body", "")
	defer func() {
		want := "brume: action and quick-create forms take flat fields only (no layout, upload, listbox, keyValue, list, dotted name, remote options, ExcludeSelectedIn, relation picker or repeater)"
		if r := recover(); r != want {
			t.Errorf("panic %v, want %q", r, want)
		}
	}()
	f.PlainFields(Env{Locale: zh})
}

func TestMarkdownConditionNeedsString(t *testing.T) {
	f := New("x")
	f.Markdown("ctl", "")
	f.Text("note", "").Required().ShowWhen(Eq(Root("ctl"), "x"))
	_, verr := validate(t, f, en(), `{"ctl":["x"]}`)
	if verr == nil || len(verr.Errors["note"]) == 0 {
		t.Errorf("note not required: %v", verr)
	}
}

// asValidation is err as a refusal; anything else fails the test.
func asValidation(t *testing.T, err error) *page.ValidationError {
	t.Helper()
	var verr *page.ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("not a refusal: %v", err)
	}
	return verr
}
