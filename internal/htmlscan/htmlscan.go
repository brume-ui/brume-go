// Package htmlscan measures sanitised HTML against brume's rich text limits (ruling G4b-R2): how
// deep elements nest, how many there are, and how large their attributes are.
//
// It reads the HTML with a forward-only, byte-level scan of its tags, the one brume-laravel's
// TagScanner uses (L:src/Html/TagScanner.php): comments, `<!…>` and `<?…>` are skipped, quoted
// attribute values may contain `>`, and the content of script and style is raw text. An
// unterminated comment, tag, quote or raw-text element ends the scan: to a parser the rest is not
// markup either. Nesting follows the tags as written: void elements and `/>` do not nest, an end
// tag closes up to its open element, and an end tag with none open is ignored. Every byte is
// visited a bounded number of times.
//
// It is not a parser. Laravel measures libxml's tree of the input; brume-go measures the host
// sanitiser's output, which is well-formed in practice, so the two agree on everything a
// sanitiser emits.
package htmlscan

import (
	"html"
	"strings"
)

// Limits are the largest values Measure accepts; 0 (or less) is no limit.
type Limits struct {
	MaxDepth          int // nesting of elements; a top-level element is at depth 1
	MaxElements       int // elements in the document
	MaxAttributeBytes int // bytes of one attribute value, entities decoded
	MaxClasses        int // classes in one class attribute
}

// voids are the HTML void elements: they never have content, so they never nest.
var voids = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true,
}

// Measure is the first limit doc passes, in document order: "depth", "elements" or
// "attributes"; "" when it is within all of them. For each start tag the attributes are checked
// first, then the element count, then the depth.
//
// "attributes" is an attribute value over MaxAttributeBytes, more than MaxClasses classes in a
// class attribute, or a tag with more words (runs of bytes other than whitespace, `/`, quotes and
// `>`) than MaxAttributeBytes/8, at least 256 (brume-laravel's MeasuringLexer).
func Measure(doc string, l Limits) string {
	maxWords := 0
	if l.MaxAttributeBytes > 0 {
		maxWords = max(256, l.MaxAttributeBytes/8)
	}
	var open []string
	elements := 0
	n := len(doc)
	pos := 0
	for {
		lt := nextTag(doc, pos)
		if lt < 0 {
			return ""
		}
		next := doc[lt+1]
		if next == '!' || next == '?' {
			var end int
			if strings.HasPrefix(doc[lt:], "<!--") {
				if end = strings.Index(doc[lt+4:], "-->"); end < 0 {
					return ""
				}
				pos = lt + 4 + end + 3
			} else {
				if end = strings.IndexByte(doc[lt+2:], '>'); end < 0 {
					return ""
				}
				pos = lt + 2 + end + 1
			}
			continue
		}
		closing := next == '/'
		nameStart := lt + 1
		if closing {
			nameStart = lt + 2
			if nameStart >= n || !isAlpha(doc[nameStart]) {
				pos = lt + 2
				continue
			}
		}
		nameEnd := nameStart
		for nameEnd < n && !strings.ContainsRune(" \t\n\r\f/>", rune(doc[nameEnd])) {
			nameEnd++
		}
		name := asciiLower(doc[nameStart:nameEnd])
		// The tag ends at the first `>` outside quotes.
		gt := nameEnd
		for {
			j := strings.IndexAny(doc[gt:], `>"'`)
			if j < 0 {
				return ""
			}
			gt += j
			if doc[gt] == '>' {
				break
			}
			c := strings.IndexByte(doc[gt+1:], doc[gt])
			if c < 0 {
				return ""
			}
			gt += 1 + c + 1
		}
		pos = gt + 1

		if closing {
			for i := len(open) - 1; i >= 0; i-- {
				if open[i] == name {
					open = open[:i]
					break
				}
			}
			continue
		}
		selfClosed := doc[gt-1] == '/'
		if v := attributesViolation(doc[lt:gt+1], doc[nameEnd:gt], l, maxWords); v != "" {
			return v
		}
		elements++
		if l.MaxElements > 0 && elements > l.MaxElements {
			return "elements"
		}
		if l.MaxDepth > 0 && len(open)+1 > l.MaxDepth {
			return "depth"
		}
		if selfClosed || voids[name] {
			continue
		}
		open = append(open, name)
		if name == "script" || name == "style" {
			end := indexFold(doc, pos, "</"+name)
			if end < 0 {
				return ""
			}
			pos = end
		}
	}
}

// nextTag is the offset of the next `<` at or after pos that a letter, `/`, `!` or `?` follows,
// or -1.
func nextTag(doc string, pos int) int {
	for pos < len(doc) {
		i := strings.IndexByte(doc[pos:], '<')
		if i < 0 {
			return -1
		}
		lt := pos + i
		if lt+1 < len(doc) {
			if c := doc[lt+1]; isAlpha(c) || c == '/' || c == '!' || c == '?' {
				return lt
			}
		}
		pos = lt + 1
	}
	return -1
}

// attributesViolation is "attributes" when the tag (from `<` to `>`) holds too many words, or
// its attributes (attrs, the text after the name) a value or class list over the limits.
func attributesViolation(tag, attrs string, l Limits, maxWords int) string {
	if maxWords > 0 && len(tag) > 2*maxWords && words(tag) > maxWords {
		return "attributes"
	}
	if l.MaxAttributeBytes <= 0 && l.MaxClasses <= 0 {
		return ""
	}
	violation := ""
	eachAttribute(attrs, func(name, value string) bool {
		value = html.UnescapeString(value)
		if l.MaxAttributeBytes > 0 && len(value) > l.MaxAttributeBytes {
			violation = "attributes"
			return false
		}
		// More than n classes take at least 2n + 1 bytes.
		if l.MaxClasses > 0 && name == "class" && len(value) > 2*l.MaxClasses &&
			len(strings.FieldsFunc(value, isPCRESpace)) > l.MaxClasses {
			violation = "attributes"
			return false
		}
		return true
	})
	return violation
}

// words counts the runs of bytes other than whitespace, `/`, quotes and `>` in s.
func words(s string) int {
	count, in := 0, false
	for i := 0; i < len(s); i++ {
		sep := strings.IndexByte(" \t\n\r\f/\"'>", s[i]) >= 0
		if !sep && !in {
			count++
		}
		in = !sep
	}
	return count
}

// eachAttribute calls fn with each attribute of a start tag's text after its name (without the
// closing `>`), its name lowercased and its value as written (unquoted), until fn returns false.
func eachAttribute(s string, fn func(name, value string) bool) {
	i := 0
	for i < len(s) {
		if isSpace(s[i]) || s[i] == '/' {
			i++
			continue
		}
		start := i
		for i < len(s) && !isSpace(s[i]) && s[i] != '/' && s[i] != '=' {
			if q := s[i]; q == '"' || q == '\'' {
				// The scan read a quote here as quoting; so does this.
				j := strings.IndexByte(s[i+1:], q)
				if j < 0 {
					i = len(s)
					break
				}
				i += 1 + j + 1
				continue
			}
			i++
		}
		name := asciiLower(s[start:i])
		k := i
		for k < len(s) && isSpace(s[k]) {
			k++
		}
		value := ""
		if k < len(s) && s[k] == '=' {
			k++
			for k < len(s) && isSpace(s[k]) {
				k++
			}
			if k < len(s) && (s[k] == '"' || s[k] == '\'') {
				q := s[k]
				j := strings.IndexByte(s[k+1:], q)
				if j < 0 {
					value, k = s[k+1:], len(s)
				} else {
					value, k = s[k+1:k+1+j], k+1+j+1
				}
			} else {
				v := k
				for k < len(s) && !isSpace(s[k]) {
					k++
				}
				value = s[v:k]
			}
			i = k
		}
		if !fn(name, value) {
			return
		}
	}
}

// indexFold is the offset of needle (lowercase ASCII) in doc at or after from, ASCII case
// ignored, or -1.
func indexFold(doc string, from int, needle string) int {
	for i := from; i+len(needle) <= len(doc); i++ {
		j := strings.IndexByte(doc[i:], '<')
		if j < 0 {
			return -1
		}
		i += j
		if i+len(needle) <= len(doc) && asciiLower(doc[i:i+len(needle)]) == needle {
			return i
		}
	}
	return -1
}

func isAlpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// isSpace is HTML's ASCII whitespace: space, tab, LF, FF, CR.
func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }

// isPCRESpace is PCRE's \s without the u flag: space, tab, LF, VT, FF, CR.
func isPCRESpace(r rune) bool { return r == ' ' || r >= '\t' && r <= '\r' }

// asciiLower lowercases ASCII letters only, so byte offsets never change.
func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}
