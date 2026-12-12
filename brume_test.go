package brume

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/internal/contract"
)

var testSecret = []byte("0123456789abcdef0123456789abcdef")

type testUser struct{ id, name, login, avatar string }

func (u testUser) ID() string        { return u.id }
func (u testUser) Name() string      { return u.name }
func (u testUser) Login() string     { return u.login }
func (u testUser) AvatarURL() string { return u.avatar }

var admin = testUser{id: "1", name: "管理員", login: "admin"}

type stubAuth struct{ users map[string]auth.User }

func (s stubAuth) Attempt(context.Context, string, string) (auth.User, error) {
	return nil, auth.ErrInvalidCredentials
}

func (s stubAuth) Find(_ context.Context, id string) (auth.User, error) {
	if u, ok := s.users[id]; ok {
		return u, nil
	}
	return nil, auth.ErrUserNotFound
}

// denyKeys refuses the listed permission keys.
type denyKeys map[string]bool

func (d denyKeys) Can(_ context.Context, _ auth.User, key, ability string) bool {
	return !d[key+"."+ability] && !d[key]
}

func testConfig(user auth.User) Config {
	return Config{
		Secret:   testSecret,
		LoginURL: "/login",
		CurrentUser: func(*http.Request) (auth.User, bool) {
			return user, user != nil
		},
		Logger: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	}
}

func newTestAdmin(t *testing.T, cfg Config) *Admin {
	t.Helper()
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func do(h http.Handler, method, target string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

var inertiaHdr = map[string]string{"X-Inertia": "true"}

type page struct {
	Component string         `json:"component"`
	Props     map[string]any `json:"props"`
	URL       string         `json:"url"`
	Version   string         `json:"version"`
}

// pageOf decodes the page object from an Inertia JSON response or from the HTML shell.
func pageOf(t *testing.T, w *httptest.ResponseRecorder) page {
	t.Helper()
	body := w.Body.Bytes()
	if w.Header().Get("X-Inertia") == "" {
		m := regexp.MustCompile(`data-page="([^"]*)"`).FindSubmatch(body)
		if m == nil {
			t.Fatalf("no data-page in %s", body)
		}
		body = []byte(html.UnescapeString(string(m[1])))
	}
	var p page
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("decode page: %v\n%s", err, body)
	}
	return p
}

func envelopePage(t *testing.T, p page) map[string]any {
	t.Helper()
	env, ok := p.Props["envelope"].(map[string]any)
	if !ok {
		t.Fatalf("no envelope in %v", p.Props)
	}
	return env["page"].(map[string]any)
}

func brumeProps(t *testing.T, p page) map[string]any {
	t.Helper()
	b, ok := p.Props["brume"].(map[string]any)
	if !ok {
		t.Fatalf("no brume props in %v", p.Props)
	}
	return b
}

func TestNewValidatesConfig(t *testing.T) {
	user := func(*http.Request) (auth.User, bool) { return nil, false }
	cases := map[string]Config{
		"short secret":         {Secret: []byte("short"), CurrentUser: user, LoginURL: "/login"},
		"neither auth mode":    {Secret: testSecret},
		"both auth modes":      {Secret: testSecret, Auth: stubAuth{}, CurrentUser: user, LoginURL: "/login"},
		"current user w/o url": {Secret: testSecret, CurrentUser: user},
		"bad accent":           {Secret: testSecret, Auth: stubAuth{}, Accent: "red; background: url(x)"},
		"short accent":         {Secret: testSecret, Auth: stubAuth{}, Accent: "#fff"},
		"bad menu position":    {Secret: testSecret, Auth: stubAuth{}, MenuPosition: "left"},
		"unsupported locale":   {Secret: testSecret, Auth: stubAuth{}, Locales: []string{"zh_TW", "fr"}},
		"default not enabled":  {Secret: testSecret, Auth: stubAuth{}, Locale: "en", Locales: []string{"zh_TW"}},
	}
	for name, cfg := range cases {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	for name, cfg := range map[string]Config{
		"built-in":   {Secret: testSecret, Auth: stubAuth{}},
		"host-owned": {Secret: testSecret, CurrentUser: user, LoginURL: "/login", Accent: "#AbCdEf"},
	} {
		if _, err := New(cfg); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPrefixBoundaries(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	mux := http.NewServeMux()
	mux.Handle("/admin/", a)
	mux.Handle("/admin", a)

	for _, target := range []string{"/admin", "/admin/"} {
		w := do(mux, "GET", target, nil)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", target, w.Code, w.Body)
		}
		if got := envelopePage(t, pageOf(t, w))["type"]; got != "dashboard" {
			t.Errorf("%s: page type %v", target, got)
		}
	}

	w := do(mux, "GET", "/admin/nope", nil)
	if w.Code != 404 || !strings.Contains(w.Body.String(), `<div id="app"`) {
		t.Fatalf("/admin/nope: %d %s", w.Code, w.Body)
	}
	if got := envelopePage(t, pageOf(t, w)); got["type"] != "error" || got["status"] != 404.0 {
		t.Errorf("/admin/nope page %v", got)
	}

	// Not ours: the host mux answers, and Brume never renders its shell.
	for _, target := range []string{"/adminx", "/admin/../x"} {
		w := do(mux, "GET", target, nil)
		if w.Code == 200 || strings.Contains(w.Body.String(), `<div id="app"`) {
			t.Errorf("%s: %d %s", target, w.Code, w.Body)
		}
	}

	// Called directly with a path outside the prefix: plain 404, no shell.
	w = do(a, "GET", "/adminx", nil)
	if w.Code != 404 || strings.Contains(w.Body.String(), `<div id="app"`) {
		t.Errorf("direct /adminx: %d %s", w.Code, w.Body)
	}
	w = do(a, "GET", "/admin/../x", nil)
	if w.Code != 404 {
		t.Errorf("direct /admin/../x: %d", w.Code)
	}
	if strings.Contains(w.Body.String(), `"type":"dashboard"`) || strings.Contains(w.Body.String(), "&#34;type&#34;:&#34;dashboard&#34;") {
		t.Errorf("direct /admin/../x served the home page")
	}
}

func TestAssetsMounted(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	w := do(a, "GET", "/admin", nil)
	m := regexp.MustCompile(`src="(/admin/_brume/assets/[^"]+\.js)"`).FindStringSubmatch(w.Body.String())
	if m == nil {
		t.Fatalf("no script tag in %s", w.Body)
	}
	aw := do(a, "GET", m[1], nil)
	if aw.Code != 200 || aw.Header().Get("Set-Cookie") != "" {
		t.Errorf("asset %s: %d cookies %q", m[1], aw.Code, aw.Header().Get("Set-Cookie"))
	}
}

func TestHomeEnvelopeMatchesSchema(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	p := pageOf(t, do(a, "GET", "/admin", inertiaHdr))
	if p.Component != "brume/page" || p.URL != "/admin" || p.Version == "" {
		t.Fatalf("page %+v", p)
	}
	contract.Assert(t, p.Props["envelope"], "PageEnvelope")
	env := p.Props["envelope"].(map[string]any)
	if env["schemaVersion"] != SchemaVersion {
		t.Errorf("schemaVersion %v", env["schemaVersion"])
	}
	want := map[string]any{"type": "dashboard", "title": "儀表板", "blocks": []any{
		map[string]any{"type": "card", "title": "歡迎使用 Brume", "body": "從左側選單開始管理你的資料。"},
	}}
	if got, _ := json.Marshal(env["page"]); string(got) != mustJSON(want) {
		t.Errorf("home page %s", got)
	}
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func TestErrorPagesMatchSchema(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	r := httptest.NewRequest("GET", "/admin", nil)
	for status, node := range map[int]PageNode{404: a.NotFoundPage(r), 403: a.ForbiddenPage(r), 500: a.ServerErrorPage(r), 419: a.expiredPage(r)} {
		contract.Assert(t, map[string]any{"schemaVersion": SchemaVersion, "page": node}, "PageEnvelope")
		if node["status"] != status || node["type"] != "error" {
			t.Errorf("%d: %v", status, node)
		}
		action, _ := node["action"].(map[string]string)
		if action["url"] != "/admin" || action["label"] != "回到首頁" {
			t.Errorf("%d action %v", status, node["action"])
		}
	}
	nf := a.NotFoundPage(r)
	if nf["title"] != "找不到這個頁面" || nf["message"] != "網址可能打錯了，或這個頁面已經移除。" {
		t.Errorf("404 texts %v", nf)
	}
}

func TestNotFoundJSONIsErrorResponse(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	w := do(a, "GET", "/admin/nope", map[string]string{"Accept": "application/json"})
	if w.Code != 404 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	contract.Assert(t, body, "ErrorResponse")
	if body["message"] != "找不到這個頁面" {
		t.Errorf("message %v", body["message"])
	}
	// An Inertia visit gets the page, not the ErrorResponse.
	w = do(a, "GET", "/admin/nope", map[string]string{"Accept": "application/json", "X-Inertia": "true"})
	if w.Code != 404 || envelopePage(t, pageOf(t, w))["type"] != "error" {
		t.Errorf("inertia 404: %d %s", w.Code, w.Body)
	}
}

func TestCSRFRejectsPostWithoutToken(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	// An Inertia visit gets the expired error page as an Inertia response.
	w := do(a, "POST", "/admin", map[string]string{"X-Inertia": "true", "Accept": "text/html, application/xhtml+xml"})
	if w.Code != 419 || w.Header().Get("X-Inertia") != "true" {
		t.Fatalf("inertia POST: %d %v %s", w.Code, w.Header(), w.Body)
	}
	p := pageOf(t, w)
	contract.Assert(t, p.Props["envelope"], "PageEnvelope")
	want := map[string]any{"type": "error", "status": 419.0, "title": "頁面已過期", "message": "請重新整理後再試一次。",
		"action": map[string]any{"label": "回到首頁", "url": "/admin"}}
	if pg := envelopePage(t, p); !reflect.DeepEqual(pg, want) {
		t.Errorf("419 page %v", pg)
	}
	// A plain POST gets the same page inside the shell.
	w = do(a, "POST", "/admin", nil)
	if w.Code != 419 || envelopePage(t, pageOf(t, w))["status"] != 419.0 {
		t.Errorf("plain POST: %d", w.Code)
	}
	// A JSON client that is not Inertia gets the ErrorResponse.
	w = do(a, "POST", "/admin", map[string]string{"Accept": "application/json"})
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 419 {
		t.Fatalf("json POST: %d %v", w.Code, err)
	}
	contract.Assert(t, body, "ErrorResponse")
	if body["message"] != "頁面已過期，請重新整理後再試一次。" {
		t.Errorf("message %v", body["message"])
	}

	// With the token from a previous response the request gets past the check.
	first := do(a, "GET", "/admin", nil)
	r := httptest.NewRequest("POST", "/admin", strings.NewReader("{}"))
	var token string
	for _, c := range first.Result().Cookies() {
		r.AddCookie(c)
		if c.Name == "XSRF-TOKEN" {
			token = c.Value
		}
	}
	r.Header.Set("X-XSRF-TOKEN", token)
	w = httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 405 {
		t.Errorf("valid token: %d, want 405 (past CSRF, GET-only page)", w.Code)
	}
}

func TestSessionSavedOnce(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	w := do(a, "GET", "/admin", nil)
	var names []string
	for _, c := range w.Result().Cookies() {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "brume_session,XSRF-TOKEN" {
		t.Errorf("cookies %v", names)
	}
	for _, c := range w.Result().Cookies() {
		if c.Path != "/admin" {
			t.Errorf("%s path %q", c.Name, c.Path)
		}
	}
	// The 404 page also carries the cookies (written before the header).
	if w := do(a, "GET", "/admin/nope", nil); len(w.Result().Cookies()) != 2 {
		t.Errorf("404 cookies %v", w.Result().Cookies())
	}
}

func TestPanicBecomes500Page(t *testing.T) {
	var logs bytes.Buffer
	cfg := testConfig(admin)
	cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	a := newTestAdmin(t, cfg)
	a.Page("/boom", "Boom", func(*http.Request) (PageNode, error) { panic("kaboom") })
	w := do(a, "GET", "/admin/boom", nil)
	if w.Code != 500 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	pg := envelopePage(t, pageOf(t, w))
	if pg["type"] != "error" || pg["status"] != 500.0 || strings.Contains(w.Body.String(), "kaboom") {
		t.Errorf("500 page %v", pg)
	}
	if !strings.Contains(logs.String(), "kaboom") {
		t.Errorf("panic not logged: %s", logs.String())
	}
	w = do(a, "GET", "/admin/boom", map[string]string{"Accept": "application/json"})
	if w.Code != 500 || !strings.Contains(w.Body.String(), `"message"`) {
		t.Errorf("json 500: %d %s", w.Code, w.Body)
	}
}

func TestUnencodablePropsBecome500Page(t *testing.T) {
	var logs bytes.Buffer
	cfg := testConfig(admin)
	cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	a := newTestAdmin(t, cfg)
	a.Page("/bad", "Bad", func(*http.Request) (PageNode, error) { return PageNode{"type": "custom", "x": make(chan int)}, nil })
	w := do(a, "GET", "/admin/bad", nil)
	if w.Code != 500 || strings.Contains(w.Body.String(), "unsupported type") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if envelopePage(t, pageOf(t, w))["status"] != 500.0 {
		t.Errorf("not the 500 page")
	}
	if !strings.Contains(logs.String(), "unsupported type") {
		t.Errorf("encode error not logged: %s", logs.String())
	}
}

func TestVersionMismatchRedirects(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	w := do(a, "GET", "/admin/nope?x=1", map[string]string{"X-Inertia": "true", "X-Inertia-Version": "stale"})
	if w.Code != 409 || w.Header().Get("X-Inertia-Location") != "/admin/nope?x=1" {
		t.Errorf("%d %v", w.Code, w.Header())
	}
}

func TestPermissionKeyGuardsPage(t *testing.T) {
	cfg := testConfig(admin)
	cfg.Authorizer = denyKeys{"secret.view": true}
	a := newTestAdmin(t, cfg)
	a.Page("/secret", "Secret", func(*http.Request) (PageNode, error) { return Dashboard("S"), nil }, PermissionKey("secret"))
	a.Page("/open", "Open", func(*http.Request) (PageNode, error) { return Dashboard("O"), nil }, PermissionKey("open"))
	if w := do(a, "GET", "/admin/secret", nil); w.Code != 403 || envelopePage(t, pageOf(t, w))["status"] != 403.0 {
		t.Errorf("secret: %d", w.Code)
	}
	if w := do(a, "GET", "/admin/open", nil); w.Code != 200 {
		t.Errorf("open: %d", w.Code)
	}
	guest := newTestAdmin(t, testConfig(nil))
	guest.Page("/open", "Open", func(*http.Request) (PageNode, error) { return Dashboard("O"), nil }, PermissionKey("open"))
	if w := do(guest, "GET", "/admin/open", nil); w.Code != 302 || w.Header().Get("Location") != "/login" {
		t.Errorf("guest on a keyed page: %d, want the login redirect", w.Code)
	}
}

type panicAuthorizer struct{}

func (panicAuthorizer) Can(context.Context, auth.User, string, string) bool { panic("authorizer boom") }

func TestPanickingAuthorizerAnswers500(t *testing.T) {
	cfg := testConfig(admin)
	cfg.Authorizer = panicAuthorizer{}
	a := newTestAdmin(t, cfg)
	a.Menu(MenuItem{Title: "Secret", URL: "/secret", Permission: "secret.view"})
	for _, hdr := range []map[string]string{nil, inertiaHdr} {
		w := do(a, "GET", "/admin", hdr)
		if w.Code != 500 || w.Body.Len() == 0 {
			t.Fatalf("%v: %d %q", hdr, w.Code, w.Body)
		}
		p := pageOf(t, w)
		if envelopePage(t, p)["status"] != 500.0 {
			t.Errorf("not the 500 page")
		}
		b := brumeProps(t, p)
		if len(b["menu"].([]any)) != 0 || b["auth"].(map[string]any)["user"] != nil {
			t.Errorf("degraded props should have no menu and no user: %v", b)
		}
	}
}

func TestPanickingNonceAnswers500(t *testing.T) {
	cfg := testConfig(admin)
	cfg.CSPNonce = func(*http.Request) string { panic("nonce boom") }
	a := newTestAdmin(t, cfg)
	w := do(a, "GET", "/admin", nil)
	if w.Code != 500 || w.Body.Len() == 0 {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
	if envelopePage(t, pageOf(t, w))["status"] != 500.0 {
		t.Errorf("not the 500 page")
	}
}

func TestPanicInErrorRenderFallsBackToPlain500(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	// A nil request state makes the degraded render itself panic: the fallback is a plain 500.
	w := httptest.NewRecorder()
	sw := &sessionWriter{ResponseWriter: w, save: func() {}}
	r := httptest.NewRequest("GET", "/admin/boom", nil)
	a.renderServerError(sw, r.WithContext(context.WithValue(r.Context(), stateKey{}, (*reqState)(nil))))
	if w.Code != 500 || w.Body.Len() == 0 {
		t.Errorf("%d %q", w.Code, w.Body)
	}
}

func TestPanicAfterHeaderAborts(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	defer func() {
		if rec := recover(); rec != http.ErrAbortHandler {
			t.Errorf("recovered %v, want http.ErrAbortHandler", rec)
		}
	}()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/admin/late", nil)
	sw := &sessionWriter{ResponseWriter: w, save: func() {}}
	sw.WriteHeader(200)
	st := &reqState{sess: a.store.Load(r), locale: "zh_TW"}
	r = r.WithContext(context.WithValue(r.Context(), stateKey{}, st))
	func() {
		defer a.recoverPanic(sw, r)
		panic("late")
	}()
}

func TestTrailingSlashFindsPage(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	a.Page("/users", "Users", func(*http.Request) (PageNode, error) { return Dashboard("U"), nil })
	if w := do(a, "GET", "/admin/users/", nil); w.Code != 200 {
		t.Errorf("/admin/users/: %d", w.Code)
	}
}

func TestVersionMismatchReflashes(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	a.Page("/save", "Save", func(r *http.Request) (PageNode, error) {
		sessionFrom(r).Flash("brume.flash", map[string]any{"type": "success", "message": "ok"})
		return Dashboard("s"), nil
	})
	withCookies := func(prev *httptest.ResponseRecorder, hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/admin", nil)
		for _, c := range prev.Result().Cookies() {
			r.AddCookie(c)
		}
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	first := do(a, "GET", "/admin/save", nil)
	mismatch := withCookies(first, map[string]string{"X-Inertia": "true", "X-Inertia-Version": "stale"})
	if mismatch.Code != 409 {
		t.Fatalf("mismatch %d", mismatch.Code)
	}
	b := brumeProps(t, pageOf(t, withCookies(mismatch, nil)))
	if f, _ := b["flash"].(map[string]any); f["message"] != "ok" {
		t.Errorf("flash lost across the version redirect: %v", b["flash"])
	}
}

func TestPartialReloadKeepsErrors(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	w := do(a, "GET", "/admin", map[string]string{"X-Inertia": "true", "X-Inertia-Partial-Component": "brume/page", "X-Inertia-Partial-Data": "envelope"})
	p := pageOf(t, w)
	if _, ok := p.Props["errors"]; !ok {
		t.Errorf("errors dropped: %v", p.Props)
	}
	if _, ok := p.Props["brume"]; ok {
		t.Errorf("brume should be skipped by the partial reload")
	}
}

func TestBuildErrors(t *testing.T) {
	var logs bytes.Buffer
	cfg := testConfig(admin)
	cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	a := newTestAdmin(t, cfg)
	a.Page("/gone", "Gone", func(*http.Request) (PageNode, error) {
		return nil, fmt.Errorf("order 7: %w", ErrNotFound)
	})
	a.Page("/mine", "Mine", func(*http.Request) (PageNode, error) { return nil, ErrForbidden })
	a.Page("/broken", "Broken", func(*http.Request) (PageNode, error) {
		return Dashboard("half"), fmt.Errorf("query: db down")
	})
	a.Page("/empty", "Empty", func(*http.Request) (PageNode, error) { return nil, nil })

	for target, status := range map[string]int{"/admin/gone": 404, "/admin/mine": 403, "/admin/broken": 500, "/admin/empty": 500} {
		for _, hdr := range []map[string]string{nil, inertiaHdr} {
			w := do(a, "GET", target, hdr)
			if w.Code != status {
				t.Fatalf("%s %v: %d, want %d", target, hdr, w.Code, status)
			}
			p := pageOf(t, w)
			contract.Assert(t, p.Props["envelope"], "PageEnvelope")
			if pg := envelopePage(t, p); pg["type"] != "error" || pg["status"] != float64(status) {
				t.Errorf("%s: page %v", target, pg)
			}
		}
		w := do(a, "GET", target, map[string]string{"Accept": "application/json"})
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != status {
			t.Errorf("%s json: %d", target, w.Code)
		}
		contract.Assert(t, body, "ErrorResponse")
	}
	if strings.Contains(do(a, "GET", "/admin/broken", nil).Body.String(), "db down") {
		t.Error("the error text leaked into the page")
	}
	if !strings.Contains(logs.String(), "level=ERROR") || !strings.Contains(logs.String(), "db down") || !strings.Contains(logs.String(), "returned no page") {
		t.Errorf("build errors not logged: %s", logs.String())
	}
	if strings.Contains(logs.String(), "order 7") {
		t.Errorf("ErrNotFound should not be logged as an error: %s", logs.String())
	}
}

func TestCacheControl(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	for _, tc := range []struct {
		target string
		hdr    map[string]string
	}{
		{"/admin", nil},
		{"/admin", inertiaHdr},
		{"/admin/nope", map[string]string{"Accept": "application/json"}},
		{"/admin/nope", nil},
	} {
		if got := do(a, "GET", tc.target, tc.hdr).Header().Get("Cache-Control"); got != "no-cache, private" {
			t.Errorf("%s %v: Cache-Control %q", tc.target, tc.hdr, got)
		}
	}
	guest := newTestAdmin(t, testConfig(nil))
	for _, hdr := range []map[string]string{nil, {"Accept": "application/json"}} {
		if got := do(guest, "GET", "/admin", hdr).Header().Get("Cache-Control"); got != "no-cache, private" {
			t.Errorf("guest %v: Cache-Control %q", hdr, got)
		}
	}
	login := newTestAdmin(t, builtInConfig())
	for _, hdr := range []map[string]string{nil, inertiaHdr} {
		if got := do(login, "GET", "/admin/login", hdr).Header().Get("Cache-Control"); got != "no-cache, private" {
			t.Errorf("login page %v: Cache-Control %q", hdr, got)
		}
	}
	// Hashed assets keep their long cache.
	m := regexp.MustCompile(`src="(/admin/_brume/assets/[^"]+\.js)"`).FindStringSubmatch(do(a, "GET", "/admin", nil).Body.String())
	if m == nil {
		t.Fatal("no script tag")
	}
	if got := do(a, "GET", m[1], nil).Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("asset Cache-Control %q", got)
	}
}

func TestEnvelopeEscapingRoundTrips(t *testing.T) {
	// The envelope is pre-encoded (json.RawMessage); it must still be HTML-safe and exact.
	tricky := `"</script><b>&'` + " "
	a := newTestAdmin(t, testConfig(admin))
	a.Page("/x", tricky, func(*http.Request) (PageNode, error) { return Dashboard(tricky).Card(tricky, tricky), nil })
	for _, hdr := range []map[string]string{nil, inertiaHdr} {
		w := do(a, "GET", "/admin/x", hdr)
		if strings.Contains(w.Body.String(), "</script><b>") {
			t.Errorf("%v: raw markup in the body", hdr)
		}
		p := pageOf(t, w)
		contract.Assert(t, p.Props["envelope"], "PageEnvelope")
		pg := envelopePage(t, p)
		card := pg["blocks"].([]any)[0].(map[string]any)
		if pg["title"] != tricky || card["title"] != tricky || card["body"] != tricky {
			t.Errorf("%v: %q", hdr, pg)
		}
	}
}
