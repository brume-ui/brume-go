package main

// The demo's rich text sanitiser: the README's bluemonday policy ("Rich text, markdown, map and
// captcha"), copied verbatim so this file also proves the README snippet compiles. Keep the two
// in step (TestSanitizerIsTheREADMEPolicy).

import (
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
)

// newSanitizer mirrors brume-laravel's HtmlSanitizer (ELEMENTS, ATTRIBUTES, CSS_PROPERTIES and
// addCssProperties) as far as bluemonday allows. Every CSS value is checked against a pattern;
// none lets url(), expression(), quotes or backslashes through except the url() of the
// background properties, which must be http, https or relative, as HTMLPurifier's URI filter.
func newSanitizer() func(string) string {
	const (
		length  = `-?(?:\d+|\d*\.\d+)(?:px|em|rem|%|vw|vh|vmin|vmax|pt|ch)?`
		plength = `(?:\d+|\d*\.\d+)(?:px|em|rem|%|vw|vh|vmin|vmax|pt|ch)?` // not negative
		fn      = `(?:calc|clamp|min|max)\([0-9a-z.%+\-*/ ,]+\)`
		lenOrFn = `(?:` + length + `|` + fn + `|auto)`
		num     = `(?:\d+|\d*\.\d+)`
		color   = `(?:#[0-9a-f]{3,8}|rgba?\([0-9., %]+\)|[a-z]+)`
		shadow  = `(?:inset )?(?:` + length + ` ){1,3}` + length + `(?: ` + color + `)?`
		pos     = `(?:left|right|top|bottom|center|` + length + `)`
		bWidth  = `(?:thin|medium|thick|` + plength + `)`
		bStyle  = `(?:none|hidden|dotted|dashed|solid|double|groove|ridge|inset|outset)`
		bSide   = `(?:` + bWidth + `|` + bStyle + `|` + color + `)(?: (?:` + bWidth + `|` + bStyle + `|` + color + `)){0,2}`
		radius  = plength + `(?: ` + plength + `){0,3}(?: ?/ ?` + plength + `(?: ` + plength + `){0,3})?`
		lsType  = `(?:disc|circle|square|decimal|lower-roman|upper-roman|lower-alpha|upper-alpha|none)`
		font    = `(?:[\p{L}\p{N} \-]+|"[\p{L}\p{N} \-]+"|'[\p{L}\p{N} \-]+')`
		bgToken = `(?:` + color + `|url|repeat|repeat-x|repeat-y|no-repeat|scroll|fixed|` + pos + `)`
	)
	re := func(body string) *regexp.Regexp { return regexp.MustCompile(`^(?:` + body + `)$`) }

	p := bluemonday.NewPolicy()
	p.AllowElements("h1", "h2", "h3", "h4", "h5", "h6", "p", "ul", "ol", "li",
		"table", "caption", "thead", "tbody", "tfoot", "tr", "th", "td", "colgroup", "col",
		"img", "a", "br", "strong", "b", "em", "i", "u", "s", "sup", "sub",
		"span", "div", "article", "blockquote", "pre", "code", "hr", "iframe", "input", "label")
	// HTMLPurifier keeps a link or label whose attributes were all refused.
	p.AllowNoAttrs().OnElements("a", "label")

	// id, input[name] and label[for]: any value without spaces here; reserved names and
	// repeated ids are removed afterwards (dropReservedNames).
	p.AllowAttrs("class").Globally()
	p.AllowAttrs("id").Matching(regexp.MustCompile(`^\S+$`)).Globally()

	p.AllowURLSchemes("http", "https", "mailto", "tel")
	p.AllowRelativeURLs(true)
	p.AllowAttrs("href", "title").OnElements("a")
	p.AllowAttrs("target").Matching(regexp.MustCompile(`^(?:_blank|blank)$`)).OnElements("a")
	p.AllowAttrs("rel").Matching(regexp.MustCompile(`^(?:noopener|noreferrer|nofollow)(?:\s+(?:noopener|noreferrer|nofollow))*$`)).OnElements("a")
	// mailto and tel are not browsable: never in src.
	p.AllowAttrs("src").Matching(regexp.MustCompile(`^(?:(?i:https?:)|[^:/?#]*(?:[/?#]|$))`)).OnElements("img")
	p.AllowAttrs("alt", "title").OnElements("img")
	p.AllowAttrs("width", "height").Matching(regexp.MustCompile(`^\d+$`)).OnElements("img", "iframe")
	p.AllowAttrs("loading").Matching(regexp.MustCompile(`^(?:lazy|eager)$`)).OnElements("img", "iframe")
	p.AllowAttrs("colspan", "rowspan").Matching(regexp.MustCompile(`^\d+$`)).OnElements("th", "td")
	p.AllowAttrs("data-th").OnElements("td")
	p.AllowAttrs("border", "cellpadding", "cellspacing").Matching(regexp.MustCompile(`^\d+$`)).OnElements("table")
	p.AllowAttrs("width").Matching(regexp.MustCompile(`^\d+%?$`)).OnElements("table", "col")
	p.AllowAttrs("start").Matching(regexp.MustCompile(`^\d+$`)).OnElements("ol")
	p.AllowAttrs("type").Matching(regexp.MustCompile(`^(?:1|a|A|i|I)$`)).OnElements("ol")
	p.AllowAttrs("span").Matching(regexp.MustCompile(`^\d+$`)).OnElements("col")

	// Only real YouTube embeds, as brume-laravel's DEFAULT_IFRAME_REGEXP (Go's regexp has no
	// lookahead, so `videoseries` is not singled out).
	p.AllowAttrs("src").Matching(regexp.MustCompile(`^(?:https?:)?//(?:www\.)?youtube(?:-nocookie)?\.com/embed/[A-Za-z0-9_-]{11}(?:[?#][^\s"<>]*)?$`)).OnElements("iframe")
	p.AllowAttrs("allowfullscreen").Matching(regexp.MustCompile(`^(?i:|allowfullscreen|true)$`)).OnElements("iframe")
	p.AllowAttrs("frameborder").Matching(regexp.MustCompile(`^[01]$`)).OnElements("iframe")
	p.AllowAttrs("title").OnElements("iframe")

	// CSS-only accordions: checkboxes and radios, and the labels that toggle them.
	p.AllowAttrs("type").Matching(regexp.MustCompile(`^(?i:checkbox|radio)$`)).OnElements("input")
	p.AllowAttrs("checked").OnElements("input")
	p.AllowAttrs("name").Matching(regexp.MustCompile(`^\S+$`)).OnElements("input")
	p.AllowAttrs("for").Matching(regexp.MustCompile(`^\S+$`)).OnElements("label")

	// CSS: bluemonday hands every value over lower-cased; !important is dropped, the value kept.
	style := func(pattern string, properties ...string) {
		p.AllowStyles(properties...).Matching(re(pattern)).Globally()
	}
	// HTMLPurifier's own properties (CSS_PROPERTIES).
	style(`left|right|center|justify`, "text-align")
	style(color, "color", "background-color")
	style(plength+`|auto|none`, "width", "height", "max-width", "min-width", "max-height", "min-height")
	style(`(?:`+length+`|auto)(?: (?:`+length+`|auto)){0,3}`, "margin")
	style(length+`|auto`, "margin-top", "margin-right", "margin-bottom", "margin-left")
	style(plength+`(?: `+plength+`){0,3}`, "padding")
	style(plength, "padding-top", "padding-right", "padding-bottom", "padding-left")
	style(bSide, "border", "border-top", "border-right", "border-bottom", "border-left")
	style(bWidth+`(?: `+bWidth+`){0,3}`, "border-width")
	style(bStyle+`(?: `+bStyle+`){0,3}`, "border-style")
	style(color+`(?: `+color+`){0,3}`, "border-color")
	style(bWidth, "border-top-width", "border-right-width", "border-bottom-width", "border-left-width")
	style(bStyle, "border-top-style", "border-right-style", "border-bottom-style", "border-left-style")
	style(color, "border-top-color", "border-right-color", "border-bottom-color", "border-left-color")
	style(`collapse|separate`, "border-collapse")
	style(plength+`(?: `+plength+`)?`, "border-spacing")
	style(`normal|bold|bolder|lighter|[1-9]00`, "font-weight")
	style(`normal|italic|oblique`, "font-style")
	style(`none|(?:underline|overline|line-through|blink)(?: (?:underline|overline|line-through|blink))*`, "text-decoration")
	style(`baseline|sub|super|top|text-top|middle|bottom|text-bottom|`+length, "vertical-align")
	style(`xx-small|x-small|small|medium|large|x-large|xx-large|larger|smaller|`+plength, "font-size")
	style(font+`(?:, ?`+font+`)*`, "font-family")
	style(`normal|`+num+`|`+plength, "line-height")
	style(`normal|`+length, "letter-spacing")
	style(length, "text-indent")
	style(`normal|pre|nowrap|pre-wrap|pre-line`, "white-space")
	style(`(?:`+lsType+`|inside|outside)(?: (?:`+lsType+`|inside|outside))?`, "list-style")
	style(lsType, "list-style-type")
	style(`inside|outside`, "list-style-position")
	style(`left|right|none`, "float")
	style(`none|left|right|both`, "clear")
	style(`cover|contain|(?:`+plength+`|auto)(?: (?:`+plength+`|auto))?`, "background-size")
	style(`repeat|repeat-x|repeat-y|no-repeat`, "background-repeat")
	style(radius, "border-radius")
	style(plength+`(?: `+plength+`)?`, "border-top-left-radius", "border-top-right-radius", "border-bottom-left-radius", "border-bottom-right-radius")
	// url() only with a browsable URL: http, https or relative, never data: or javascript:.
	bgTokens := re(bgToken + `(?: ` + bgToken + `)*`)
	p.AllowStyles("background-image").MatchingHandler(func(v string) bool {
		return v == "none" || cssURL(v)
	}).Globally()
	p.AllowStyles("background").MatchingHandler(func(v string) bool {
		ok := true
		rest := cssURLs.ReplaceAllStringFunc(v, func(u string) string {
			ok = ok && cssURL(u)
			return "url"
		})
		return ok && bgTokens.MatchString(rest)
	}).Globally()

	// The CSS3 properties of addCssProperties, with its patterns.
	enum := func(properties []string, values ...string) {
		p.AllowStyles(properties...).MatchingEnum(values...).Globally()
	}
	enum([]string{"display"}, "inline", "block", "inline-block", "flex", "inline-flex", "grid", "list-item", "table", "table-row", "table-cell", "none")
	enum([]string{"justify-content"}, "flex-start", "flex-end", "center", "space-between", "space-around", "space-evenly", "start", "end", "left", "right", "normal", "stretch")
	enum([]string{"align-items", "align-self"}, "flex-start", "flex-end", "center", "baseline", "stretch", "start", "end", "normal", "auto")
	enum([]string{"flex-direction"}, "row", "row-reverse", "column", "column-reverse")
	enum([]string{"flex-wrap"}, "nowrap", "wrap", "wrap-reverse")
	style(num, "flex-grow", "flex-shrink")
	style(lenOrFn, "flex-basis")
	style(`none|auto|`+num+`(?: `+num+`)?(?: `+lenOrFn+`)?|`+lenOrFn, "flex")
	style(lenOrFn+`(?: `+lenOrFn+`)?`, "gap")
	enum([]string{"box-sizing"}, "border-box", "content-box")
	style(`none|`+shadow+`(?:, ?`+shadow+`)*`, "box-shadow")
	enum([]string{"object-fit"}, "contain", "cover", "fill", "none", "scale-down")
	// No `fixed`: it would overlay the whole storefront page.
	enum([]string{"position"}, "static", "relative", "absolute", "sticky")
	style(lenOrFn, "top", "right", "bottom", "left", "padding-inline-start")
	style(`auto|-?\d{1,4}`, "z-index")
	style(`none|0|`+length+`(?: (?:none|solid|dashed|dotted|double))?(?: `+color+`)?`, "outline")
	style(pos+`(?: `+pos+`){0,3}`, "background-position")
	enum([]string{"background-attachment"}, "scroll", "fixed", "local", "initial")
	enum([]string{"background-origin", "background-clip"}, "border-box", "padding-box", "content-box", "initial")
	enum([]string{"overflow"}, "visible", "hidden", "auto", "scroll")
	style(`(?:0|1)(?:\.0*)?|0?\.\d+`, "opacity")

	return func(s string) string { return dropReservedNames(p.Sanitize(s)) }
}

// cssURLs finds the url() values of a background shorthand.
var cssURLs = regexp.MustCompile(`url\([^)]*\)`)

// cssURLValue is one url() value, its URL quoted or not.
var cssURLValue = regexp.MustCompile(`^url\(\s*(?:"([^"]*)"|'([^']*)'|([^"'\s]*))\s*\)$`)

// cssURL reports whether v is one url() with an http, https or relative URL and nothing that
// could end the value early (quotes inside, parentheses, backslashes, spaces, angle brackets).
func cssURL(v string) bool {
	m := cssURLValue.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	u := m[1] + m[2] + m[3]
	if u == "" || strings.ContainsAny(u, "\\()\"'<> \t\r\n") {
		return false
	}
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return true
	}
	colon := strings.IndexByte(u, ':')
	// Relative: no colon, or a / ? # before the first one. Any other scheme is refused.
	i := strings.IndexAny(u, "/?#")
	return colon < 0 || (i >= 0 && i < colon)
}

// reservedNames are HtmlSanitizer::RESERVED_NAMES: values refused for id, input[name] and
// label[for] (DOM and form clobbering), whole value, case-insensitive; a trailing * is a prefix.
var reservedNames = []string{
	"submit", "reset", "action", "method", "target", "elements", "length", "name", "id",
	"parentNode", "children", "attributes", "nodeName", "body", "head", "forms", "documentElement",
	"document", "window", "location", "cookie", "domain", "constructor", "prototype", "__proto__",
	"toString", "valueOf", "hasOwnProperty", "getElementById", "querySelector",
	"_token", "csrf*", "token", "login", "password", "app", "admin", "form", "__*",
}

func reserved(v string) bool {
	for _, n := range reservedNames {
		if prefix, ok := strings.CutSuffix(n, "*"); ok {
			if len(v) >= len(prefix) && strings.EqualFold(v[:len(prefix)], prefix) {
				return true
			}
		} else if strings.EqualFold(v, n) {
			return true
		}
	}
	return false
}

// dropReservedNames removes, from bluemonday's output, the id, input[name] and label[for]
// attributes HTMLPurifier would refuse: a reserved name, or (for id) a value used before in the
// document. Only the attribute goes; everything else is copied byte for byte.
func dropReservedNames(s string) string {
	if !strings.Contains(s, "id=") && !strings.Contains(s, "name=") && !strings.Contains(s, "for=") {
		return s
	}
	var out strings.Builder
	seen := map[string]bool{}
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return out.String()
		}
		raw := z.Raw()
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			out.Write(raw)
			continue
		}
		t := z.Token()
		kept := t.Attr[:0]
		for _, a := range t.Attr {
			switch {
			case a.Key == "id" && (reserved(a.Val) || seen[a.Val]):
				continue
			case a.Key == "id":
				seen[a.Val] = true
			case (a.Key == "name" && t.Data == "input") || (a.Key == "for" && t.Data == "label"):
				if reserved(a.Val) {
					continue
				}
			}
			kept = append(kept, a)
		}
		if len(kept) == len(t.Attr) {
			out.Write(raw)
			continue
		}
		t.Attr = kept
		out.WriteString(t.String())
	}
}
