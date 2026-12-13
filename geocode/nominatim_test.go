package geocode

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// clock is a settable now for the throttle and the cache.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestNominatim(t *testing.T) {
	var calls atomic.Int32
	var status atomic.Int32
	status.Store(200)
	var gotQuery, gotUA, gotAccept atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		gotQuery.Store(r.URL.RawQuery)
		gotUA.Store(r.Header.Get("User-Agent"))
		gotAccept.Store(r.Header.Get("Accept"))
		if s := int(status.Load()); s != 200 {
			w.WriteHeader(s)
			return
		}
		fmt.Fprint(w, `[
			{"display_name":"台北 101","lat":"25.03390000000001","lon":"121.5645"},
			{"display_name":"","lat":"1","lon":"1"},
			{"display_name":"out of range","lat":"91","lon":"1"},
			{"display_name":"not a number","lat":"x","lon":"1"},
			{"display_name":"number","lat":25.5,"lon":"-0"},
			"not an object",
			{"display_name":"c","lat":"1","lon":"1"},
			{"display_name":"d","lat":"2","lon":"2"},
			{"display_name":"e","lat":"3","lon":"3"},
			{"display_name":"f","lat":"4","lon":"4"}
		]`)
	}))
	defer srv.Close()

	clk := &clock{t: time.Unix(1_000_000, 0)}
	n := &Nominatim{URL: srv.URL + "/search", UserAgent: "brume-test (admin@example.com)", Countries: []string{"TW", " jp"}}
	n.now = clk.now
	ctx := context.Background()

	got, err := n.Search(ctx, "  台北\t 101 \n", "zh_TW")
	if err != nil {
		t.Fatal(err)
	}
	want := []Result{
		{Label: "台北 101", Lat: "25.0339", Lng: "121.5645"},
		{Label: "number", Lat: "25.5", Lng: "0"},
		{Label: "c", Lat: "1", Lng: "1"},
		{Label: "d", Lat: "2", Lng: "2"},
		{Label: "e", Lat: "3", Lng: "3"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("results = %#v\nwant %#v", got, want)
	}
	if q := gotQuery.Load().(string); q != "accept-language=zh-TW&countrycodes=tw%2Cjp&format=jsonv2&limit=5&q=%E5%8F%B0%E5%8C%97+101" {
		t.Errorf("query = %s", q)
	}
	if ua := gotUA.Load().(string); ua != "brume-test (admin@example.com)" {
		t.Errorf("User-Agent = %q", ua)
	}
	if acc := gotAccept.Load().(string); acc != "application/json" {
		t.Errorf("Accept = %q", acc)
	}

	// The same query (case and whitespace aside) is a cache hit: no request, no throttle.
	got[0].Label = "mutated"
	again, err := n.Search(ctx, "台北 101", "zh_TW")
	if err != nil || calls.Load() != 1 || again[0].Label != "台北 101" {
		t.Fatalf("cache hit: err %v, calls %d, %v", err, calls.Load(), again)
	}

	// Another query within the second is throttled, without a request.
	if _, err := n.Search(ctx, "高雄", "zh_TW"); !errors.Is(err, ErrThrottled) || calls.Load() != 1 {
		t.Fatalf("second request within 1s: err %v, calls %d", err, calls.Load())
	}

	// A 500 is ErrFailed and is not cached.
	clk.t = clk.t.Add(time.Second)
	status.Store(500)
	if _, err := n.Search(ctx, "高雄", "zh_TW"); !errors.Is(err, ErrFailed) || calls.Load() != 2 {
		t.Fatalf("500: err %v, calls %d", err, calls.Load())
	}
	clk.t = clk.t.Add(time.Second)
	status.Store(200)
	if _, err := n.Search(ctx, "高雄", "zh_TW"); err != nil || calls.Load() != 3 {
		t.Fatalf("after a 500: err %v, calls %d", err, calls.Load())
	}

	// The cache expires after CacheTTL (default 24h).
	clk.t = clk.t.Add(24*time.Hour + time.Second)
	if _, err := n.Search(ctx, "台北 101", "zh_TW"); err != nil || calls.Load() != 4 {
		t.Fatalf("expired: err %v, calls %d", err, calls.Load())
	}
}

func TestNominatimBadBodies(t *testing.T) {
	for name, body := range map[string]string{"object": `{"a":1}`, "null": `null`, "not json": `<html>`, "string": `"x"`} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body) }))
			defer srv.Close()
			n := &Nominatim{URL: srv.URL, UserAgent: "ua"}
			if _, err := n.Search(context.Background(), "abc", "en"); !errors.Is(err, ErrFailed) {
				t.Fatalf("err = %v, want ErrFailed", err)
			}
		})
	}
}

func TestNominatimTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	n := &Nominatim{URL: srv.URL, UserAgent: "ua", Timeout: 150 * time.Millisecond}
	start := time.Now()
	_, err := n.Search(context.Background(), "abc", "en")
	if elapsed := time.Since(start); !errors.Is(err, ErrFailed) || elapsed < 150*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("err %v after %v", err, elapsed)
	}
}

func TestNominatimNeedsUserAgent(t *testing.T) {
	n := &Nominatim{URL: "http://127.0.0.1:1"}
	_, err := n.Search(context.Background(), "abc", "en")
	if err == nil || !strings.Contains(err.Error(), "UserAgent") || errors.Is(err, ErrFailed) {
		t.Fatalf("err = %v", err)
	}
}

func TestNominatimCacheBound(t *testing.T) {
	clk := &clock{t: time.Unix(1_000_000, 0)}
	n := &Nominatim{now: clk.now}
	for i := range maxCacheEntries + 10 {
		clk.t = clk.t.Add(time.Millisecond)
		n.put(fmt.Sprint(i), []Result{{Label: "x"}}, time.Hour)
	}
	if len(n.cache) != maxCacheEntries {
		t.Fatalf("cache has %d entries", len(n.cache))
	}
	if _, ok := n.cache["0"]; ok {
		t.Error("the oldest entry was kept")
	}
	if _, ok := n.cache[fmt.Sprint(maxCacheEntries+9)]; !ok {
		t.Error("the newest entry was dropped")
	}
}
