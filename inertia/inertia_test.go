package inertia

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

var testShell = Shell{Lang: "zh-TW", Accent: "#123456", Title: "Brume", AssetTags: `<script type="module" src="/a.js"></script>`}

func inertiaReq(method string, hdr map[string]string) *http.Request {
	r := httptest.NewRequest(method, "/admin/users", nil)
	r.Header.Set("X-Inertia", "true")
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	return r
}

func TestFirstVisitRendersShell(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/admin", nil)
	Render(w, r, Page{Component: "Home", Props: map[string]any{"a": 1}, URL: "/admin", Version: "v1"}, testShell, 200)
	b := w.Body.String()
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	for _, want := range []string{`<html lang="zh-TW" style="--br-accent-custom: #123456">`, `<title inertia>Brume</title>`, `<div id="app" data-page="`, `<script type="module" src="/a.js"></script>`, `<body style="background-color: var(--br-surface-canvas)">`, `localStorage.getItem('brume.color-scheme')`} {
		if !strings.Contains(b, want) {
			t.Errorf("missing %q in %s", want, b)
		}
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type %q", ct)
	}
}

func TestShellNonce(t *testing.T) {
	w := httptest.NewRecorder()
	s := testShell
	s.Nonce = `n"1`
	Render(w, httptest.NewRequest("GET", "/", nil), Page{Component: "H"}, s, 200)
	if !strings.Contains(w.Body.String(), `<script nonce="n&#34;1">`) {
		t.Errorf("nonce not on script: %s", w.Body.String())
	}
}

func TestInertiaVisitReturnsJSON(t *testing.T) {
	w := httptest.NewRecorder()
	p := Page{Component: "Users", Props: map[string]any{"n": 2.0}, URL: "/admin/users", Version: "v1", ClearHistory: true}
	Render(w, inertiaReq("GET", nil), p, testShell, 200)
	h := w.Header()
	if h.Get("X-Inertia") != "true" || h.Get("Vary") != "X-Inertia" || h.Get("Content-Type") != "application/json" {
		t.Fatalf("headers %v", h)
	}
	var got Page
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, p) {
		t.Fatalf("got %+v want %+v", got, p)
	}
	if !strings.Contains(w.Body.String(), `"encryptHistory":false`) {
		t.Errorf("encryptHistory missing: %s", w.Body.String())
	}
}

func TestNilPropsEncodeAsObject(t *testing.T) {
	w := httptest.NewRecorder()
	Render(w, inertiaReq("GET", nil), Page{Component: "X"}, testShell, 200)
	if !strings.Contains(w.Body.String(), `"props":{}`) {
		t.Errorf("body %s", w.Body.String())
	}
}

func partialProps(calls map[string]int) map[string]any {
	f := func(k string) func() any {
		return func() any { calls[k]++; return k }
	}
	return map[string]any{"a": f("a"), "b": f("b"), "c": "plain"}
}

func decodeProps(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var got Page
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got.Props
}

func TestPartialReloadKeepsOnlyRequested(t *testing.T) {
	calls := map[string]int{}
	w := httptest.NewRecorder()
	r := inertiaReq("GET", map[string]string{"X-Inertia-Partial-Component": "Users", "X-Inertia-Partial-Data": "a, c"})
	Render(w, r, Page{Component: "Users", Props: partialProps(calls)}, testShell, 200)
	got := decodeProps(t, w)
	if !reflect.DeepEqual(got, map[string]any{"a": "a", "c": "plain"}) {
		t.Fatalf("props %v", got)
	}
	if calls["a"] != 1 || calls["b"] != 0 {
		t.Fatalf("calls %v", calls)
	}
}

func TestPartialExcept(t *testing.T) {
	calls := map[string]int{}
	w := httptest.NewRecorder()
	r := inertiaReq("GET", map[string]string{"X-Inertia-Partial-Component": "Users", "X-Inertia-Partial-Data": "a,b,c", "X-Inertia-Partial-Except": "b"})
	Render(w, r, Page{Component: "Users", Props: partialProps(calls)}, testShell, 200)
	got := decodeProps(t, w)
	if !reflect.DeepEqual(got, map[string]any{"a": "a", "c": "plain"}) || calls["b"] != 0 {
		t.Fatalf("props %v calls %v", got, calls)
	}
}

func TestPartialOtherComponentIsFull(t *testing.T) {
	calls := map[string]int{}
	w := httptest.NewRecorder()
	r := inertiaReq("GET", map[string]string{"X-Inertia-Partial-Component": "Other", "X-Inertia-Partial-Data": "a"})
	Render(w, r, Page{Component: "Users", Props: partialProps(calls)}, testShell, 200)
	if len(decodeProps(t, w)) != 3 || calls["a"] != 1 || calls["b"] != 1 {
		t.Fatalf("calls %v", calls)
	}
}

func TestFullLoadEvaluatesLazyProps(t *testing.T) {
	calls := map[string]int{}
	w := httptest.NewRecorder()
	Render(w, httptest.NewRequest("GET", "/", nil), Page{Component: "Users", Props: partialProps(calls)}, testShell, 200)
	if calls["a"] != 1 || calls["b"] != 1 {
		t.Fatalf("calls %v", calls)
	}
}

func TestVersionMismatch409(t *testing.T) {
	r := inertiaReq("GET", map[string]string{"X-Inertia-Version": "old"})
	if !VersionMismatch(r, "new") {
		t.Fatal("expected mismatch")
	}
	if VersionMismatch(inertiaReq("GET", map[string]string{"X-Inertia-Version": "new"}), "new") {
		t.Fatal("same version")
	}
	if VersionMismatch(inertiaReq("GET", nil), "new") {
		t.Fatal("absent header is not a mismatch")
	}
	if VersionMismatch(inertiaReq("POST", map[string]string{"X-Inertia-Version": "old"}), "new") {
		t.Fatal("non-GET")
	}
	w := httptest.NewRecorder()
	Location(w, r, "/admin/login")
	if w.Code != 409 || w.Header().Get("X-Inertia-Location") != "/admin/login" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	w = httptest.NewRecorder()
	Location(w, httptest.NewRequest("GET", "/x", nil), "/admin/login")
	if w.Code != 303 && w.Code != 302 || w.Header().Get("Location") != "/admin/login" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
}

func TestRedirect303ForPut(t *testing.T) {
	for m, want := range map[string]int{"PUT": 303, "PATCH": 303, "DELETE": 303, "GET": 302} {
		w := httptest.NewRecorder()
		Redirect(w, httptest.NewRequest(m, "/x", nil), "/admin")
		if w.Code != want || w.Header().Get("Location") != "/admin" {
			t.Errorf("%s: %d %v", m, w.Code, w.Header())
		}
	}
	w := httptest.NewRecorder()
	Redirect(w, inertiaReq("POST", nil), "/admin")
	if w.Code != 303 {
		t.Errorf("inertia POST: %d", w.Code)
	}
	w = httptest.NewRecorder()
	Redirect(w, httptest.NewRequest("POST", "/x", nil), "/admin")
	if w.Code != 302 {
		t.Errorf("plain POST: %d", w.Code)
	}
}

func TestDataPageEscaping(t *testing.T) {
	nasty := `"</script><b>&'`
	p := Page{Component: "H", Props: map[string]any{"app": map[string]any{"name": nasty}, "menu": []any{nasty}}, URL: "/admin", Version: "v"}
	s := testShell
	s.Title = nasty
	w := httptest.NewRecorder()
	Render(w, httptest.NewRequest("GET", "/admin", nil), p, s, 200)
	body := w.Body.String()
	if strings.Contains(body, "</script><b>") {
		t.Fatalf("raw breakout in html: %s", body)
	}
	m := regexp.MustCompile(`<div id="app" data-page="([^"]*)"></div>`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("data-page attribute not found: %s", body)
	}
	var got Page
	if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, p) {
		t.Fatalf("got %+v want %+v", got, p)
	}
	if !strings.Contains(body, "<title inertia>"+html.EscapeString(nasty)+"</title>") {
		t.Errorf("title not escaped: %s", body)
	}
}

func TestAlwaysPropSurvivesPartialReload(t *testing.T) {
	props := map[string]any{"a": "a", "b": "b", "errors": Always{Value: map[string]any{"x": "y"}}, "lazy": Always{Value: func() any { return 1.0 }}}
	for _, hdr := range []map[string]string{
		{"X-Inertia-Partial-Component": "Users", "X-Inertia-Partial-Data": "a"},
		{"X-Inertia-Partial-Component": "Users", "X-Inertia-Partial-Data": "a,b", "X-Inertia-Partial-Except": "errors,lazy"},
	} {
		w := httptest.NewRecorder()
		Render(w, inertiaReq("GET", hdr), Page{Component: "Users", Props: props}, testShell, 200)
		got := decodeProps(t, w)
		if !reflect.DeepEqual(got["errors"], map[string]any{"x": "y"}) || got["lazy"] != 1.0 {
			t.Errorf("%v: props %v", hdr, got)
		}
	}
	w := httptest.NewRecorder()
	Render(w, inertiaReq("GET", nil), Page{Component: "Users", Props: props}, testShell, 200)
	if got := decodeProps(t, w); len(got) != 4 || got["lazy"] != 1.0 {
		t.Errorf("full: %v", got)
	}
}
