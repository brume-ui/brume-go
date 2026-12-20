package brume

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/source"
)

// Grid registers a list page at uri (relative to the prefix, as Admin.Page) and its endpoints
// under <uri>/_brume: POST actions/{action}, PATCH cells/{id}, GET export, GET
// options/{filter} (a remote filter's choices), POST quick-create (an Admin.Resource's) and GET
// or POST reorder (an Orderable or TreeView grid's; POST needs update). For every request,
// page or endpoint, build declares the grid on a fresh grid.New(title); its gridId defaults to
// the page path without the leading and trailing slashes ("admin/orders"; "admin" for a grid at
// "/"), or "home" when that is empty (a grid at "/" with Prefix "/"). build's errors map as Admin.Page's:
// ErrNotFound, ErrForbidden, anything else a logged 500. With PermissionKey(key) the page and
// its endpoints need <key>.view, and the grid's abilities are checked as <key>.<ability>.
// Without a key the page and endpoints need no view check, but every other ability (delete,
// export, update, an action's Permission...) is still asked of the Authorizer, with an empty
// key: Can(ctx, user, "", ability). The default AllowAll allows them all.
func (a *Admin) Grid(uri, title string, build func(r *http.Request, g *grid.Grid) error, opts ...RouteOption) {
	if build == nil {
		panic("brume: Grid " + uri + " has a nil build func")
	}
	rt := &route{title: title, uri: normalizeURI(uri), grid: build}
	for _, o := range opts {
		o(rt)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.protectExtension(rt.uri)
	a.routes[rt.uri] = rt
}

// gridPath is the page path of a grid route, escaped ("/admin/orders").
func (a *Admin) gridPath(rt *route) string {
	return (&url.URL{Path: a.url(rt.uri)}).EscapedPath()
}

// gridEnv is what the grid of rt needs to know about r.
func (a *Admin) gridEnv(r *http.Request, rt *route) grid.Env {
	st := a.state(r)
	ctx, u, key := r.Context(), st.user, rt.permission
	can := func(ability string) bool {
		if key == "" && ability == "view" {
			// A page without a key needs no view check (Admin.Page's rule).
			return true
		}
		return u != nil && a.authorizer.Can(ctx, u, key, ability)
	}
	env := grid.Env{Locale: st.locale, BaseURL: a.url(rt.uri), Can: can, User: st.user, Logger: a.logger}
	if rt.res != nil && rt.res.dialogs == nil && can("update") {
		edit := a.resourceURLs(rt).edit
		// Asked once, and only when a row is built (most callers never build one).
		editable := sync.OnceValue(func() func(source.Record) bool { return rt.res.editableRows(r) })
		env.EditURL = func(rec source.Record, id string) string {
			if !editAllowed(editable(), rec) {
				return ""
			}
			return edit(id)
		}
	}
	return env
}

// defaultGridID is a grid's default gridId: its page path without the leading and trailing
// slashes ("admin/orders"), or "home" for a page at the root of a root-mounted admin.
func defaultGridID(path string) string {
	if id := strings.Trim(path, "/"); id != "" {
		return id
	}
	return "home"
}

// buildGrid runs rt's build func on a fresh grid. A failed build is answered (as a page, or as
// an ErrorResponse when asJSON) and returns nil.
func (a *Admin) buildGrid(w http.ResponseWriter, r *http.Request, rt *route, asJSON bool) *grid.Grid {
	g := grid.New(rt.title).ID(defaultGridID(a.url(rt.uri)))
	err := rt.grid(r, g)
	if err == nil && a.profile != nil {
		err = g.BindProfile(a.profile.name, a.profile.accepts)
	}
	if err == nil {
		return g
	}
	answer := a.fail
	if asJSON {
		answer = failJSON
	}
	switch {
	case errors.Is(err, ErrNotFound):
		answer(w, r, a.NotFoundPage(r))
	case errors.Is(err, ErrForbidden):
		answer(w, r, a.ForbiddenPage(r))
	default:
		a.logger.Error("brume: build grid", "err", err, "path", r.URL.Path)
		answer(w, r, a.ServerErrorPage(r))
	}
	return nil
}

// failJSON answers an error page as an ErrorResponse whatever the request accepts, as
// brume-laravel answers its _brume endpoints. A 403 varies on the form dialog's header, as
// Laravel's forbidden() sets it on every refusal.
func failJSON(w http.ResponseWriter, _ *http.Request, page PageNode) {
	status := page["status"].(int)
	if status == http.StatusForbidden {
		varyOnForm(w)
	}
	writeJSONError(w, status, page["title"].(string))
}

// varyOnForm adds X-Brume-Form to w's Vary header unless it is there already.
func varyOnForm(w http.ResponseWriter) {
	for _, v := range w.Header().Values("Vary") {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), formHeader) {
				return
			}
		}
	}
	w.Header().Add("Vary", formHeader)
}

// serveGridPage renders the list page of rt (a GET or HEAD whose view permission passed). A page
// past the end redirects to the last page's URL.
func (a *Admin) serveGridPage(w *sessionWriter, r *http.Request, rt *route) {
	g := a.buildGrid(w, r, rt, false)
	if g == nil {
		return
	}
	var layout PageNode
	if rt.layout != nil {
		layout = rt.layout(r)
		if r.Header.Get("X-Brume-Metric") != "" {
			a.renderCustom(w, r, layout)
			return
		}
	}
	env := a.gridEnv(r, rt)
	if rt.res != nil && rt.res.dialogs == nil {
		links, ok := a.resourceLinks(w, r, rt)
		if !ok {
			return
		}
		env.Resource = links
	}
	// Laravel redirects every routed GET (partial reloads too) that can name the last page in
	// its raw query; other requests are answered the last page directly.
	env.RedirectPastEnd = r.Method == http.MethodGet || r.Method == http.MethodHead
	st := g.ParseState(r.URL.Query())
	page, last, err := g.Envelope(r.Context(), env, st)
	if errors.Is(err, grid.ErrPastEnd) {
		if target, ok := pageTarget(a.gridPath(rt), r.URL.RawQuery, last); ok && target != r.URL.RequestURI() {
			// The extra hop must not eat a toast flashed just before the client came here.
			a.state(r).sess.Reflash()
			w.Header().Set("Location", target)
			w.WriteHeader(http.StatusFound)
			return
		}
		env.RedirectPastEnd = false
		page, _, err = g.Envelope(r.Context(), env, st)
	}
	if err != nil {
		a.logger.Error("brume: grid envelope", "err", err, "path", r.URL.Path)
		a.serverError(w, r)
		return
	}
	if layout != nil {
		delete(page, "type")
		layout["grid"] = page
		a.renderCustom(w, r, layout)
		return
	}
	a.render(w, r, PageNode(page), http.StatusOK)
}

// pageTarget is path with the raw query kept byte for byte except its first page segment,
// rewritten to page=<page>; later page segments are dropped (Grid::redirectToPage). ok is false
// when the query has no page segment to rewrite.
func pageTarget(path, rawQuery string, page int) (target string, ok bool) {
	var parts []string
	for _, part := range strings.Split(rawQuery, "&") {
		if part == "" {
			continue
		}
		key, _, _ := strings.Cut(part, "=")
		if k, err := url.QueryUnescape(key); err != nil || k != "page" {
			parts = append(parts, part)
		} else if !ok {
			parts = append(parts, "page="+strconv.Itoa(page))
			ok = true
		}
	}
	return path + "?" + strings.Join(parts, "&"), ok
}

// gridEndpoint is one of the _brume paths: its endpoint, the methods it takes and its parameter.
type gridEndpoint struct {
	ep    grid.Endpoint
	allow string
	param string
}

// parseEndpoint reads the path after <uri>/_brume ("", "/export", "/actions/x%20y"...): the
// endpoint it names, or false. A parameter is unescaped once and must be non-empty without "/".
func parseEndpoint(sub string) (gridEndpoint, bool) {
	segs := strings.Split(strings.Trim(sub, "/"), "/")
	switch {
	case len(segs) == 1 && segs[0] == "export":
		return gridEndpoint{ep: grid.EndpointExport, allow: "GET, HEAD"}, true
	case len(segs) == 1 && segs[0] == "quick-create":
		return gridEndpoint{ep: grid.EndpointQuickCreate, allow: http.MethodPost}, true
	case len(segs) == 1 && segs[0] == "reorder":
		return gridEndpoint{ep: grid.EndpointReorder, allow: "GET, HEAD, POST"}, true
	case len(segs) == 2 && (segs[0] == "actions" || segs[0] == "cells" || segs[0] == "options"):
		param, err := url.PathUnescape(segs[1])
		if err != nil || param == "" || strings.Contains(param, "/") {
			return gridEndpoint{}, false
		}
		switch segs[0] {
		case "actions":
			return gridEndpoint{ep: grid.EndpointAction, allow: http.MethodPost, param: param}, true
		case "options":
			return gridEndpoint{ep: grid.EndpointOptions, allow: "GET, HEAD", param: param}, true
		}
		return gridEndpoint{ep: grid.EndpointCell, allow: http.MethodPatch, param: param}, true
	}
	return gridEndpoint{}, false
}

// serveGridEndpoint answers a request under <uri>/_brume of a grid route, and reports whether
// the path was one. Everything it answers is JSON.
func (a *Admin) serveGridEndpoint(w *sessionWriter, r *http.Request) bool {
	esc, ok := a.within(r.URL.EscapedPath())
	if !ok {
		return false
	}
	rt, sub, id := a.gridRouteOf(esc)
	if rt == nil {
		return false
	}
	e, known := parseEndpoint(sub)
	formOptions := rt.res != nil && sub == "/form-options"
	uploads := rt.res != nil && sub == "/upload"
	switch {
	case rt.res != nil && sub == "/step":
		e, known = gridEndpoint{allow: "POST"}, true
	case rt.res != nil && sub == "/draft":
		e, known = gridEndpoint{allow: "PUT, DELETE"}, true
	case formOptions:
		e, known = gridEndpoint{allow: "GET, HEAD"}, true
	case uploads:
		e, known = gridEndpoint{allow: http.MethodPost}, true
	case id != "":
		// Under a record only the form endpoints are served.
		known = false
	}
	if known && !slices.Contains(strings.Split(e.allow, ", "), r.Method) {
		w.Header().Set("Allow", e.allow)
		writeJSONError(w, http.StatusMethodNotAllowed, http.StatusText(http.StatusMethodNotAllowed))
		return true
	}
	st := a.state(r)
	if rt.permission != "" && (st.user == nil || !a.authorizer.Can(r.Context(), st.user, rt.permission, "view")) {
		failJSON(w, r, a.ForbiddenPage(r))
		return true
	}
	if !known {
		writeJSONError(w, http.StatusNotFound, i18n.T(st.locale, "grid.endpoint_unavailable", nil))
		return true
	}
	if rt.res != nil && (sub == "/step" || sub == "/draft") {
		action := resStore
		if id != "" {
			action = resUpdate
		}
		a.serveResourceAction(w, r, rt, action, id, sub)
		return true
	}
	if formOptions {
		if rt.res.dialogs != nil {
			ability := "create"
			if id != "" {
				ability = "update"
			}
			if !a.gridEnv(r, rt).Can(ability) {
				failJSON(w, r, a.ForbiddenPage(r))
				return true
			}
		}
		a.serveFormOptions(w, r, rt, id)
		return true
	}
	if uploads {
		a.serveUpload(w, r, rt, id)
		return true
	}
	env := a.gridEnv(r, rt)
	if e.ep == grid.EndpointReorder && r.Method == http.MethodPost && !env.Can("update") {
		// A reorder needs update, checked before the page is built, as brume-laravel's
		// Permissions middleware (GRID_ENDPOINTS reorder).
		failJSON(w, r, a.ForbiddenPage(r))
		return true
	}
	if rt.res != nil {
		// What the endpoints use of ListPage.resource: the create form, which 新增子項 opens.
		env.Resource = &grid.ResourceLinks{Name: rt.res.name, CreateURL: a.resourceCreateURL(r, rt, env)}
	}
	g := a.buildGrid(w, r, rt, true)
	if g == nil {
		return true
	}
	a.serveEndpoint(g, r.Context(), env, w, r, e.ep, e.param)
	return true
}

// gridRouteOf finds the grid route whose <uri>/_brume path esc (escaped, after the prefix) is
// under, and the rest of esc after "/_brume". Under a Resource the path may also be a record's,
// <uri>/{id}/_brume/...: id is then the record segment, unescaped once (else "").
func (a *Admin) gridRouteOf(esc string) (rt *route, rest, id string) {
	const marker = "/_brume"
	for i := 0; ; {
		j := strings.Index(esc[i:], marker)
		if j < 0 {
			return nil, "", ""
		}
		j += i
		if rest := esc[j+len(marker):]; rest == "" || rest[0] == '/' {
			if rt := a.routeAt(esc[:j]); rt != nil && rt.grid != nil {
				return rt, rest, ""
			}
			if k := strings.LastIndex(esc[:j], "/"); k >= 0 {
				if rt := a.routeAt(esc[:k]); rt != nil && rt.res != nil {
					if id, ok := recordSegment(esc[k+1 : j]); ok {
						return rt, rest, id
					}
				}
			}
		}
		i = j + 1
	}
}

// routeAt is the route registered at the escaped path esc, or nil.
func (a *Admin) routeAt(esc string) *route {
	base, err := url.PathUnescape(esc)
	if err != nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.routes[normalizeURI(base)]
}
