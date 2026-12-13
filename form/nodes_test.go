package form

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// panicOf is what fn panics with (nil when it returns).
func panicOf(fn func()) (r any) {
	defer func() { r = recover() }()
	fn()
	return nil
}

func TestNodeSchemas(t *testing.T) {
	declare := func(f *Form) {
		f.Block("附註", func(f *Form) {
			f.Text("a", "甲")
			f.HTML("<p>說明</p>", "")
		})
		f.Block("", func(f *Form) { f.Text("b", "乙") })
		f.HTML("<b>粗體</b>", "提示")
		f.HTMLFunc(func(rec source.Record) string {
			if rec == nil {
				return "new"
			}
			return "#" + rec["number"].(string)
		}, "")
		f.Button("回列表", "/admin/products")
		f.Button("說明", "https://example.com/x").NewTab().Secondary()
		f.ButtonFunc("訂單", func(rec source.Record) string {
			if rec == nil {
				return "/admin/orders"
			}
			return "/admin/orders/" + rec["number"].(string)
		})
		f.ButtonFunc("壞的", func(source.Record) string { return "javascript:alert(1)" })
	}
	text := func(name, label string) string {
		return `{"type":"field","field":{"type":"text","name":"` + name + `","label":"` + label + `"}}`
	}
	head := `[` +
		`{"type":"block","title":"附註","children":[` + text("a", "甲") + `,{"type":"html","html":"\u003cp\u003e說明\u003c/p\u003e"}]},` +
		`{"type":"block","children":[` + text("b", "乙") + `]},` +
		`{"type":"html","html":"\u003cb\u003e粗體\u003c/b\u003e","label":"提示"},`
	tail := `{"type":"button","label":"回列表","href":"/admin/products"},` +
		`{"type":"button","label":"說明","href":"https://example.com/x","newTab":true,"variant":"secondary"},`

	var logs bytes.Buffer
	f := New("x")
	declare(f)
	got := nodesJSONWith(t, f, nil, slog.New(slog.NewTextHandler(&logs, nil)))
	want := head + `{"type":"html","html":"new"},` + tail + `{"type":"button","label":"訂單","href":"/admin/orders"}]`
	if got != want {
		t.Errorf("create\n got %s\nwant %s", got, want)
	}
	// The bad closure URL leaves the button out and is logged.
	if s := logs.String(); !strings.Contains(s, `Form button \"壞的\" needs an absolute http(s) URL or a path starting with a single \"/\".`) {
		t.Errorf("log = %q", s)
	}

	g := New("x").ForRecord(source.Record{"id": int64(1), "number": "7"})
	declare(g)
	got = nodesJSONWith(t, g, g.record, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	want = head + `{"type":"html","html":"#7"},` + tail + `{"type":"button","label":"訂單","href":"/admin/orders/7"}]`
	if got != want {
		t.Errorf("edit\n got %s\nwant %s", got, want)
	}

	// The whole page is valid too.
	page, err := g.Envelope(Env{Locale: zh, SubmitURL: "/admin/x/1", Logger: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))}, "edit")
	if err != nil {
		t.Fatal(err)
	}
	assertPage(t, page)

	// A literal URL is checked when declared.
	want2 := `brume: Form button "壞" needs an absolute http(s) URL or a path starting with a single "/".`
	if r := panicOf(func() { New("x").Button("壞", "mailto:a@b") }); r != want2 {
		t.Errorf("literal: got %v, want %q", r, want2)
	}
}

// nodesJSONWith is f's FormNode list for rec, each checked against the schema, encoded.
func nodesJSONWith(t *testing.T, f *Form, rec source.Record, logger *slog.Logger) string {
	t.Helper()
	nodes, err := nodesSchema(f.nodes, render{locale: zh, rec: rec, edit: rec != nil, logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		contract.Assert(t, n, "FormNode")
	}
	b, err := json.Marshal(nodes)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestButtonHrefStrict(t *testing.T) {
	for _, href := range []string{
		"javascript:alert(1)", "//evil.example", `/\evil`, "mailto:a@b", "http://", "http://a b",
		"tel:123", "", "admin/x", "ftp://a/", "http://@/", "http://:80/", "http://a:b/", "http://a:99999/",
		"http://a%2f/", "http://a|b/", "https://[::1", "http://x\x7f/", "/a\nb",
	} {
		if isButtonHref(href) {
			t.Errorf("%q accepted", href)
		}
	}
	for _, href := range []string{
		"/admin/products", "https://example.com/x", "http://[::1]/", "/", "HTTPS://Example.com",
		"https://example.com", "https://example.com:8443/a?b#c", "https://user@example.com/", "http://[::1]:8080/",
		"https://例子.tw/", "http://a?x", "http://a#x",
	} {
		if !isButtonHref(href) {
			t.Errorf("%q refused", href)
		}
	}
}

func TestNodesRefusedInRow(t *testing.T) {
	cases := []struct {
		name, want string
		fn         func()
	}{
		{"html in row", "brume: Html block cannot be used here.", func() { New("x").Row(func(f *Form) { f.HTML("x", "") }) }},
		{"html func in row", "brume: Html block cannot be used here.", func() {
			New("x").Row(func(f *Form) { f.HTMLFunc(func(source.Record) string { return "" }, "") })
		}},
		{"html in columns", "brume: Html block cannot be used here.", func() {
			New("x").Columns(func(c *Columns) { c.scope.HTML("x", "") })
		}},
		{"button in row", "brume: Button cannot be used here.", func() { New("x").Row(func(f *Form) { f.Button("b", "/x") }) }},
		{"button func in row", "brume: Button cannot be used here.", func() {
			New("x").Row(func(f *Form) { f.ButtonFunc("b", func(source.Record) string { return "/x" }) })
		}},
		{"button in columns", "brume: Button cannot be used here.", func() {
			New("x").Columns(func(c *Columns) { c.scope.Button("b", "/x") })
		}},
		{"block in row", "brume: Invalid nested form structure in row", func() { New("x").Row(func(f *Form) { f.Block("", nil) }) }},
		{"block in columns", "brume: Invalid nested form structure in columns", func() {
			New("x").Columns(func(c *Columns) { c.scope.Block("", nil) })
		}},
	}
	for _, c := range cases {
		if r := panicOf(c.fn); r != c.want {
			t.Errorf("%s: got %v, want %q", c.name, r, c.want)
		}
	}
	// Anything goes in a column and in a block.
	f := New("x")
	f.Columns(func(c *Columns) {
		c.Column(12, func(f *Form) {
			f.HTML("h", "")
			f.Button("b", "/x")
			f.Block("t", func(f *Form) { f.HTML("i", ""); f.Button("c", "/y"); f.Block("", nil) })
		})
	})
	want := `[{"type":"columns","columns":[{"width":12,"children":[{"type":"html","html":"h"},{"type":"button","label":"b","href":"/x"},` +
		`{"type":"block","title":"t","children":[{"type":"html","html":"i"},{"type":"button","label":"c","href":"/y"},{"type":"block","children":[]}]}]}]}]`
	if got := nodesJSON(t, f); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}

// A when() branch wraps html, button and block nodes in its group; they carry no condition of
// their own, and fields in a block get the branch's condition. Directly in a row (no group) the
// branch may hold fields only.
func TestNodesInWhenBranch(t *testing.T) {
	kindA := eqJSON("kind", `"a"`)
	branch := func(g *Form) {
		g.HTML("h", "")
		g.Button("b", "/x")
		g.Block("t", func(f *Form) { f.Text("c", "C") })
	}
	wantBranch := `{"type":"group","showWhen":` + kindA + `,"children":[{"type":"html","html":"h"},{"type":"button","label":"b","href":"/x"},` +
		`{"type":"block","title":"t","children":[{"type":"field","field":{"type":"text","name":"c","label":"C","showWhen":` + kindA + `}}]}]}`
	kind := `{"type":"field","field":{"type":"select","name":"kind","label":"K","options":[{"value":"a","label":"A"}]}}`

	f := New("x")
	f.Select("kind", "K").Options(opts("a")...).When("a", branch)
	f.check(false)
	if got, want := nodesJSON(t, f), `[`+kind+`,`+wantBranch+`]`; got != want {
		t.Errorf("top level\n got %s\nwant %s", got, want)
	}

	g := New("x")
	g.Section("s", func(s *Form) { s.Select("kind", "K").Options(opts("a")...).When("a", branch) })
	g.check(false)
	if got, want := nodesJSON(t, g), `[{"type":"section","key":"section-1","title":"s","children":[`+kind+`,`+wantBranch+`]}]`; got != want {
		t.Errorf("in section\n got %s\nwant %s", got, want)
	}

	for name, c := range map[string]struct {
		want   string
		branch func(g *Form)
	}{
		"html":   {"brume: Html block cannot be used here.", func(g *Form) { g.HTML("h", "") }},
		"button": {"brume: Button cannot be used here.", func(g *Form) { g.Button("b", "/x") }},
		"block":  {"brume: Invalid nested form structure in row", func(g *Form) { g.Block("t", func(f *Form) { f.Text("c", "C") }) }},
	} {
		h := New("x")
		r := panicOf(func() {
			h.Row(func(r *Form) {
				r.Select("kind", "K").Options(opts("a")...).Width(4).When("a", func(g *Form) {
					g.Text("d", "D").Width(4)
					c.branch(g)
				})
			})
		})
		if r != c.want {
			t.Errorf("row %s: got %v, want %q", name, r, c.want)
		}
		if len(h.fields) != 1 {
			t.Errorf("row %s: %d fields left, want the branch undone", name, len(h.fields))
		}
	}
}

func TestWithoutSubmit(t *testing.T) {
	f := orderForm(nil).WithoutSubmit()
	env := orderEnv(false)
	page, err := f.Envelope(env, "create")
	if err != nil {
		t.Fatal(err)
	}
	assertPage(t, page)
	if _, ok := page["submit"]; ok {
		t.Errorf("submit = %v, want no key", page["submit"])
	}
	if page["after"] == nil {
		t.Errorf("after missing")
	}
	// No submit URL is needed then.
	env.SubmitURL = ""
	page, err = f.Envelope(env, "create")
	if err != nil {
		t.Fatal(err)
	}
	assertPage(t, page)
	if _, ok := page["submit"]; ok {
		t.Errorf("submit = %v, want no key", page["submit"])
	}
	// Without it the URL is still required.
	if _, err := orderForm(nil).Envelope(env, "create"); err == nil {
		t.Errorf("no error without a submit URL")
	}
}
