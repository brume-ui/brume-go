package htmlscan

import (
	"strconv"
	"strings"
	"testing"
)

// defaults are brume-laravel's brume.html limits (G4b-R2).
var defaults = Limits{MaxDepth: 250, MaxElements: 20000, MaxAttributeBytes: 8192, MaxClasses: 200}

func nested(n int, inner string) string {
	return strings.Repeat("<div>", n) + inner + strings.Repeat("</div>", n)
}

func classes(n int) string {
	names := make([]string, n)
	for i := range names {
		names[i] = "c" + strconv.Itoa(i)
	}
	return strings.Join(names, " ")
}

func TestHTMLScanMeasure(t *testing.T) {
	cases := []struct {
		name string
		html string
		l    Limits
		want string
	}{
		{"251 nested divs", nested(251, "x"), defaults, "depth"},
		{"250 nested divs", nested(250, "x"), defaults, ""},
		// A void element (and its siblings after it) does not nest: the div after the br is at
		// depth 250, not 251. (brume-laravel counts the br itself at its own depth, so a br
		// inside 250 divs is depth 251: see the next row.)
		{"void does not nest", nested(249, "<br><div></div><img src=x><hr/><div></div>"), defaults, ""},
		{"br inside 250 divs", nested(250, "<br>"), defaults, "depth"},
		{"self-closed does not nest", nested(249, "<span/><div></div>"), defaults, ""},
		{"20000 elements", strings.Repeat("<i></i>", 20000), defaults, ""},
		{"20001 elements", strings.Repeat("<i></i>", 20001), defaults, "elements"},
		{"8192-byte title", `<p title="` + strings.Repeat("a", 8192) + `">x</p>`, defaults, ""},
		{"8193-byte title", `<p title="` + strings.Repeat("a", 8193) + `">x</p>`, defaults, "attributes"},
		// The value is measured decoded, as the DOM holds it.
		{"entity title", `<p title="` + strings.Repeat("&amp;", 8192) + `">x</p>`, defaults, ""},
		{"unquoted value", `<p title=` + strings.Repeat("a", 8193) + `>x</p>`, defaults, "attributes"},
		{"200 classes", `<p class="` + classes(200) + `">x</p>`, defaults, ""},
		{"201 classes", `<p class="` + classes(201) + `">x</p>`, defaults, "attributes"},
		{"1024 words", `<p ` + strings.Repeat("a ", 1023) + `>x</p>`, defaults, ""},
		{"1025 words", `<p ` + strings.Repeat("a ", 1024) + `>x</p>`, defaults, "attributes"},
		// At least 256 words are allowed, however small the attribute limit (MeasuringLexer).
		{"word floor", `<p ` + strings.Repeat("a ", 255) + `>x</p>`, Limits{MaxAttributeBytes: 80}, ""},
		{"script content not counted", `<script><div></script>`, Limits{MaxElements: 1}, ""},
		{"style content not counted", `<style><div><div></STYLE><p></p>`, Limits{MaxElements: 2}, ""},
		{"script counted itself", `<script><div></script><p></p>`, Limits{MaxElements: 1}, "elements"},
		{"comments skipped", `<!-- <div><div> --><p></p>`, Limits{MaxElements: 1}, ""},
		{"declarations skipped", `<!DOCTYPE html><?xml x?><p></p>`, Limits{MaxElements: 1}, ""},
		{"quoted > in value", `<p title="a>b"><i></i></p>`, Limits{MaxElements: 2, MaxDepth: 2}, ""},
		// An end tag pops to its open element; one with no open element is ignored.
		{"end tag pops", `<div><p></div><div><p></p></div>`, Limits{MaxDepth: 2}, ""},
		{"unmatched end ignored", `<div></span><div></div></div>`, Limits{MaxDepth: 1}, "depth"},
		{"unclosed nests", `<div><div><div>`, Limits{MaxDepth: 2}, "depth"},
		{"case-insensitive names", `<DIV><div></Div></div><div></div>`, Limits{MaxDepth: 2}, ""},
		{"no limits", nested(1000, strings.Repeat("<i></i>", 30000)), Limits{}, ""},
		{"unterminated tag ends the scan", `<p title="x>` + nested(300, ""), defaults, ""},
		{"text and lone <", `a < b <3 </ 5 <p>`, Limits{MaxElements: 1}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Measure(c.html, c.l); got != c.want {
				t.Errorf("Measure = %q, want %q", got, c.want)
			}
		})
	}
}
