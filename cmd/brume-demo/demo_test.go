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
	policy := between(t, string(readme), "var youtubeEmbed", "\treturn p.Sanitize\n}")
	if !strings.Contains(string(src), policy) {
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
