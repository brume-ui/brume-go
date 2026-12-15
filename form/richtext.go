package form

import (
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/brume-ui/brume-go/internal/htmlscan"
	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/source"
)

// HTMLLimits bound the rich text HTML a form accepts and sends (brume-laravel's brume.html
// limits). In each, 0 means the default (DefaultHTMLLimits) and -1 means no limit.
//
//   - MaxBytes: bytes of the submitted HTML, and of the sanitised result.
//   - MaxDepth: how deep elements nest in the sanitised result.
//   - MaxElements: elements in the sanitised result.
//   - MaxAttributeBytes: bytes of one attribute value (and a tag may hold at most
//     max(256, MaxAttributeBytes/8) words).
//   - MaxClasses: classes on one element.
type HTMLLimits struct {
	MaxBytes, MaxDepth, MaxElements, MaxAttributeBytes, MaxClasses int
}

// DefaultHTMLLimits are brume-laravel's defaults (config/brume.php html.*).
var DefaultHTMLLimits = HTMLLimits{MaxBytes: 300000, MaxDepth: 250, MaxElements: 20000, MaxAttributeBytes: 8192, MaxClasses: 200}

// resolved is l with the defaults filled in, as the byte limit (0: none) and htmlscan's limits.
func (l HTMLLimits) resolved() (maxBytes int, scan htmlscan.Limits) {
	pick := func(v, def int) int {
		switch {
		case v == 0:
			return def
		case v < 0:
			return 0 // htmlscan's (and maxBytes') "no limit"
		}
		return v
	}
	d := DefaultHTMLLimits
	return pick(l.MaxBytes, d.MaxBytes), htmlscan.Limits{
		MaxDepth:          pick(l.MaxDepth, d.MaxDepth),
		MaxElements:       pick(l.MaxElements, d.MaxElements),
		MaxAttributeBytes: pick(l.MaxAttributeBytes, d.MaxAttributeBytes),
		MaxClasses:        pick(l.MaxClasses, d.MaxClasses),
	}
}

// errNoSanitizer is the answer of a form holding a RichText field when Env.Sanitize is nil.
var errNoSanitizer = errors.New("brume: RichText fields need Config.RichText.Sanitize")

// RichText is an HTML document edited with the rich text editor (Laravel's editor()). The HTML
// reaches the database and the browser only through Env.Sanitize: every saved value, and every
// stored value, Value reader and default sent to the editor, is cleaned, and must stay within
// Env.HTMLLimits (a submitted value over them is refused, a stored one is sent as null and
// logged). A document with no content (empty paragraphs, whitespace, &nbsp;) is null, so
// Required reports it.
//
// Pasted, dropped and toolbar images are uploaded (WithoutImages turns that off); the form then
// needs Env.FormID.
func (f *Form) RichText(name, label string) *Field {
	return f.add(newEditorField("richText", name, label, true))
}

// ContentCSS lists stylesheets loaded inside a rich text editing area: http, https or relative
// URLs. Entries are trimmed and blanks dropped; none left sends no list.
func (fld *Field) ContentCSS(urls ...string) *Field {
	fld.only("ContentCSS", "richText")
	var kept []string
	for _, u := range urls {
		if u = phpval.PHPTrim(u); u == "" {
			continue
		}
		if !stylesheetURL(u) {
			panic("brume: RichText::contentCss 的網址「" + u + "」用了不允許的協定：只能是 http、https 或相對網址。")
		}
		kept = append(kept, u)
	}
	if len(kept) == 0 {
		fld.schema.del("contentCss")
	} else {
		fld.schema.set("contentCss", kept)
	}
	return fld
}

// Attributes is brume-laravel's Field::attributes, which a rich text field refuses (it stores
// one HTML string) and a map too (Form.Map names its two columns). No other field maps attributes
// in this version either.
func (fld *Field) Attributes(attributes ...string) *Field {
	if fld.typ == "map" {
		panic("brume: Map fields name their two columns in Form::map().")
	}
	fld.only("Attributes", "richText")
	panic("brume: Rich text fields store one HTML string and cannot map attributes.")
}

var (
	hrefControls = regexp.MustCompile(`[\x00-\x20\x7f]+`)
	hrefSchemeRe = regexp.MustCompile(`^([a-z][a-z0-9+.\-]*):`)
)

// stylesheetURL is Href::safe without mailto and tel: no scheme, or http or https, once
// whitespace and control characters are dropped.
func stylesheetURL(u string) bool {
	compact := strings.ToLower(hrefControls.ReplaceAllString(u, ""))
	m := hrefSchemeRe.FindStringSubmatch(compact)
	return m == nil || m[1] == "http" || m[1] == "https"
}

var (
	emptyHTMLTags   = regexp.MustCompile(`<[a-zA-Z/!?][^>]*>`)
	emptyHTMLBlanks = regexp.MustCompile(`[ \t\n\r\f\x0B]|\x{A0}|&nbsp;|&#160;|&#[xX][aA]0;`)
	contentTags     = []string{"img", "iframe", "hr", "table", "input", "video", "audio", "svg", "object", "embed"}
)

// isEmptyHTML is HtmlSanitizer::isEmpty (the client's isEmptyHtml), step by step, on bytes:
//
//  1. remove comments `<!--` … `-->` (shortest match);
//  2. a `<` followed, ASCII case ignored, by img, iframe, hr, table, input, video, audio, svg,
//     object or embed and then by space, tab, LF, CR, FF, `/` or `>` is content;
//  3. remove tags matching `<[a-zA-Z/!?][^>]*>`;
//  4. remove space, \t, \n, \r, \f, \v, U+00A0 and `&nbsp;`, `&#160;`, `&#xA0;` (x and hex digit
//     in either case);
//  5. empty iff nothing remains.
func isEmptyHTML(s string) bool {
	if s == "" {
		return true
	}
	s = removeComments(s)
	for i := strings.IndexByte(s, '<'); i >= 0; {
		rest := s[i+1:]
		for _, name := range contentTags {
			if len(rest) > len(name) && strings.EqualFold(rest[:len(name)], name) &&
				strings.IndexByte(" \t\n\r\f/>", rest[len(name)]) >= 0 {
				return false
			}
		}
		j := strings.IndexByte(rest, '<')
		if j < 0 {
			break
		}
		i += 1 + j
	}
	s = emptyHTMLTags.ReplaceAllString(s, "")
	return emptyHTMLBlanks.ReplaceAllString(s, "") == ""
}

// removeComments drops each "<!--" ... "-->" comment, shortest match (preg_replace /<!--.*?-->/s).
func removeComments(s string) string {
	var b strings.Builder
	for {
		start := strings.Index(s, "<!--")
		if start < 0 {
			break
		}
		end := strings.Index(s[start+4:], "-->")
		if end < 0 {
			break
		}
		b.WriteString(s[:start])
		s = s[start+4+end+3:]
	}
	if b.Len() == 0 {
		return s
	}
	b.WriteString(s)
	return b.String()
}

// scrubHTML drops NUL bytes and makes each invalid UTF-8 byte U+FFFD (HtmlSanitizer::scrub):
// dropping a byte could merge an attribute into its neighbour.
func scrubHTML(s string) string {
	s = strings.ReplaceAll(s, "\x00", "")
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteRune(utf8.RuneError)
		} else {
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// richClean is one rich text value cleaned: the HTML, null (html "" and null true), or the limit
// it breaks.
type richClean struct {
	html      string
	null      bool
	violation string // "", "bytes", "depth", "elements" or "attributes"
}

// richText is a form's rich text cleaning for one request: Env's sanitiser and limits, and every
// value cleaned so far, so validation, fill and hydration clean a value once and cannot disagree.
type richText struct {
	sanitize func(string) string
	maxBytes int
	scan     htmlscan.Limits
	logger   *slog.Logger
	memo     map[string]richClean
}

// useRichText sets up the root's rich text cleaning from env. A form with a RichText field needs
// env.Sanitize (errNoSanitizer otherwise); one without needs nothing.
func (f *Form) useRichText(env Env) error {
	r := f.root()
	if !slices.ContainsFunc(r.declarations(), func(d declared) bool { return d.fld.typ == "richText" }) {
		return nil
	}
	if env.Sanitize == nil {
		return errNoSanitizer
	}
	maxBytes, scan := env.HTMLLimits.resolved()
	logger := env.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if r.rich == nil || r.rich.maxBytes != maxBytes || r.rich.scan != scan {
		r.rich = &richText{memo: map[string]richClean{}}
	}
	r.rich.sanitize, r.rich.maxBytes, r.rich.scan, r.rich.logger = env.Sanitize, maxBytes, scan, logger
	return nil
}

// clean is HtmlSanitizer::clean with brume-go's limits (ruling G4b-R2), memoised: NUL dropped
// and invalid UTF-8 replaced, the input's bytes checked, the host's sanitiser run, an empty
// result null, then the result's bytes, depth, elements and attributes checked.
func (rt *richText) clean(input string) richClean {
	if input == "" {
		return richClean{null: true}
	}
	if c, ok := rt.memo[input]; ok {
		return c
	}
	c := rt.cleanUncached(input)
	rt.memo[input] = c
	return c
}

func (rt *richText) cleanUncached(input string) richClean {
	if rt.maxBytes > 0 && len(input) > rt.maxBytes {
		return richClean{violation: "bytes"}
	}
	out := rt.sanitize(scrubHTML(input))
	if isEmptyHTML(out) {
		return richClean{null: true}
	}
	if rt.maxBytes > 0 && len(out) > rt.maxBytes {
		return richClean{violation: "bytes"}
	}
	if v := htmlscan.Measure(out, rt.scan); v != "" {
		return richClean{violation: v}
	}
	return richClean{html: out}
}

// isEmptyDocument is RichText::isEmptyDocument: within the limits, and empty-looking or cleaned
// to nothing. Over-limit input is never empty, so it reaches the limit rule.
func (rt *richText) isEmptyDocument(input string) bool {
	c := rt.clean(input)
	return c.violation == "" && (isEmptyHTML(input) || c.null)
}

// richString is a rich text value as a string (RichText::string): a string as is, a number or
// fmt.Stringer (or time) as editorText says; ok is false for anything else.
func richString(v any) (string, bool) {
	s, ok := editorText(v).(string)
	return s, ok
}

// richValue is a stored, Value or default rich text value as the editor gets it
// (RichText::normalizeValue): cleaned, or null (with a warning) over the limits.
func (fld *Field) richValue(v any) (any, error) {
	s, ok := richString(v)
	if !ok || s == "" {
		return nil, nil
	}
	rt := fld.form.pageForm().rich
	if rt == nil {
		return nil, errNoSanitizer
	}
	c := rt.clean(s)
	if c.violation != "" {
		rt.logger.Warn("Brume rich text value over the brume.html limits was not sent to the editor.", "field", fld.path(), "reason", c.violation)
		return nil, nil
	}
	if c.null {
		return nil, nil
	}
	return c.html, nil
}

// richFill is the value RichText::fill writes for v, or write false to leave the column alone:
// an empty value never overwrites a stored value over the limits (it was sent as null, so null
// means "untouched").
func (fld *Field) richFill(rec source.Record, v any) (value any, write bool, err error) {
	rt := fld.form.pageForm().rich
	if rt == nil {
		return nil, false, errNoSanitizer
	}
	s, _ := richString(v)
	c := rt.clean(s)
	if c.violation != "" {
		return nil, false, errors.New("brume: a rich text value over the limits reached Fill (" + c.violation + ")")
	}
	if c.null {
		stored := recordGet(rec, fld.columnName())
		if b, ok := stored.([]byte); ok {
			stored = string(b)
		}
		if s, ok := stored.(string); ok && s != "" && rt.clean(s).violation != "" {
			return nil, false, nil
		}
		return nil, true, nil
	}
	return c.html, true, nil
}
