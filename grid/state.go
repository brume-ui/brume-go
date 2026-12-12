package grid

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/source"
)

// State is the list a request asks for (page, per_page, sort, q, scope, filter[*]), corrected
// to what the grid allows. Invalid values never fail the request: they fall back to the
// defaults (brume-ui packages/schema/docs/url-params.md).
//
// Plumbing used by brume.Admin.Grid; hosts declare grids through the builder methods only.
// These may change before v0.2.
type State struct {
	Page    int
	PerPage int
	Sort    *source.Order // only a sort the URL asked for; DefaultSort is applied but not echoed
	Q       string        // the trimmed quick-search term, "" for none
	Scope   string
	Filters map[string]any // usable filter values (defaults included), by filter key
	// FilterParamSeen reports a filter parameter of any shape in the URL ("filter=" included),
	// which turns every filter default off.
	FilterParamSeen bool
}

// maxPage is the largest page ParseState reads (9 digits); a page this far is past the end anyway.
const maxPage = 999_999_999

var (
	pageParam    = regexp.MustCompile(`^[1-9][0-9]*$`)
	perPageParam = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)
)

// ParseState reads the list state from a request's query: page and per_page as positive
// integers (per_page one of the options), sort as key or -key of a Sortable column, q only
// when QuickSearch is declared, scope only when declared, and filter[...] per each filter's
// input, with the defaults only when no filter parameter is present. Anything else falls back to
// its default silently.
//
// Plumbing used by brume.Admin.Grid; hosts declare grids through the builder methods only.
// These may change before v0.2.
func (g *Grid) ParseState(v url.Values) State {
	raws, seen := filterParams(v)
	return State{
		Page:            parsePage(lastValue(v, "page")),
		PerPage:         g.parsePerPage(lastValue(v, "per_page")),
		Sort:            g.parseSort(lastValue(v, "sort")),
		Q:               g.parseSearch(v),
		Scope:           g.filters.scopeKey(lastValue(v, "scope")),
		Filters:         g.filters.values(raws, seen),
		FilterParamSeen: seen,
	}
}

// lastValue is the value PHP keeps for a repeated plain parameter: the last one.
func lastValue(v url.Values, key string) string {
	if vals := v[key]; len(vals) > 0 {
		return vals[len(vals)-1]
	}
	return ""
}

func parsePage(s string) int {
	if !pageParam.MatchString(s) {
		return 1
	}
	// The first 9 digits, as Laravel's substr($page, 0, 9): the offset cannot overflow.
	n, _ := strconv.Atoi(s[:min(len(s), 9)])
	return n
}

func (g *Grid) parsePerPage(s string) int {
	if perPageParam.MatchString(s) {
		n, _ := strconv.Atoi(s)
		if g.isPerPageChoice(n) {
			return n
		}
	}
	return g.perPage
}

func (g *Grid) parseSort(s string) *source.Order {
	if s == "" {
		return nil
	}
	key, desc := strings.CutPrefix(s, "-")
	if g.sortableColumn(key) == nil {
		return nil
	}
	return &source.Order{Field: key, Desc: desc}
}

func (g *Grid) parseSearch(v url.Values) string {
	if !g.searchable() {
		return ""
	}
	return trimSpace(lastValue(v, "q"))
}
