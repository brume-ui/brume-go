package brume

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// fakeSource is a source.DataSource over canned rows (integer key "id"): Total is len(rows),
// Rows the [Offset, Offset+Limit) slice. It counts the queries it answers.
type fakeSource struct {
	rows    []source.Record
	queries int
}

func newFakeSource(n int) *fakeSource {
	f := &fakeSource{}
	for i := 1; i <= n; i++ {
		f.rows = append(f.rows, source.Record{"id": int64(i), "number": fmt.Sprintf("A%d", i), "status": "paid"})
	}
	return f
}

func (f *fakeSource) Key() source.Key { return source.Key{Field: "id", Integer: true} }

func (f *fakeSource) Query(_ context.Context, q source.Query) (source.Result, error) {
	f.queries++
	start := min(q.Offset, len(f.rows))
	end := len(f.rows)
	if q.Limit > 0 {
		end = min(start+q.Limit, end)
	}
	return source.Result{Rows: f.rows[start:end], Total: len(f.rows)}, nil
}

func (f *fakeSource) Find(context.Context, string) (source.Record, error) {
	return nil, source.ErrNotFound
}
func (f *fakeSource) Create(context.Context, source.Record) (string, error) { return "", nil }
func (f *fakeSource) Update(context.Context, string, source.Record) error   { return nil }
func (f *fakeSource) Delete(context.Context, []string) (int, error)         { return 0, nil }

// ordersGrid registers a grid at /orders over src (10 rows a page, a status filter).
func ordersGrid(a *Admin, src *fakeSource, opts ...RouteOption) {
	a.Grid("orders", "Orders", func(r *http.Request, g *grid.Grid) error {
		g.Source(src).PerPage(10)
		g.Column("number", "Number")
		g.Filters(func(f *grid.Filters) { f.Equal("status", "Status") })
		return nil
	}, opts...)
}

func jsonBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %d %q: %v", w.Code, w.Body, err)
	}
	return body
}

// withToken sends method target with the session cookies and XSRF token of a first GET.
func withToken(a *Admin, method, target string, hdr map[string]string) *httptest.ResponseRecorder {
	return withTokenBody(a, method, target, "{}", hdr)
}

// withTokenBody is withToken sending body.
func withTokenBody(a *Admin, method, target, body string, hdr map[string]string) *httptest.ResponseRecorder {
	first := do(a, "GET", "/admin", nil)
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	for _, c := range first.Result().Cookies() {
		r.AddCookie(c)
		if c.Name == "XSRF-TOKEN" {
			r.Header.Set("X-XSRF-TOKEN", c.Value)
		}
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}

var jsonHdr = map[string]string{"Accept": "application/json", "X-Requested-With": "XMLHttpRequest"}

func TestGridPageRendersEnvelope(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	ordersGrid(a, newFakeSource(3))
	w := do(a, "GET", "/admin/orders", inertiaHdr)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	p := pageOf(t, w)
	if p.Component != "brume/page" {
		t.Errorf("component %q", p.Component)
	}
	contract.Assert(t, p.Props["envelope"], "PageEnvelope")
	pg := envelopePage(t, p)
	if pg["type"] != "list" || pg["title"] != "Orders" || len(pg["rows"].([]any)) != 3 {
		t.Errorf("page %v", pg)
	}
	// Every grid page offers the endpoint templates, as brume-laravel's do.
	if want := map[string]any{"action": "/admin/orders/_brume/actions/{action}", "cell": "/admin/orders/_brume/cells/{id}",
		"options": "/admin/orders/_brume/options/{source}"}; !reflect.DeepEqual(pg["endpoints"], want) {
		t.Errorf("endpoints %v", pg["endpoints"])
	}
	// The grid's title names the page in the breadcrumbs, as for Admin.Page.
	crumbs := brumeProps(t, p)["breadcrumbs"].([]any)
	if last := crumbs[len(crumbs)-1].(map[string]any); last["title"] != "Orders" || last["url"] != "/admin/orders" {
		t.Errorf("breadcrumbs %v", crumbs)
	}
	// A plain load renders the shell.
	if w := do(a, "GET", "/admin/orders", nil); w.Code != 200 || envelopePage(t, pageOf(t, w))["type"] != "list" {
		t.Errorf("plain GET: %d", w.Code)
	}
	// HEAD is a GET; other methods on the page are 405 as for Admin.Page.
	if w := do(a, "HEAD", "/admin/orders", nil); w.Code != 200 {
		t.Errorf("HEAD: %d", w.Code)
	}
	if w := withToken(a, "POST", "/admin/orders", nil); w.Code != 405 || w.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST page: %d %q", w.Code, w.Header().Get("Allow"))
	}
}

func TestGridMenuAndBreadcrumbs(t *testing.T) {
	cfg := testConfig(admin)
	cfg.Authorizer = denyKeys{"secret.view": true}
	a := newTestAdmin(t, cfg)
	a.Menu(MenuItem{Title: "Sales", Children: []MenuItem{{Title: "Order list", URL: "/orders"}, {Title: "Secret", URL: "/secret"}}})
	ordersGrid(a, newFakeSource(1))
	a.Grid("secret", "Secret", func(r *http.Request, g *grid.Grid) error { g.Source(newFakeSource(1)); return nil }, PermissionKey("secret"))
	b := brumeProps(t, pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr)))
	if got := mustJSON(b["menu"]); !strings.Contains(got, `"url":"/admin/orders"`) || strings.Contains(got, "/admin/secret") {
		t.Errorf("menu %s", got)
	}
	if got := mustJSON(b["breadcrumbs"]); got != `[{"title":"首頁","url":"/admin"},{"title":"Sales"},{"title":"Order list","url":"/admin/orders"}]` {
		t.Errorf("breadcrumbs %s", got)
	}
}

func TestGridIdDefault(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	ordersGrid(a, newFakeSource(1))
	a.Grid("/named/", "Named", func(r *http.Request, g *grid.Grid) error {
		g.ID("x").Source(newFakeSource(1))
		return nil
	})
	if id := envelopePage(t, pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr)))["gridId"]; id != "admin/orders" {
		t.Errorf("default gridId %v", id)
	}
	if id := envelopePage(t, pageOf(t, do(a, "GET", "/admin/named", inertiaHdr)))["gridId"]; id != "x" {
		t.Errorf("ID override %v", id)
	}
	root := newTestAdmin(t, func() Config { c := testConfig(admin); c.Prefix = "/"; return c }())
	ordersGrid(root, newFakeSource(1))
	if id := envelopePage(t, pageOf(t, do(root, "GET", "/orders", inertiaHdr)))["gridId"]; id != "orders" {
		t.Errorf("root-mounted gridId %v", id)
	}
}

func TestGridNeedsViewPermission(t *testing.T) {
	cfg := testConfig(admin)
	cfg.Authorizer = denyKeys{"orders.view": true}
	a := newTestAdmin(t, cfg)
	built := false
	a.Grid("orders", "Orders", func(r *http.Request, g *grid.Grid) error {
		built = true
		g.Source(newFakeSource(1))
		return nil
	}, PermissionKey("orders"))
	w := do(a, "GET", "/admin/orders", nil)
	if w.Code != 403 || envelopePage(t, pageOf(t, w))["status"] != 403.0 {
		t.Errorf("page: %d", w.Code)
	}
	for _, c := range []struct{ method, target string }{
		{"POST", "/admin/orders/_brume/actions/delete"},
		{"PATCH", "/admin/orders/_brume/cells/1"},
		{"GET", "/admin/orders/_brume/export"},
	} {
		// Endpoints answer JSON whatever the Accept header says.
		w := withToken(a, c.method, c.target, nil)
		if w.Code != 403 {
			t.Fatalf("%s %s: %d %s", c.method, c.target, w.Code, w.Body)
		}
		body := jsonBody(t, w)
		contract.Assert(t, body, "ErrorResponse")
		if body["message"] != "你沒有權限使用這個功能" {
			t.Errorf("%s message %v", c.target, body["message"])
		}
	}
	if built {
		t.Error("the build func ran for a refused request")
	}
}

func TestGridEnvCan(t *testing.T) {
	cfg := testConfig(admin)
	cfg.Authorizer = denyKeys{"orders.export": true}
	a := newTestAdmin(t, cfg)
	a.Grid("orders", "Orders", func(r *http.Request, g *grid.Grid) error {
		g.Source(newFakeSource(1))
		return nil
	}, PermissionKey("orders"))
	env := a.gridEnv(httptest.NewRequest("GET", "/admin/orders", nil), a.routes["/orders"])
	got := map[string]bool{"view": env.Can("view"), "export": env.Can("export")}
	if !got["view"] || got["export"] {
		t.Errorf("keyed Can %v", got)
	}
	a.Grid("open", "Open", func(r *http.Request, g *grid.Grid) error { return nil })
	if env := a.gridEnv(httptest.NewRequest("GET", "/admin/open", nil), a.routes["/open"]); !env.Can("export") || env.BaseURL != "/admin/open" || env.Locale != "zh_TW" || env.Logger == nil {
		t.Errorf("unkeyed env %+v", env)
	}
}

// An action's Permission is checked as <key>.<ability> through the Authorizer, and the action
// endpoint answers through Admin.Grid.
func TestGridActionAbilities(t *testing.T) {
	cfg := testConfig(admin)
	cfg.Authorizer = denyKeys{"orders.refund": true}
	a := newTestAdmin(t, cfg)
	src := newFakeSource(2)
	a.Grid("orders", "Orders", func(r *http.Request, g *grid.Grid) error {
		g.Source(src)
		g.Column("number", "Number")
		g.RowAction("refund", "Refund").Permission("refund").Handle(func(context.Context, *grid.ActionCall) (*grid.Feedback, error) { return nil, nil })
		g.RowAction("close", "Close").Handle(func(_ context.Context, c *grid.ActionCall) (*grid.Feedback, error) {
			return grid.Toast("info", "closed "+c.Keys[0]), nil
		})
		return nil
	}, PermissionKey("orders"))

	pg := envelopePage(t, pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr)))
	row := pg["actions"].(map[string]any)["row"].([]any)
	if len(row) != 1 || row[0].(map[string]any)["key"] != "close" {
		t.Errorf("row actions %v", row)
	}
	if ep := pg["endpoints"].(map[string]any)["action"]; ep != "/admin/orders/_brume/actions/{action}" {
		t.Errorf("endpoints.action %v", ep)
	}

	w := withTokenBody(a, "POST", "/admin/orders/_brume/actions/refund", `{"target":"row","ids":[1]}`, nil)
	if w.Code != 403 || jsonBody(t, w)["message"] != "你沒有權限使用這個功能" {
		t.Errorf("refund: %d %s", w.Code, w.Body)
	}
	w = withTokenBody(a, "POST", "/admin/orders/_brume/actions/close", `{"target":"row","ids":["2"]}`, nil)
	body := jsonBody(t, w)
	contract.Assert(t, body, "ActionResponse")
	if w.Code != 200 || body["feedback"].(map[string]any)["toast"].(map[string]any)["message"] != "closed 2" {
		t.Errorf("close: %d %s", w.Code, w.Body)
	}
}

// A guest's action request is refused with a 401 ErrorResponse before the grid is built.
func TestGridActionGuestIs401(t *testing.T) {
	a := newTestAdmin(t, testConfig(nil))
	built := false
	a.Grid("orders", "Orders", func(r *http.Request, g *grid.Grid) error {
		built = true
		g.Source(newFakeSource(1))
		g.RowAction("close", "Close").Handle(func(context.Context, *grid.ActionCall) (*grid.Feedback, error) { return nil, nil })
		return nil
	})
	// The page posts as JSON (Laravel's postJson; a plain POST is redirected to sign in, as by
	// Laravel's Authenticate middleware).
	w := withTokenBody(a, "POST", "/admin/orders/_brume/actions/close", `{"target":"row","ids":[1]}`, jsonHdr)
	if w.Code != 401 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("guest: %d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	contract.Assert(t, jsonBody(t, w), "ErrorResponse")
	if built {
		t.Error("the build func ran for a guest")
	}
}

func TestPagePastEndRedirectsKeepingRawQuery(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	src := newFakeSource(15) // 2 pages of 10
	ordersGrid(a, src)

	raw := "filter[status]=paid&page=9&sort=%2Dnumber&x=a+b"
	for _, hdr := range []map[string]string{
		nil,
		inertiaHdr,
		{"X-Inertia": "true", "X-Inertia-Partial-Component": "brume/page", "X-Inertia-Partial-Data": "envelope"},
	} {
		src.queries = 0
		w := do(a, "GET", "/admin/orders?"+raw, hdr)
		want := "/admin/orders?filter[status]=paid&page=2&sort=%2Dnumber&x=a+b"
		if w.Code != 302 || w.Header().Get("Location") != want {
			t.Fatalf("%v: %d %q, want 302 %q", hdr, w.Code, w.Header().Get("Location"), want)
		}
		if src.queries != 1 {
			t.Errorf("%v: %d queries, want 1 (no fetch of the last page before redirecting)", hdr, src.queries)
		}
	}
	// Only the first page segment is rewritten; later ones are dropped.
	if w := do(a, "GET", "/admin/orders?page=1&page=9&q=1", nil); w.Header().Get("Location") != "/admin/orders?page=2&q=1" {
		t.Errorf("repeated page: %d %q", w.Code, w.Header().Get("Location"))
	}
	// A page on the list is answered as is.
	if w := do(a, "GET", "/admin/orders?page=2", nil); w.Code != 200 {
		t.Errorf("last page: %d", w.Code)
	}
}

func TestPagePastEndReflashes(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	ordersGrid(a, newFakeSource(3))
	a.Page("/save", "Save", func(r *http.Request) (PageNode, error) {
		sessionFrom(r).Flash("brume.flash", map[string]any{"type": "success", "message": "saved"})
		return Dashboard("s"), nil
	})
	follow := func(prev *httptest.ResponseRecorder, target string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", target, nil)
		for _, c := range prev.Result().Cookies() {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	first := do(a, "GET", "/admin/save", nil)
	redirect := follow(first, "/admin/orders?page=5")
	if redirect.Code != 302 {
		t.Fatalf("redirect %d", redirect.Code)
	}
	b := brumeProps(t, pageOf(t, follow(redirect, redirect.Header().Get("Location"))))
	if f, _ := b["flash"].(map[string]any); f["message"] != "saved" {
		t.Errorf("flash lost across the past-end redirect: %v", b["flash"])
	}
}

func TestPagePastEndNonGetAnswersLastPage(t *testing.T) {
	src := newFakeSource(15)
	g := grid.New("Orders").Source(src).PerPage(10)
	g.Column("number", "Number")
	st := g.ParseState(map[string][]string{"page": {"9"}})
	page, last, err := g.Envelope(context.Background(), grid.Env{Locale: "en"}, st)
	if err != nil || last != 2 || page["pagination"].(map[string]any)["page"] != 2 {
		t.Fatalf("hand-built past end: %v %d %v", err, last, page["pagination"])
	}
	// With RedirectPastEnd the caller is told instead, without the second fetch.
	src.queries = 0
	_, last, err = g.Envelope(context.Background(), grid.Env{Locale: "en", RedirectPastEnd: true}, st)
	if !errors.Is(err, grid.ErrPastEnd) || last != 2 || src.queries != 1 {
		t.Errorf("RedirectPastEnd: %v %d, %d queries", err, last, src.queries)
	}
}

func TestUnknownEndpointIs404JSON(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	ordersGrid(a, newFakeSource(1))
	for _, c := range []struct{ method, target string }{
		{"GET", "/admin/orders/_brume"},
		{"GET", "/admin/orders/_brume/"},
		{"GET", "/admin/orders/_brume/nope"},
		{"GET", "/admin/orders/_brume/options/customer"},
		{"POST", "/admin/orders/_brume/quick-create"},
		{"POST", "/admin/orders/_brume/actions/"},
		{"POST", "/admin/orders/_brume/actions/a/b"},
		{"POST", "/admin/orders/_brume/actions/a%2Fb"},
		{"PATCH", "/admin/orders/_brume/cells/1/x"},
		{"GET", "/admin/orders/_brume/export/x"},
		// This grid declares no actions (and G2 has no editors or export yet): unavailable.
		{"POST", "/admin/orders/_brume/actions/delete"},
		{"PATCH", "/admin/orders/_brume/cells/1"},
		{"GET", "/admin/orders/_brume/export"},
	} {
		w := withToken(a, c.method, c.target, nil)
		if w.Code != 404 {
			t.Errorf("%s %s: %d %s", c.method, c.target, w.Code, w.Body)
			continue
		}
		body := jsonBody(t, w)
		contract.Assert(t, body, "ErrorResponse")
		if body["message"] != "這個列表沒有提供這項功能。" {
			t.Errorf("%s %s: message %v", c.method, c.target, body["message"])
		}
	}
	// _brume under a plain page or an unknown path is the ordinary 404 page.
	a.Page("/plain", "Plain", func(*http.Request) (PageNode, error) { return Dashboard("p"), nil })
	for _, target := range []string{"/admin/plain/_brume/export", "/admin/nope/_brume/export"} {
		if w := do(a, "GET", target, nil); w.Code != 404 || envelopePage(t, pageOf(t, w))["type"] != "error" {
			t.Errorf("%s: %d", target, w.Code)
		}
	}
}

func TestEndpointParamUnescapedOnce(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	ordersGrid(a, newFakeSource(1))
	var gotEp grid.Endpoint
	var gotParam string
	a.serveEndpoint = func(g *grid.Grid, ctx context.Context, env grid.Env, w http.ResponseWriter, r *http.Request, ep grid.Endpoint, param string) {
		gotEp, gotParam = ep, param
		w.WriteHeader(204)
	}
	for _, c := range []struct {
		method, target string
		ep             grid.Endpoint
		param          string
	}{
		{"POST", "/admin/orders/_brume/actions/mark%2520paid", "action", "mark%20paid"},
		{"POST", "/admin/orders/_brume/actions/%E9%80%80%E6%AC%BE", "action", "退款"},
		{"PATCH", "/admin/orders/_brume/cells/01", "cell", "01"},
		{"PATCH", "/admin/orders/_brume/cells/a%20b/", "cell", "a b"},
		{"GET", "/admin/orders/_brume/export", "export", ""},
		{"HEAD", "/admin/orders/_brume/export", "export", ""},
	} {
		gotEp, gotParam = "", ""
		w := withToken(a, c.method, c.target, nil)
		if w.Code != 204 || gotEp != c.ep || gotParam != c.param {
			t.Errorf("%s %s: %d %q %q, want %q %q", c.method, c.target, w.Code, gotEp, gotParam, c.ep, c.param)
		}
	}
}

func TestEndpointMethodNotAllowed(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	ordersGrid(a, newFakeSource(1))
	for _, c := range []struct{ method, target, allow string }{
		{"GET", "/admin/orders/_brume/actions/delete", "POST"},
		{"PATCH", "/admin/orders/_brume/actions/delete", "POST"},
		{"POST", "/admin/orders/_brume/cells/1", "PATCH"},
		{"GET", "/admin/orders/_brume/cells/1", "PATCH"},
		{"POST", "/admin/orders/_brume/export", "GET, HEAD"},
		{"DELETE", "/admin/orders/_brume/export", "GET, HEAD"},
	} {
		w := withToken(a, c.method, c.target, nil)
		if w.Code != 405 || w.Header().Get("Allow") != c.allow {
			t.Errorf("%s %s: %d Allow %q, want 405 %q", c.method, c.target, w.Code, w.Header().Get("Allow"), c.allow)
			continue
		}
		body := jsonBody(t, w)
		contract.Assert(t, body, "ErrorResponse")
	}
}

func TestCSRFRequiredOnActions(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	ordersGrid(a, newFakeSource(1))
	for _, c := range []struct{ method, target string }{
		{"POST", "/admin/orders/_brume/actions/delete"},
		{"PATCH", "/admin/orders/_brume/cells/1"},
	} {
		w := do(a, c.method, c.target, jsonHdr)
		if w.Code != 419 {
			t.Fatalf("%s: %d %s", c.target, w.Code, w.Body)
		}
		body := jsonBody(t, w)
		contract.Assert(t, body, "ErrorResponse")
		if body["message"] != "頁面已過期，請重新整理後再試一次。" {
			t.Errorf("message %v", body["message"])
		}
	}
}

func TestBuildRunsPerRequest(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	var grids []*grid.Grid
	var reqs []*http.Request
	a.Grid("orders", "Orders", func(r *http.Request, g *grid.Grid) error {
		grids = append(grids, g)
		reqs = append(reqs, r)
		g.Source(newFakeSource(1))
		g.Column("number", "Number") // a second build on the same grid would panic: duplicate column
		return nil
	})
	do(a, "GET", "/admin/orders", nil)
	do(a, "GET", "/admin/orders", inertiaHdr)
	withToken(a, "POST", "/admin/orders/_brume/actions/x", jsonHdr)
	if len(grids) != 3 || grids[0] == grids[1] || grids[1] == grids[2] {
		t.Fatalf("builds %d", len(grids))
	}
	if reqs[2].URL.Path != "/admin/orders/_brume/actions/x" {
		t.Errorf("build saw %s", reqs[2].URL.Path)
	}
}

func TestGridBuildErrors(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	fail := func(err error) func(*http.Request, *grid.Grid) error {
		return func(*http.Request, *grid.Grid) error { return err }
	}
	a.Grid("gone", "Gone", fail(fmt.Errorf("order 7: %w", ErrNotFound)))
	a.Grid("mine", "Mine", fail(ErrForbidden))
	a.Grid("broken", "Broken", fail(errors.New("db down")))
	for uri, status := range map[string]int{"gone": 404, "mine": 403, "broken": 500} {
		w := do(a, "GET", "/admin/"+uri, nil)
		if w.Code != status || envelopePage(t, pageOf(t, w))["status"] != float64(status) {
			t.Errorf("%s page: %d, want %d", uri, w.Code, status)
		}
		// On an endpoint the same failures are ErrorResponses.
		w = withToken(a, "POST", "/admin/"+uri+"/_brume/actions/x", nil)
		if w.Code != status {
			t.Errorf("%s endpoint: %d, want %d", uri, w.Code, status)
			continue
		}
		contract.Assert(t, jsonBody(t, w), "ErrorResponse")
		// A forbidden answer varies on the form dialog's header, as Laravel's forbidden() does.
		if status == 403 && !varies(w) {
			t.Errorf("%s endpoint: Vary %q", uri, w.Header().Values("Vary"))
		}
	}
	if strings.Contains(do(a, "GET", "/admin/broken", nil).Body.String(), "db down") {
		t.Error("the error text leaked into the page")
	}
	// A grid that cannot build its envelope (here: no Source) is the 500 page.
	a.Grid("nosource", "No source", fail(nil))
	if w := do(a, "GET", "/admin/nosource", nil); w.Code != 500 || envelopePage(t, pageOf(t, w))["status"] != 500.0 {
		t.Errorf("no source: %d", w.Code)
	}
}

func TestPlainPagesUnchanged(t *testing.T) {
	// The G1 routing tests (TestPrefixBoundaries, TestCSRFRejectsPostWithoutToken,
	// TestPermissionKeyGuardsPage, TestBuildErrors, TestTrailingSlashFindsPage...) run unchanged
	// in brume_test.go; here a plain page next to a grid keeps its exact-match routing.
	a := newTestAdmin(t, testConfig(admin))
	ordersGrid(a, newFakeSource(1))
	a.Page("/report", "Report", func(*http.Request) (PageNode, error) { return Dashboard("R"), nil })
	if w := do(a, "GET", "/admin/report/", nil); w.Code != 200 || envelopePage(t, pageOf(t, w))["title"] != "R" {
		t.Errorf("plain page: %d", w.Code)
	}
	if w := do(a, "GET", "/admin/report/sub", nil); w.Code != 404 {
		t.Errorf("sub-path of a plain page: %d", w.Code)
	}
	if w := do(a, "GET", "/admin/orders/sub", nil); w.Code != 404 || envelopePage(t, pageOf(t, w))["status"] != 404.0 {
		t.Errorf("non-_brume sub-path of a grid: %d", w.Code)
	}
	if w := withToken(a, "POST", "/admin/report", nil); w.Code != 405 || w.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST plain page: %d", w.Code)
	}
}

// The export download is never stored, not even privately: it overrides the no-cache every
// other answer gets. Its JSON refusals keep the usual header.
func TestExportCacheControl(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	a.Grid("orders", "Orders", func(r *http.Request, g *grid.Grid) error {
		g.Source(newFakeSource(3)).Exportable("")
		g.Column("number", "Number")
		return nil
	})
	w := do(a, "GET", "/admin/orders/_brume/export", nil)
	if w.Code != 200 || len(w.Header().Values("Cache-Control")) != 1 || w.Header().Get("Cache-Control") != "no-store, private" {
		t.Fatalf("%d Cache-Control %q", w.Code, w.Header().Values("Cache-Control"))
	}
	if !strings.HasPrefix(w.Body.String(), "PK") {
		t.Errorf("not a zip: %q", w.Body.String()[:min(20, w.Body.Len())])
	}
	if w := do(a, "HEAD", "/admin/orders/_brume/export", nil); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store, private" || w.Body.Len() != 0 {
		t.Errorf("HEAD %d %q %d", w.Code, w.Header().Get("Cache-Control"), w.Body.Len())
	}
}

// A user who may view the list but not export it gets no export key and a 403 from the endpoint.
func TestExportNeedsExportAbility(t *testing.T) {
	cfg := testConfig(admin)
	cfg.Authorizer = denyKeys{"orders.export": true}
	a := newTestAdmin(t, cfg)
	a.Grid("orders", "Orders", func(r *http.Request, g *grid.Grid) error {
		g.Source(newFakeSource(3)).Exportable("")
		g.Column("number", "Number")
		return nil
	}, PermissionKey("orders"))
	w := do(a, "GET", "/admin/orders/_brume/export", nil)
	if w.Code != 403 || w.Header().Get("Cache-Control") != "no-cache, private" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	body := jsonBody(t, w)
	contract.Assert(t, body, "ErrorResponse")
	if body["message"] != "你沒有權限使用這個功能" {
		t.Errorf("message %v", body["message"])
	}
	pg := envelopePage(t, pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr)))
	if _, ok := pg["export"]; ok {
		t.Errorf("export offered: %v", pg["export"])
	}

	cfg.Authorizer = denyKeys{}
	a = newTestAdmin(t, cfg)
	a.Grid("orders", "Orders", func(r *http.Request, g *grid.Grid) error {
		g.Source(newFakeSource(3)).Exportable("")
		g.Column("number", "Number")
		return nil
	}, PermissionKey("orders"))
	pg = envelopePage(t, pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr)))
	if !reflect.DeepEqual(pg["export"], map[string]any{"url": "/admin/orders/_brume/export"}) {
		t.Errorf("export %v", pg["export"])
	}
	if w := do(a, "GET", "/admin/orders/_brume/export", nil); w.Code != 200 {
		t.Errorf("allowed %d", w.Code)
	}
}

// A grid without PermissionKey asks the Authorizer about every ability but view with an empty
// key (ruling F-1): a host Authorizer can refuse delete/export/update; AllowAll allows them.
func TestGridWithoutKeyAsksAuthorizer(t *testing.T) {
	build := func(r *http.Request, g *grid.Grid) error {
		g.Source(newFakeSource(3)).Exportable("").Deletable()
		g.Column("number", "Number").Editable(grid.TextEditor(0))
		g.RowAction("close", "Close").Handle(func(context.Context, *grid.ActionCall) (*grid.Feedback, error) { return nil, nil })
		return nil
	}
	cfg := testConfig(admin)
	cfg.Authorizer = denyKeys{".delete": true, ".export": true, ".update": true}
	a := newTestAdmin(t, cfg)
	a.Grid("orders", "Orders", build)

	env := a.gridEnv(httptest.NewRequest("GET", "/admin/orders", nil), a.routes["/orders"])
	if !env.Can("view") || env.Can("delete") || env.Can("export") || env.Can("update") {
		t.Errorf("unkeyed Can: view %v delete %v export %v update %v", env.Can("view"), env.Can("delete"), env.Can("export"), env.Can("update"))
	}
	w := do(a, "GET", "/admin/orders", inertiaHdr)
	if w.Code != 200 {
		t.Fatalf("page %d", w.Code)
	}
	pg := envelopePage(t, pageOf(t, w))
	if _, ok := pg["export"]; ok {
		t.Errorf("export offered: %v", pg["export"])
	}
	if acts, ok := pg["actions"].(map[string]any); ok {
		for _, target := range []string{"row", "batch"} {
			list, _ := acts[target].([]any)
			for _, x := range list {
				if k := x.(map[string]any)["key"]; k == "delete" || k == "close" {
					t.Errorf("%s action %v offered", target, k)
				}
			}
		}
	}
	if col := pg["columns"].([]any)[0].(map[string]any); col["editor"] != nil {
		t.Errorf("editor offered: %v", col)
	}
	for _, c := range []struct{ method, target, body string }{
		{"POST", "/admin/orders/_brume/actions/delete", `{"target":"row","ids":[1]}`},
		{"POST", "/admin/orders/_brume/actions/close", `{"target":"row","ids":[1]}`},
		{"PATCH", "/admin/orders/_brume/cells/1", `{"column":"number","value":"x"}`},
		{"GET", "/admin/orders/_brume/export", ""},
	} {
		if w := withTokenBody(a, c.method, c.target, c.body, nil); w.Code != 403 {
			t.Errorf("%s %s: %d %s", c.method, c.target, w.Code, w.Body)
		}
	}

	open := newTestAdmin(t, testConfig(admin)) // AllowAll
	open.Grid("orders", "Orders", build)
	pg = envelopePage(t, pageOf(t, do(open, "GET", "/admin/orders", inertiaHdr)))
	if pg["export"] == nil {
		t.Error("AllowAll: export not offered")
	}
	if w := do(open, "GET", "/admin/orders/_brume/export", nil); w.Code != 200 {
		t.Errorf("AllowAll export %d", w.Code)
	}
	if w := withTokenBody(open, "POST", "/admin/orders/_brume/actions/close", `{"target":"row","ids":[1]}`, nil); w.Code != 200 {
		t.Errorf("AllowAll close %d %s", w.Code, w.Body)
	}
}

// A grid at "/" with Prefix "/" serves its endpoints at /_brume/... (not //_brume) and gets the
// gridId "home"; under a prefix the home grid's gridId is the prefix ("admin").
func TestGridAtRoot(t *testing.T) {
	root := newTestAdmin(t, func() Config { c := testConfig(admin); c.Prefix = "/"; return c }())
	build := func(r *http.Request, g *grid.Grid) error {
		g.Source(newFakeSource(3)).Exportable("")
		g.Column("number", "Number")
		g.RowAction("close", "Close").Handle(func(context.Context, *grid.ActionCall) (*grid.Feedback, error) { return nil, nil })
		return nil
	}
	root.Grid("/", "Home", build)
	pg := envelopePage(t, pageOf(t, do(root, "GET", "/", inertiaHdr)))
	if pg["gridId"] != "home" {
		t.Errorf("gridId %v", pg["gridId"])
	}
	want := map[string]any{"action": "/_brume/actions/{action}", "cell": "/_brume/cells/{id}", "options": "/_brume/options/{source}"}
	if !reflect.DeepEqual(pg["endpoints"], want) {
		t.Errorf("endpoints %v", pg["endpoints"])
	}
	if !reflect.DeepEqual(pg["export"], map[string]any{"url": "/_brume/export"}) {
		t.Errorf("export %v", pg["export"])
	}
	if w := do(root, "GET", "/_brume/export", nil); w.Code != 200 {
		t.Errorf("export endpoint %d", w.Code)
	}
	if w := withTokenBody(root, "POST", "/_brume/actions/close", `{"target":"row","ids":[1]}`, nil); w.Code != 200 {
		t.Errorf("action endpoint %d %s", w.Code, w.Body)
	}

	a := newTestAdmin(t, testConfig(admin))
	a.Grid("/", "Home", build)
	pg = envelopePage(t, pageOf(t, do(a, "GET", "/admin", inertiaHdr)))
	if pg["gridId"] != "admin" || pg["endpoints"].(map[string]any)["action"] != "/admin/_brume/actions/{action}" {
		t.Errorf("prefixed home: gridId %v endpoints %v", pg["gridId"], pg["endpoints"])
	}
}

// GET and POST <page>/_brume/reorder: POST needs update, refused before the page is built; GET
// needs only the page's view.
func TestReorderRoute(t *testing.T) {
	cfg := testConfig(admin)
	cfg.Authorizer = denyKeys{"banners.update": true}
	a := newTestAdmin(t, cfg)
	built := 0
	src := newFakeSource(3)
	a.Grid("banners", "Banners", func(r *http.Request, g *grid.Grid) error {
		built++
		g.Source(src).Orderable("number", false)
		g.Column("number", "Number")
		return nil
	}, PermissionKey("banners"))

	w := withTokenBody(a, "POST", "/admin/banners/_brume/reorder", `{"id":1}`, nil)
	if w.Code != 403 || built != 0 {
		t.Fatalf("POST without update: %d, built %d", w.Code, built)
	}
	body := jsonBody(t, w)
	contract.Assert(t, body, "ErrorResponse")
	if body["message"] != "你沒有權限使用這個功能" {
		t.Errorf("message %v", body["message"])
	}
	w = withToken(a, "GET", "/admin/banners/_brume/reorder", nil)
	if w.Code != 200 || built != 1 {
		t.Fatalf("GET view only: %d %s", w.Code, w.Body)
	}
	contract.Assert(t, jsonBody(t, w), "ReorderItemsResponse")
	if w := withToken(a, "HEAD", "/admin/banners/_brume/reorder", nil); w.Code != 200 {
		t.Errorf("HEAD %d", w.Code)
	}
	for _, method := range []string{"PUT", "DELETE", "PATCH"} {
		w := withToken(a, method, "/admin/banners/_brume/reorder", nil)
		if w.Code != 405 || w.Header().Get("Allow") != "GET, HEAD, POST" {
			t.Errorf("%s: %d Allow %q", method, w.Code, w.Header().Get("Allow"))
		}
	}
	if w := withToken(a, "GET", "/admin/banners/_brume/reorder/x", nil); w.Code != 404 {
		t.Errorf("reorder/x: %d", w.Code)
	}

	// With update the POST reaches the grid.
	cfg.Authorizer = denyKeys{}
	a = newTestAdmin(t, cfg)
	a.Grid("banners", "Banners", func(r *http.Request, g *grid.Grid) error {
		g.Source(src).Orderable("number", false)
		g.Column("number", "Number")
		return nil
	}, PermissionKey("banners"))
	w = withTokenBody(a, "POST", "/admin/banners/_brume/reorder", `{"id":1,"parent":null}`, nil)
	if w.Code != 422 || jsonBody(t, w)["errors"] == nil {
		t.Errorf("POST with update: %d %s", w.Code, w.Body)
	}
	// A grid without ordering: 404 for both.
	ordersGrid(a, newFakeSource(1))
	for _, method := range []string{"GET", "POST"} {
		if w := withToken(a, method, "/admin/orders/_brume/reorder", nil); w.Code != 404 {
			t.Errorf("no ordering %s: %d", method, w.Code)
		}
	}
}
