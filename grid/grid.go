// Package grid builds Brume list pages (the "list" PageNode) over a source.DataSource: columns
// and their displays, sorting, quick search, paging and the URL state behind them. It copies
// brume-laravel's Grid; package brume serves it with Admin.Grid.
//
// Hosts declare a grid inside Admin.Grid's build func with the builder methods (Source, Column,
// Filters, RowAction, Deletable, Exportable...). Env, State, ParseState, Envelope,
// ServeEndpoint, the Endpoint constants, WriteError and ErrPastEnd are plumbing used by
// brume.Admin.Grid; hosts declare grids through the builder methods only. These may change
// before v0.2.
package grid

import (
	"context"
	"errors"
	"fmt"
	"github.com/brume-ui/brume-go/page"
	"net/http"
	"slices"
	"strconv"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/source"
)

// defaultPerPageOptions are the 每頁 {n} 筆 choices when PerPage gives none.
var defaultPerPageOptions = []int{10, 20, 50, 100}

// Grid is a list page declaration. Admin.Grid creates one per request with New and hands it to
// the page's build func; declaration mistakes panic, as they are found while developing.
//
// A Grid serves one request: Envelope and ServeEndpoint keep what they read for it (a TreeView's
// rows, read once per request), so a Grid must not be kept and shared across requests or used
// from several goroutines. Build a new one for each request.
type Grid struct {
	toolbar            []page.Node
	rowTools           []RowTool
	groups             []columnGroup
	title, description string
	id                 string
	src                source.DataSource
	perPage            int
	perPageOptions     []int
	defaultSort        *source.Order
	searchFields       []string
	searchPlaceholder  string
	empty              map[string]any
	columns            []*Column
	filters            *Filters
	actions            []*Action // row, batch and tool actions, in declaration order
	deletable          bool
	deleteHook         func(ctx context.Context, rows []source.Record) error
	deleteUsing        func(ctx context.Context, rows []source.Record) (*Feedback, error)
	exportable         bool
	exportFilename     string // "" for "<title>-2006-01-02-150405"
	quickFields        func(f *form.Form)
	quickSave          func(w http.ResponseWriter, r *http.Request, fields func(f *form.Form))
	orderDecl          *orderDecl // Orderable or TreeView; nil for neither
	reorderLabel       string     // ReorderLabel; "" for the default
	tree               *treeDecl  // TreeView; nil for a flat list
	orderSaved         func(ctx context.Context, changed []string) error
	builtTree          *hierarchy // the tree read for this request (see treeRows)
}

// New starts a grid titled title, 20 rows a page out of [10, 20, 50, 100].
func New(title string) *Grid {
	return &Grid{title: title, perPage: 20, perPageOptions: defaultPerPageOptions, filters: newFilters()}
}

// ID sets the gridId, the key the page remembers per-grid choices (hidden columns) under, so it
// must stay stable. Admin.Grid defaults it to the page path without its leading slash, e.g.
// "admin/orders".
func (g *Grid) ID(id string) *Grid { g.id = id; return g }

// Description sets the text under the title.
func (g *Grid) Description(s string) *Grid { g.description = s; return g }

// Source sets where the rows come from. Its base scope bounds everything the grid shows or acts on.
func (g *Grid) Source(s source.DataSource) *Grid { g.src = s; return g }

// BindProfile checks the configured source and scopes even explicitly assigned grid IDs.
func (g *Grid) BindProfile(name string, allow func(source.DataSource) bool) error {
	if !allow(g.src) {
		return errors.New("brume: grid source belongs to another profile")
	}
	g.id = name + ":" + g.id
	return nil
}

// PerPage sets the default rows a page and, when given, the per-page options (else 10, 20, 50
// and 100). The default is always one of the options: the list is merged, de-duplicated and
// sorted.
func (g *Grid) PerPage(def int, options ...int) *Grid {
	if def < 1 || slices.ContainsFunc(options, func(n int) bool { return n < 1 }) {
		panic(fmt.Sprintf("brume: PerPage takes positive numbers, not %d %v", def, options))
	}
	g.perPage = def
	if len(options) > 0 {
		g.perPageOptions = slices.Clone(options)
	}
	return g
}

// DefaultSort is the order when the URL asks for none. It is applied on the server only and not
// reported in query.sort, so the header's sort cycle can get back to "unsorted". field need not
// be a Sortable column: it is the source's field name as given.
func (g *Grid) DefaultSort(field string, desc bool) *Grid {
	g.defaultSort = &source.Order{Field: field, Desc: desc}
	return g
}

// QuickSearch searches fields with ?q=: a case-insensitive "contains" on each, joined with OR.
// With sqlsource on PostgreSQL the fields must be text columns (it has no lower(integer)).
// placeholder "" leaves the search box's hint to the page.
func (g *Grid) QuickSearch(placeholder string, fields ...string) *Grid {
	if len(fields) == 0 {
		panic("brume: QuickSearch needs at least one field, e.g. QuickSearch(\"\", \"name\", \"email\")")
	}
	g.searchPlaceholder = placeholder
	g.searchFields = slices.Clone(fields)
	return g
}

// Empty sets what the list says when it has no rows and no search or filter applies.
func (g *Grid) Empty(title, description string) *Grid {
	g.empty = map[string]any{"title": title, "description": description}
	return g
}

// Column declares a column showing the row field key under the heading label, and returns it
// for configuration. Keys are unique; "_meta" is reserved. A column keyed "id" shows the row's
// id: it is written last, and Display, Label, Image, Downloadable and Table panic on it.
func (g *Grid) Column(key, label string) *Column {
	if key == "_meta" {
		panic("brume: a column cannot be keyed \"_meta\": each row sends its links and contents under that key")
	}
	if slices.ContainsFunc(g.columns, func(c *Column) bool { return c.key == key }) {
		panic(fmt.Sprintf("brume: the grid already has a column %q", key))
	}
	c := &Column{key: key, label: label, hideable: true}
	g.columns = append(g.columns, c)
	return c
}

// perPageChoices is the per-page options with the default merged in, ascending.
func (g *Grid) perPageChoices() []int {
	choices := append(slices.Clone(g.perPageOptions), g.perPage)
	slices.Sort(choices)
	return slices.Compact(choices)
}

func (g *Grid) isPerPageChoice(n int) bool { return slices.Contains(g.perPageChoices(), n) }

func (g *Grid) searchable() bool { return len(g.searchFields) > 0 }

func (g *Grid) sortableColumn(key string) *Column {
	for _, c := range g.columns {
		if c.key == key && c.sortable {
			return c
		}
	}
	return nil
}

// Envelope builds the list page (the "list" PageNode) for st, as Admin.Grid renders it, and
// reports the last page. A page past the end is answered with the last page, or with
// ErrPastEnd when env.RedirectPastEnd is set. Call it on a Grid built for this request (see Grid).
//
// Plumbing used by brume.Admin.Grid; hosts declare grids through the builder methods only.
// These may change before v0.2.
func (g *Grid) Envelope(ctx context.Context, env Env, st State) (page map[string]any, lastPage int, err error) {
	if g.src == nil {
		return nil, 0, errors.New("brume: the grid has no Source")
	}
	g.filters.check()
	g.checkActions()
	g.checkEditors()
	ordering := g.ordering()
	g.checkTreeLayout()
	st = g.correct(st)

	ep := endpoints(env.BaseURL, ordering != nil && env.can("update"))
	// Without the endpoint nothing could run them, so no actions are offered.
	var rowActions []*Action
	if ep != nil {
		rowActions = g.allowedActions(ctx, env, targetRow)
	}
	var rows []map[string]any
	var pagination map[string]any
	if ordering != nil && ordering.mode == "tree" {
		// Every row of the Source at once, depth first: one page holding them all.
		if rows, err = g.treeRowsSchema(ctx, rowActions, env.EditURL); err != nil {
			return nil, 0, err
		}
		lastPage = 1
		pagination = map[string]any{"page": 1, "perPage": max(1, len(rows)), "total": len(rows), "lastPage": 1}
	} else {
		q := g.query(st)
		res, err := g.src.Query(ctx, q)
		if err != nil {
			return nil, 0, err
		}
		lastPage = max(1, (res.Total+st.PerPage-1)/st.PerPage)
		if st.Page > lastPage {
			if env.RedirectPastEnd {
				return nil, lastPage, ErrPastEnd
			}
			st.Page = lastPage
			q.Offset = (lastPage - 1) * st.PerPage
			if res, err = g.src.Query(ctx, q); err != nil {
				return nil, 0, err
			}
		}
		rows = make([]map[string]any, 0, len(res.Rows))
		for _, r := range res.Rows {
			row, err := g.row(r, rowActions, env.EditURL)
			if err != nil {
				return nil, 0, err
			}
			rows = append(rows, row)
		}
		pagination = map[string]any{"page": st.Page, "perPage": st.PerPage, "total": res.Total, "lastPage": lastPage}
	}
	columns := make([]map[string]any, len(g.columns))
	for i, c := range g.columns {
		columns[i] = c.schema(env.Locale, c.editor != nil && !env.mayEdit(c))
	}

	page = map[string]any{
		"type":           "list",
		"title":          g.title,
		"gridId":         g.id,
		"columns":        columns,
		"rows":           rows,
		"pagination":     pagination,
		"query":          stateQuery(st),
		"perPageOptions": g.perPageChoices(),
		"appliedFilters": g.appliedFilters(ctx, env, st),
		"actions":        g.actionsSchema(ctx, env, ep != nil),
	}
	if g.description != "" {
		page["description"] = g.description
	}
	if g.searchable() {
		// An object even without a placeholder.
		qs := map[string]any{}
		if g.searchPlaceholder != "" {
			qs["placeholder"] = g.searchPlaceholder
		}
		page["quickSearch"] = qs
	}
	g.filters.addSchema(page, env.Locale)
	g.addTools(page, env.Locale)
	if ep != nil {
		page["endpoints"] = ep
		if g.exportable && env.can("export") {
			page["export"] = map[string]any{"url": endpointBase(env.BaseURL) + "/_brume/export"}
		}
		// Dragging needs update: without it the reorder endpoint is left out, and a list's
		// ordering with it (a tree keeps its ordering, which is what lays its rows out as a tree).
		if _, reorder := ep["reorder"]; ordering != nil && (ordering.mode == "tree" || reorder) {
			page["ordering"] = ordering.schema()
		}
	}
	if g.empty != nil {
		page["empty"] = g.empty
	}
	if qc := g.quickCreateSchema(env); qc != nil {
		page["quickCreate"] = qc
	}
	if env.Resource != nil {
		page["resource"] = env.Resource.schema()
	}
	return page, lastPage, nil
}

// correct holds a hand-built state to what ParseState would allow.
func (g *Grid) correct(st State) State {
	st.Page = min(max(st.Page, 1), maxPage)
	if !g.isPerPageChoice(st.PerPage) {
		st.PerPage = g.perPage
	}
	if st.Sort != nil && g.sortableColumn(st.Sort.Field) == nil {
		st.Sort = nil
	}
	if !g.searchable() {
		st.Q = ""
	}
	st.Scope = g.filters.scopeKey(st.Scope)
	st.Filters = g.filters.corrected(st.Filters)
	return st
}

// query is the source query for st. A sort ends with the key so ties keep a stable order; with
// no sort and no DefaultSort the declared ordering (Orderable, TreeView) orders the rows, else
// the key ascending.
func (g *Grid) query(st State) source.Query {
	key := g.src.Key().Field
	q := source.Query{Conditions: g.filters.conditions(st), Offset: (st.Page - 1) * st.PerPage, Limit: st.PerPage}
	if st.Q != "" {
		q.Search = &source.Search{Term: st.Q, Fields: slices.Clone(g.searchFields)}
	}
	sort := st.Sort
	if sort == nil {
		sort = g.defaultSort
	}
	switch {
	case sort == nil && g.orderDecl != nil:
		q.Sort = g.orderingSort()
	case sort == nil:
		q.Sort = []source.Order{{Field: key}}
	default:
		q.Sort = []source.Order{*sort}
		if sort.Field != key {
			q.Sort = append(q.Sort, source.Order{Field: key})
		}
	}
	return q
}

// stateQuery is page.query: what the list applied, which the page treats as the truth.
func stateQuery(st State) map[string]any {
	out := map[string]any{"perPage": st.PerPage, "filters": st.Filters}
	if st.Sort != nil {
		dir := "asc"
		if st.Sort.Desc {
			dir = "desc"
		}
		out["sort"] = map[string]any{"key": st.Sort.Field, "direction": dir}
	}
	if st.Q != "" {
		out["q"] = st.Q
	}
	if st.Scope != "" {
		out["scope"] = st.Scope
	}
	return out
}

// appliedFilters are the chips over the list: the quick-search term first, then the scope and
// each filter value.
func (g *Grid) appliedFilters(ctx context.Context, env Env, st State) []map[string]any {
	chips := []map[string]any{}
	if st.Q != "" {
		chips = append(chips, map[string]any{"key": "q", "label": i18n.T(env.Locale, "grid.search", nil), "display": st.Q})
	}
	return append(chips, g.filters.chips(ctx, env, st)...)
}

// row is one Row: each column's value, _meta with only its non-empty sub-maps (href, content,
// raw, depth, actions), and the id, written last so nothing a column holds can replace the row's
// identity. rowActions are the row actions the user may run, for _meta.actions; editURL (nil for
// none) gives _meta.editUrl.
func (g *Grid) row(r source.Record, rowActions []*Action, editURL func(rec source.Record, id string) string) (map[string]any, error) {
	row := make(map[string]any, len(g.columns)+2)
	href := map[string]any{}
	content := map[string]any{}
	raw := map[string]any{}
	depth := map[string]any{}
	for _, c := range g.columns {
		v, err := c.cellValue(r)
		if err != nil {
			return nil, err
		}
		row[c.key] = v
		if c.href != nil {
			if h := c.href(r); h != "" && safeHref(h) {
				href[c.key] = h
			}
		}
		if c.content != nil {
			if ct := c.content(r); ct.node != nil {
				if ct.err != nil {
					return nil, fmt.Errorf("brume: column %q: %w", c.key, ct.err)
				}
				content[c.key] = ct.node
			}
		}
		if c.treeDepth != "" {
			d, err := c.treeDepthOf(r)
			if err != nil {
				return nil, err
			}
			depth[c.key] = d
		}
		// The value the editor starts from, when Display changed what the cell shows.
		if c.editor != nil && c.value != nil {
			raw[c.key] = normalize(c.fieldValue(r))
		}
	}
	id, err := g.rowID(r)
	if err != nil {
		return nil, err
	}
	row["id"] = id
	meta := map[string]any{}
	if len(href) > 0 {
		meta["href"] = href
	}
	if len(content) > 0 {
		meta["content"] = content
	}
	if len(raw) > 0 {
		meta["raw"] = raw
	}
	if len(depth) > 0 {
		meta["depth"] = depth
	}
	// Left out means every row action; an empty list (none on this row) is still sent.
	if keys := rowActionKeys(rowActions, r); keys != nil {
		meta["actions"] = keys
	}
	if editURL != nil {
		key, _ := source.NormalizeKey(g.src.Key(), r[g.src.Key().Field]) // rowID checked it
		if u := editURL(r, key); u != "" {
			meta["editUrl"] = u
		}
	}
	tools := map[string]string{}
	for _, tool := range g.rowTools {
		if u := tool.URL(r); u != "" {
			if !safeHref(u) {
				return nil, fmt.Errorf("brume: unsafe row tool URL for %s", tool.Key)
			}
			tools[tool.Key] = u
		}
	}
	if len(tools) > 0 {
		meta["tools"] = tools
	}
	if len(meta) > 0 {
		row["_meta"] = meta
	}
	return row, nil
}

// rowID is the row's key as row.id: a JSON number for an integer key, else a string.
func (g *Grid) rowID(r source.Record) (any, error) {
	k := g.src.Key()
	id, ok := source.NormalizeKey(k, r[k.Field])
	if !ok {
		return nil, fmt.Errorf("brume: a row's key %q is %#v, which cannot be a row id", k.Field, r[k.Field])
	}
	if k.Integer {
		return strconv.ParseInt(id, 10, 64)
	}
	return id, nil
}
