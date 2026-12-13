package brume

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/geocode"
	"github.com/brume-ui/brume-go/internal/contract"
)

// fakeGeocoder answers results or err and records the calls.
type fakeGeocoder struct {
	results []geocode.Result
	err     error
	panics  bool
	calls   []string // "query|locale"
}

func (g *fakeGeocoder) Search(_ context.Context, query, locale string) ([]geocode.Result, error) {
	g.calls = append(g.calls, query+"|"+locale)
	if g.panics {
		panic("geocoder bug")
	}
	return g.results, g.err
}

func geocodeAdmin(t *testing.T, g geocode.Geocoder, logs *bytes.Buffer) *Admin {
	t.Helper()
	cfg := testConfig(admin)
	if g != nil {
		cfg.Geocoder = g
	}
	if logs != nil {
		cfg.Logger = slog.New(slog.NewTextHandler(logs, nil))
	}
	return newTestAdmin(t, cfg)
}

func geocodeBody(t *testing.T, w *httptest.ResponseRecorder, definition string) map[string]any {
	t.Helper()
	if cc := w.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", w.Body.String(), err)
	}
	contract.Assert(t, body, definition)
	return body
}

func TestGeocodeEndpoint(t *testing.T) {
	long := strings.Repeat("長", 250)
	g := &fakeGeocoder{results: []geocode.Result{
		{Label: "台北 101", Lat: "25.03390000000001", Lng: "+121.5645"},
		{Label: "  ", Lat: "1", Lng: "1"},
		{Label: "bad \xff utf8", Lat: "1", Lng: "1"},
		{Label: "lat out of range", Lat: "90.0000001", Lng: "1"},
		{Label: "lng out of range", Lat: "1", Lng: "-180.5"},
		{Label: "not a number", Lat: "abc", Lng: "1"},
		{Label: long, Lat: "-0", Lng: "180"},
		{Label: "c", Lat: "1", Lng: "1"},
		{Label: "d", Lat: "2", Lng: "2"},
		{Label: "e", Lat: "3", Lng: "3"},
		{Label: "f", Lat: "4", Lng: "4"},
	}}
	a := geocodeAdmin(t, g, nil)

	w := do(a, "GET", "/admin/_brume/geocode?q=%20%E5%8F%B0%E5%8C%97%20101%0A", jsonHdr)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	body := geocodeBody(t, w, "GeocodeResponse")
	want := []any{
		map[string]any{"label": "台北 101", "lat": "25.0339", "lng": "121.5645"},
		map[string]any{"label": strings.Repeat("長", 200), "lat": "0", "lng": "180"},
		map[string]any{"label": "c", "lat": "1", "lng": "1"},
		map[string]any{"label": "d", "lat": "2", "lng": "2"},
		map[string]any{"label": "e", "lat": "3", "lng": "3"},
	}
	if !reflect.DeepEqual(body["results"], want) {
		t.Errorf("results = %v", body["results"])
	}
	if !reflect.DeepEqual(g.calls, []string{"台北 101|zh_TW"}) {
		t.Errorf("calls = %v", g.calls)
	}

	// No results is an empty list, not null.
	g.results = nil
	w = do(a, "GET", "/admin/_brume/geocode?q=nowhere", jsonHdr)
	if body := geocodeBody(t, w, "GeocodeResponse"); w.Code != 200 || !reflect.DeepEqual(body["results"], []any{}) {
		t.Errorf("empty: %d %s", w.Code, w.Body)
	}

	// The locale is the request's.
	g.calls = nil
	w = do(a, "GET", "/admin/_brume/geocode?q=nowhere", map[string]string{"Accept": "application/json", "Cookie": "brume_locale=en"})
	if w.Code != 200 || !reflect.DeepEqual(g.calls, []string{"nowhere|en"}) {
		t.Errorf("locale: %d %v", w.Code, g.calls)
	}

	// The query: PHP trim, then 2..200 characters (runes), valid UTF-8.
	msg := "請輸入 2 到 200 個字元再搜尋。"
	g.calls = nil
	for _, q := range []string{"", "a", "%20a%20", "%00a", strings.Repeat("%E9%95%B7", 201), "%FF%FE", "&q[]=ab"} {
		target := "/admin/_brume/geocode?q=" + q
		if q == "&q[]=ab" {
			target = "/admin/_brume/geocode?q[]=ab"
		}
		w := do(a, "GET", target, jsonHdr)
		if w.Code != 422 {
			t.Errorf("q %q: status %d", q, w.Code)
			continue
		}
		body := geocodeBody(t, w, "ErrorResponse")
		if body["message"] != msg || !reflect.DeepEqual(body["errors"], map[string]any{"q": []any{msg}}) {
			t.Errorf("q %q: %v", q, body)
		}
	}
	if len(g.calls) != 0 {
		t.Errorf("the geocoder was called for invalid queries: %v", g.calls)
	}
	if w := do(a, "GET", "/admin/_brume/geocode?q="+strings.Repeat("%E9%95%B7", 200), jsonHdr); w.Code != 200 {
		t.Errorf("200 characters: status %d", w.Code)
	}
	if w := do(a, "GET", "/admin/_brume/geocode?q=ab", map[string]string{"Accept": "application/json", "Cookie": "brume_locale=en"}); w.Code != 200 {
		t.Errorf("2 characters: status %d", w.Code)
	}
	w = do(a, "GET", "/admin/_brume/geocode?q=a", map[string]string{"Accept": "application/json", "Cookie": "brume_locale=en"})
	if body := geocodeBody(t, w, "ErrorResponse"); body["message"] != "Enter 2 to 200 characters to search." {
		t.Errorf("en: %v", body)
	}
}

func TestGeocodeEndpointErrors(t *testing.T) {
	cases := []struct {
		name    string
		g       *fakeGeocoder
		status  int
		message string
		logged  bool
	}{
		{"throttled", &fakeGeocoder{err: fmt.Errorf("wrapped: %w", geocode.ErrThrottled)}, 429, "搜尋太頻繁，請稍後再試。", false},
		{"failed", &fakeGeocoder{err: fmt.Errorf("status 500: %w", geocode.ErrFailed)}, 502, "目前無法搜尋地址，請直接輸入座標。", false},
		{"other error", &fakeGeocoder{err: errors.New("boom")}, 502, "目前無法搜尋地址，請直接輸入座標。", true},
		{"panic", &fakeGeocoder{panics: true}, 502, "目前無法搜尋地址，請直接輸入座標。", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var logs bytes.Buffer
			a := geocodeAdmin(t, c.g, &logs)
			w := do(a, "GET", "/admin/_brume/geocode?q=taipei", jsonHdr)
			if w.Code != c.status {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			body := geocodeBody(t, w, "ErrorResponse")
			if body["message"] != c.message || body["errors"] != nil {
				t.Errorf("body = %v", body)
			}
			if ra := w.Header().Get("Retry-After"); (c.status == 429) != (ra == "1") {
				t.Errorf("Retry-After = %q", ra)
			}
			if got := strings.Contains(logs.String(), "brume: geocode"); got != c.logged {
				t.Errorf("logged = %v: %s", got, logs.String())
			}
		})
	}

	// A real Nominatim behind a slow server degrades to a 502 within about its Timeout.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	a := geocodeAdmin(t, &geocode.Nominatim{URL: srv.URL, UserAgent: "brume-test", Timeout: 200 * time.Millisecond}, nil)
	start := time.Now()
	w := do(a, "GET", "/admin/_brume/geocode?q=taipei", jsonHdr)
	if elapsed := time.Since(start); w.Code != 502 || elapsed > 2*time.Second {
		t.Fatalf("slow Nominatim: %d after %v", w.Code, elapsed)
	}
}

func TestGeocodeEndpointAccess(t *testing.T) {
	g := &fakeGeocoder{results: []geocode.Result{{Label: "x", Lat: "1", Lng: "1"}}}

	// Signed out: the usual 401.
	cfg := testConfig(nil)
	cfg.Geocoder = g
	guest := newTestAdmin(t, cfg)
	w := do(guest, "GET", "/admin/_brume/geocode?q=taipei", jsonHdr)
	if w.Code != 401 {
		t.Errorf("guest: %d", w.Code)
	}
	contract.Assert(t, jsonBody(t, w), "ErrorResponse")

	// No geocoder: the route does not exist.
	if w := do(geocodeAdmin(t, nil, nil), "GET", "/admin/_brume/geocode?q=taipei", jsonHdr); w.Code != 404 {
		t.Errorf("no geocoder: %d", w.Code)
	}

	// A POST is not this route's method.
	a := geocodeAdmin(t, g, nil)
	if w := do(a, "DELETE", "/admin/_brume/geocode?q=taipei", jsonHdr); w.Code == 200 || len(g.calls) != 0 {
		t.Errorf("DELETE: %d, calls %v", w.Code, g.calls)
	}

	// 30 a minute per user; the 31st is a 429 without a geocoder call. Invalid queries count too.
	for i := range 30 {
		q := "taipei"
		if i == 0 {
			q = "a"
		}
		if w := do(a, "GET", "/admin/_brume/geocode?q="+q, jsonHdr); w.Code != 200 && !(i == 0 && w.Code == 422) {
			t.Fatalf("call %d: %d", i+1, w.Code)
		}
	}
	calls := len(g.calls)
	w = do(a, "GET", "/admin/_brume/geocode?q=taipei", jsonHdr)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || len(g.calls) != calls {
		t.Fatalf("31st: %d, Retry-After %q, calls %d→%d", w.Code, w.Header().Get("Retry-After"), calls, len(g.calls))
	}
	contract.Assert(t, jsonBody(t, w), "ErrorResponse")

	// Another user has their own count, and uploads keep theirs.
	cfg = testConfig(testUser{id: "2", name: "B", login: "b"})
	cfg.Geocoder = g
	other := newTestAdmin(t, cfg)
	other.geocodeThrottle = a.geocodeThrottle
	if w := do(other, "GET", "/admin/_brume/geocode?q=taipei", jsonHdr); w.Code != 200 {
		t.Errorf("another user: %d", w.Code)
	}
	if too, _, _ := a.uploadThrottle.TooMany(context.Background(), "brume-upload:/products|create|1"); too {
		t.Error("geocode searches counted against uploads")
	}
}

func TestGeocodeURLInForms(t *testing.T) {
	e := newUploadEnv(t, admin, productAbilities)
	e.res.fields = func(f *form.Form) { f.Map("place", "地點", "lat", "lng") }
	if strings.Contains(do(e.a, "GET", "/admin/products/create", inertiaHdr).Body.String(), "_brume/geocode") {
		t.Error("a search URL without a geocoder")
	}
	e.a.cfg.Geocoder = &fakeGeocoder{}
	if body := do(e.a, "GET", "/admin/products/create", inertiaHdr).Body.String(); !strings.Contains(body, `"search":{"url":"/admin/_brume/geocode"}`) {
		t.Errorf("no search URL: %s", body)
	}
}
