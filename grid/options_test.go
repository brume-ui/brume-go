package grid

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/internal/memsource"
	"github.com/brume-ui/brume-go/source"
)

func customerOptions() (*source.OptionSource, *memsource.Source) {
	rows := memsource.New(
		source.Record{"id": int64(1), "name": "Bob", "email": "bob@x.test"},
		source.Record{"id": int64(2), "name": "Ann", "email": "ann@y.test"},
		source.Record{"id": int64(3), "name": "Ann", "email": "ann2@x.test"},
		source.Record{"id": int64(4), "name": "Cid", "email": "cid@y.test"},
	)
	return source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) { return rows, nil }, "name"), rows
}

// remoteGrid has a remote select on customer (value: the key), a remote multiple select on
// email (value: the email) and a static select.
func remoteGrid() (*Grid, *memsource.Source) {
	src, rows := customerOptions()
	g, _ := filterGrid(func(f *Filters) {
		f.Equal("customer", "客戶").RemoteSelect(src, "", "")
		f.In("emails", "信箱").RemoteMultipleSelect(src.Search("name", "email"), "email", "name")
		f.Equal("status", "狀態").Select(abOptions...)
	})
	return g, rows
}

func serveOptions(t *testing.T, g *Grid, key, rawQuery string) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	g.ServeEndpoint(context.Background(), testEnv, w, httptest.NewRequest("GET", "/admin/orders/_brume/options/"+key+"?"+rawQuery, nil), EndpointOptions, key)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s: %v", w.Body, err)
	}
	if w.Code == 200 {
		contract.Assert(t, body, "OptionsResponse")
	} else {
		contract.Assert(t, body, "ErrorResponse")
	}
	return w.Code, body
}

func TestGridOptionsLenient(t *testing.T) {
	g, rows := remoteGrid()
	item := func(v, l string) any { return map[string]any{"value": v, "label": l} }
	pagination := func(p, pp int, more bool) any {
		return map[string]any{"page": float64(p), "perPage": float64(pp), "hasMore": more}
	}
	for _, c := range []struct {
		key, query string
		data       []any
		pagination any
	}{
		{"customer", "", []any{item("2", "Ann"), item("3", "Ann"), item("1", "Bob"), item("4", "Cid")}, pagination(1, 20, false)},
		// Bad paging falls back to the defaults; per_page is clamped to 50.
		{"customer", "page=0&per_page=999", []any{item("2", "Ann"), item("3", "Ann"), item("1", "Bob"), item("4", "Cid")}, pagination(1, 50, false)},
		{"customer", "page=x&per_page=-1", []any{item("2", "Ann"), item("3", "Ann"), item("1", "Bob"), item("4", "Cid")}, pagination(1, 20, false)},
		{"customer", "page=2&per_page=3", []any{item("4", "Cid")}, pagination(2, 3, false)},
		{"customer", "per_page=3", []any{item("2", "Ann"), item("3", "Ann"), item("1", "Bob")}, pagination(1, 3, true)},
		// q is trimmed (Unicode spaces too) and searched in the label.
		{"customer", "q=%E3%80%80an%20", []any{item("2", "Ann"), item("3", "Ann")}, pagination(1, 20, false)},
		// value may be a scalar or a list; blanks dropped, duplicates once, in the asked order.
		{"customer", "value=3", []any{item("3", "Ann")}, pagination(1, 1, false)},
		{"customer", "value[]=4&value[]=&value[]=9&value[]=4&value[]=1", []any{item("4", "Cid"), item("1", "Bob")}, pagination(1, 3, false)},
		// The value field is email; the search fields name and email.
		{"emails", "value[]=cid@y.test", []any{item("cid@y.test", "Cid")}, pagination(1, 1, false)},
		{"emails", "q=X.TEST", []any{item("ann2@x.test", "Ann"), item("bob@x.test", "Bob")}, pagination(1, 20, false)},
	} {
		code, body := serveOptions(t, g, c.key, c.query)
		if code != 200 {
			t.Fatalf("%s?%s: %d %v", c.key, c.query, code, body)
		}
		if !reflect.DeepEqual(body["data"], c.data) || !reflect.DeepEqual(body["pagination"], c.pagination) {
			t.Errorf("%s?%s\n got %v %v\nwant %v %v", c.key, c.query, body["data"], body["pagination"], c.data, c.pagination)
		}
	}
	// 101 values: the first 100 are looked up.
	var many []string
	for i := 0; i < 101; i++ {
		many = append(many, "value[]=v"+strings.Repeat("x", i))
	}
	serveOptions(t, g, "emails", strings.Join(many, "&"))
	if q := rows.Queries[len(rows.Queries)-1]; len(q.Conditions[0].Values) != 100 {
		t.Errorf("looked up %d values", len(q.Conditions[0].Values))
	}

	// A key without remote options keeps the 404.
	for _, key := range []string{"status", "nope"} {
		if code, body := serveOptions(t, g, key, ""); code != 404 || body["message"] != "This list does not offer that." {
			t.Errorf("%s: %d %v", key, code, body)
		}
	}
	// A source that fails is a 500.
	rows.Err = errors.New("db down")
	if code, _ := serveOptions(t, g, "customer", ""); code != 500 {
		t.Errorf("failing source: %d", code)
	}
}

func TestRemoteFilterChipLabel(t *testing.T) {
	g, _ := remoteGrid()
	page := envelopeIn(t, g, "en", "filter[customer]=2&filter[emails][]=cid@y.test&filter[emails][]=who@z.test")
	inputs := map[string]any{}
	for _, it := range page["filters"].(map[string]any)["items"].([]any) {
		def := it.(map[string]any)
		inputs[def["key"].(string)] = def["input"]
	}
	if want := map[string]any{"type": "select", "remote": true}; !reflect.DeepEqual(inputs["customer"], want) {
		t.Errorf("customer input %v", inputs["customer"])
	}
	if want := map[string]any{"type": "multipleSelect", "remote": true}; !reflect.DeepEqual(inputs["emails"], want) {
		t.Errorf("emails input %v", inputs["emails"])
	}
	chips := map[string]any{}
	for _, c := range page["appliedFilters"].([]any) {
		chips[c.(map[string]any)["key"].(string)] = c.(map[string]any)["display"]
	}
	if chips["customer"] != "Ann" || chips["emails"] != "Cid, who@z.test" {
		t.Errorf("chips %v", chips)
	}
	if qf := queryFilters(page); !reflect.DeepEqual(qf["customer"], "2") {
		t.Errorf("query filters %v", qf)
	}

	// A lookup that fails leaves the value as the chip's text.
	src, failing := customerOptions()
	failing.Err = errors.New("db down")
	g, _ = filterGrid(func(f *Filters) { f.Equal("customer", "客戶").RemoteSelect(src, "", "") })
	page = envelopeIn(t, g, "en", "filter[customer]=2")
	if c := page["appliedFilters"].([]any)[0].(map[string]any); c["display"] != "2" {
		t.Errorf("failing chip %v", c)
	}
}

func TestRemoteFilterDeclaration(t *testing.T) {
	src, _ := customerOptions()
	for name, fn := range map[string]func(f *Filters){
		"nil source":       func(f *Filters) { f.Equal("c", "C").RemoteSelect(nil, "", "") },
		"multiple on like": func(f *Filters) { f.Like("c", "C").RemoteMultipleSelect(src, "", "") },
		"between":          func(f *Filters) { f.Between("c", "C").RemoteSelect(src, "", "") },
		"bad value field":  func(f *Filters) { f.Equal("c", "C").RemoteSelect(src, "a.b", "") },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			filterGrid(fn)
		})
	}
}
