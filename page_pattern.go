package brume

import (
	"net/http"
	"regexp"
	"strings"
)

var pagePattern = regexp.MustCompile(`^(/[^{}]+?)/\{([a-zA-Z_][a-zA-Z0-9_]*)\}$`)

// PagePattern registers a detail page such as /reports/{id}. Read the final
// segment with r.PathValue("id"). Literal routes always take precedence.
func (a *Admin) PagePattern(pattern, title string, build func(*http.Request) (PageNode, error), opts ...RouteOption) {
	m := pagePattern.FindStringSubmatch(normalizeURI(pattern))
	if m == nil || build == nil || strings.Contains(m[1]+"/", "/_brume/") || strings.Contains(m[1]+"/", "//") {
		panic("brume: invalid page pattern " + pattern)
	}
	rt := &route{title: title, build: build, param: m[2]}
	for _, o := range opts {
		o(rt)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.details[m[1]] != nil {
		panic("brume: ambiguous page pattern " + pattern)
	}
	a.details[m[1]] = rt
}

// Caller holds a.mu. Grid and Resource lookup must continue to use literal routes.
func (a *Admin) pageAt(path string) *route {
	if rt := a.routes[path]; rt != nil {
		return rt
	}
	i := strings.LastIndexByte(path, '/')
	if i <= 0 {
		return nil
	}
	id := path[i+1:]
	if id == "" || id == "." || id == ".." || id == "_brume" || strings.ContainsAny(id, "\\\x00") {
		return nil
	}
	return a.details[path[:i]]
}
