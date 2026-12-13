package form

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	hrefForbidden   = regexp.MustCompile(`[\x00-\x20\x7f\\]`)
	hrefHTTP        = regexp.MustCompile(`(?i)^https?://[^/?#]`)
	hrefIPv6Host    = regexp.MustCompile(`^\[[0-9a-fA-F:.]+\]$`)
	hrefBadHostByte = regexp.MustCompile(`[\x00-\x20#/:<>?@\[\\\]^|%]`)
)

// isButtonHref is brume-laravel's ButtonNode::isHref, the renderer's isButtonHref: an absolute
// http or https URL with a host, or a path with a single leading slash. No whitespace, control
// character or backslash anywhere; so no "//host", "mailto:", "tel:" or "javascript:". It is
// stricter than page.SafeHref.
func isButtonHref(href string) bool {
	if hrefForbidden.MatchString(href) {
		return false
	}
	if strings.HasPrefix(href, "/") {
		return !strings.HasPrefix(href, "//")
	}
	if !hrefHTTP.MatchString(href) {
		return false
	}
	host, ok := urlHost(href)
	// The browser's URL parser refuses hosts with these characters; a bracketed IPv6 literal is
	// the only use of "[".
	return ok && host != "" && (hrefIPv6Host.MatchString(host) || !hrefBadHostByte.MatchString(host))
}

// urlHost is the host PHP's parse_url finds in an "http(s)://" URL with no whitespace or
// backslash: the authority up to "/", "?" or "#", after the last "@", before a port. ok is false
// where parse_url fails: a port that is not digits or is over 65535.
func urlHost(href string) (host string, ok bool) {
	authority := href[strings.Index(href, "://")+3:]
	if i := strings.IndexAny(authority, "/?#"); i >= 0 {
		authority = authority[:i]
	}
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		authority = authority[i+1:]
	}
	host, port := authority, ""
	if strings.HasPrefix(authority, "[") {
		if end := strings.Index(authority, "]"); end >= 0 {
			host, port = authority[:end+1], authority[end+1:]
			if port != "" && port[0] != ':' {
				return "", false
			}
			port = strings.TrimPrefix(port, ":")
		}
	} else if i := strings.LastIndex(authority, ":"); i >= 0 {
		host, port = authority[:i], authority[i+1:]
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 0 || n > 65535 || strings.TrimLeft(port, "0123456789") != "" {
			return "", false
		}
	}
	return host, true
}
