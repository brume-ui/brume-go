package main

import (
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
)

// The demo's rich text sanitiser: the README's bluemonday policy ("Rich text, markdown, map and
// captcha"), copied verbatim so this file also proves the README snippet compiles. Keep the two
// in step.

var youtubeEmbed = regexp.MustCompile(`^(?:https?:)?//(?:www\.)?youtube(?:-nocookie)?\.com/embed/[A-Za-z0-9_-]{11}(?:[?#][^\s"<>]*)?$`)

func newSanitizer() func(string) string {
	p := bluemonday.NewPolicy()
	p.AllowElements("h1", "h2", "h3", "h4", "h5", "h6", "p", "ul", "ol", "li",
		"table", "caption", "thead", "tbody", "tfoot", "tr", "th", "td", "colgroup", "col",
		"br", "strong", "b", "em", "i", "u", "s", "sup", "sub",
		"span", "div", "article", "blockquote", "pre", "code", "hr", "label")
	p.AllowAttrs("class").Globally()

	p.AllowURLSchemes("http", "https", "mailto", "tel")
	p.AllowRelativeURLs(true)
	p.AllowAttrs("href", "title", "target", "rel").OnElements("a")
	p.AllowAttrs("src", "alt", "title", "width", "height", "loading").OnElements("img")
	p.AllowAttrs("colspan", "rowspan").OnElements("th", "td")
	p.AllowAttrs("data-th").OnElements("td")
	p.AllowAttrs("border", "cellpadding", "cellspacing", "width").OnElements("table")
	p.AllowAttrs("start", "type").OnElements("ol")
	p.AllowAttrs("span", "width").OnElements("col")

	// Only real YouTube embeds, as brume-laravel's default iframe pattern.
	p.AllowElements("iframe")
	p.AllowAttrs("src").Matching(youtubeEmbed).OnElements("iframe")
	p.AllowAttrs("width", "height", "allowfullscreen", "frameborder", "title", "loading").OnElements("iframe")

	// Task-list checkboxes, as Laravel's input.
	p.AllowElements("input")
	p.AllowAttrs("type", "checked").OnElements("input")

	// Laravel's CSS properties, without background and background-image (their values can
	// fetch URLs), and a value check that refuses url(), expressions, escapes and positioning.
	p.AllowStyles("text-align", "color", "background-color", "width", "height", "max-width",
		"min-width", "max-height", "min-height", "margin", "margin-top", "margin-right",
		"margin-bottom", "margin-left", "padding", "padding-top", "padding-right",
		"padding-bottom", "padding-left", "border", "border-width", "border-style",
		"border-color", "border-collapse", "border-spacing", "border-top", "border-right",
		"border-bottom", "border-left", "font-weight", "font-style", "text-decoration",
		"vertical-align", "font-size", "font-family", "line-height", "letter-spacing",
		"text-indent", "white-space", "list-style", "list-style-type", "list-style-position",
		"float", "clear", "border-radius").MatchingHandler(func(v string) bool {
		v = strings.ToLower(v)
		return !strings.ContainsAny(v, `\@<>{}`) && !strings.Contains(v, "url(") &&
			!strings.Contains(v, "expression") && !strings.Contains(v, "position")
	}).Globally()

	return p.Sanitize
}
