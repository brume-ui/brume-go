package main

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"strings"
	"testing"
)

// The README's bluemonday policy is compiled here word for word: a change to one must be made to
// the other.
func TestSanitizerIsTheREADMEPolicy(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("sanitize.go")
	if err != nil {
		t.Fatal(err)
	}
	// The README block runs from its import list to the closing fence; sanitize.go from its own.
	block := between(t, string(readme), "import (\n\t\"regexp\"", "\n```")
	block = strings.TrimSuffix(block, "\n```")
	code := strings.TrimSpace(string(src)[strings.Index(string(src), "import ("):])
	if block != code {
		t.Fatal("sanitize.go no longer holds the README's bluemonday policy verbatim")
	}
}

func between(t *testing.T, s, from, to string) string {
	t.Helper()
	i := strings.Index(s, from)
	if i < 0 {
		t.Fatalf("%q not found", from)
	}
	j := strings.Index(s[i:], to)
	if j < 0 {
		t.Fatalf("%q not found", to)
	}
	return s[i : i+j+len(to)]
}

func TestSanitizerCleansHostileHTML(t *testing.T) {
	clean := newSanitizer()(`<p onclick="x()">a<script>b</script></p><iframe src="https://evil.example/"></iframe>` +
		`<iframe src="https://www.youtube.com/embed/demoVideo01"></iframe>`)
	for _, bad := range []string{"onclick", "<script", "evil.example"} {
		if strings.Contains(clean, bad) {
			t.Errorf("kept %q: %s", bad, clean)
		}
	}
	if !strings.Contains(clean, `src="https://www.youtube.com/embed/demoVideo01"`) {
		t.Errorf("dropped the YouTube embed: %s", clean)
	}
}

func TestFixedCaptchaIsOneShot(t *testing.T) {
	ctx := context.Background()
	c, err := newFixedCaptcha()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Generate(ctx, "login"); err == nil {
		t.Fatal("unknown config accepted")
	}
	ch, err := c.Generate(ctx, "default")
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(ch.Image)); err != nil || cfg.Width != 120 || ch.ContentType != "image/png" {
		t.Fatalf("image: %v %+v %s", err, cfg, ch.ContentType)
	}
	if !c.Verify(ctx, "default", ch.ID, " 7777 ") {
		t.Fatal("right answer refused")
	}
	if c.Verify(ctx, "default", ch.ID, "7777") {
		t.Fatal("replayed id accepted")
	}
	ch, _ = c.Generate(ctx, "default")
	if c.Verify(ctx, "default", ch.ID, "0000") || c.Verify(ctx, "default", ch.ID, "7777") {
		t.Fatal("a wrong answer did not consume the id")
	}
	if c.Verify(ctx, "default", "never-issued", "7777") {
		t.Fatal("unknown id accepted")
	}
}

func TestSanitizerMirrorsLaravelCSS(t *testing.T) {
	clean := newSanitizer()
	kept := map[string]string{
		`<div style="display: flex; justify-content: space-between; align-items: center">a</div>`:                          `display: flex; justify-content: space-between; align-items: center`,
		`<span style="position: absolute; top: 12px; right: 16px; z-index: 2">a</span>`:                                    `position: absolute; top: 12px; right: 16px; z-index: 2`,
		`<div style="background-image: url('/x.svg'); background-size: cover; background-position: center center">a</div>`: `background-image: url(&#39;/x.svg&#39;); background-size: cover; background-position: center center`,
		`<div style="background: #fff url(https://cdn.test/a.png) no-repeat center">a</div>`:                               `background: #fff url(https://cdn.test/a.png) no-repeat center`,
		`<div style="border-top-left-radius: 4px; border-top-width: 2px; gap: 8px 1rem; opacity: .5">a</div>`:              `border-top-left-radius: 4px; border-top-width: 2px; gap: 8px 1rem; opacity: .5`,
	}
	for in, style := range kept {
		if out := clean(in); !strings.Contains(out, `style="`+style+`"`) {
			t.Errorf("%s\n got %s", in, out)
		}
	}
	refused := []string{
		`<div style="position: fixed">a</div>`,
		`<div style="background-image: url(javascript:alert(1))">a</div>`,
		`<div style="background-image: url(data:image/svg+xml;base64,AAAA)">a</div>`,
		`<div style="background: url('a.png?)x')">a</div>`,
		`<div style="width: expression(alert(1))">a</div>`,
		`<div style="width: calc(1px)">a</div>`,
		`<div style="top: calc(url(x))">a</div>`,
		`<div style="color: red\;">a</div>`,
	}
	for _, in := range refused {
		if out := clean(in); out != "<div>a</div>" {
			t.Errorf("%s\n got %s", in, out)
		}
	}
}

func TestSanitizerReservedNamesAndLinks(t *testing.T) {
	clean := newSanitizer()
	cases := map[string]string{
		`<p id="intro">a</p><p id="intro">b</p>`:                              `<p id="intro">a</p><p>b</p>`,
		`<p id="submit">a</p><p id="CSRF-x">b</p>`:                            `<p>a</p><p>b</p>`,
		`<input type="checkbox" id="q1" name="__x"><label for="q1">Q</label>`: `<input type="checkbox" id="q1"><label for="q1">Q</label>`,
		`<label for="password">Q</label>`:                                     `<label>Q</label>`,
		`<p><a href="javascript:alert(1)">x</a></p>`:                          `<p><a>x</a></p>`,
		`<a href="/a" target="_blank" rel="noopener">x</a>`:                   `<a href="/a" target="_blank" rel="noopener">x</a>`,
		`<img src="mailto:a@b.test" alt="m">`:                                 `<img alt="m">`,
	}
	for in, want := range cases {
		if got := clean(in); got != want {
			t.Errorf("%s\n got  %s\n want %s", in, got, want)
		}
	}
}
