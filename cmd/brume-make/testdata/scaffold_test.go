// Compiled in a temporary module alongside the generated files.
package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/source"
)

type customer struct{}

func (customer) ID() string        { return "1" }
func (customer) Name() string      { return "Demo" }
func (customer) Login() string     { return "Demo" }
func (customer) AvatarURL() string { return "" }

type records struct {
	source.DataSource
	rows []source.Record
}

func (s *records) Key() source.Key { return source.Key{Field: "id", Integer: true} }
func (s *records) Create(_ context.Context, v source.Record) (string, error) {
	v["id"] = 1
	s.rows = append(s.rows, v)
	return "1", nil
}
func (s *records) Query(_ context.Context, q source.Query) (source.Result, error) {
	return source.Result{Rows: s.rows, Total: len(s.rows)}, nil
}
func (s *records) Find(_ context.Context, key string) (source.Record, error) {
	if key == "1" {
		return s.rows[0], nil
	}
	return nil, source.ErrNotFound
}

func TestGeneratedHTTP(t *testing.T) {
	s := &records{}
	for _, want := range []string{"1", ""} {
		if id, err := SeedProducts(context.Background(), s); err != nil || id != want {
			t.Fatal(id, err)
		}
	}
	if len(s.rows) != 1 || s.rows[0]["name"] != "Sample" {
		t.Fatal(s.rows)
	}
	m := ProductsModel{Name: "Green tea", Price: 99}
	s.rows[0] = m.Record()
	s.rows[0]["id"] = 1
	s.rows[0]["secret"] = "never-display"
	locale := "zh_TW"
	r := Products{Open: func(*http.Request) source.DataSource { return s }, Locale: func(*http.Request) string { return locale }}
	a, err := brume.New(brume.Config{Secret: []byte(strings.Repeat("x", 32)), LoginURL: "/login", CurrentUser: func(*http.Request) (auth.User, bool) { return customer{}, true }})
	if err != nil {
		t.Fatal(err)
	}
	a.Resource("products", "Products", r, brume.PermissionKey("products"))
	get := func(path string, want ...string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/admin/products"+path, nil)
		req.Header.Set("X-Inertia", "true")
		a.ServeHTTP(w, req)
		if w.Code != 200 || strings.Contains(w.Body.String(), "never-display") {
			t.Fatalf("%s %d %.500s", path, w.Code, w.Body.String())
		}
		for _, part := range want {
			if !strings.Contains(w.Body.String(), part) {
				t.Fatalf("%s missing %q %.400s", path, part, w.Body.String())
			}
		}
		return w
	}
	first := get("", "Green tea", "查看編號", "價格")
	get("/create", "價格", "名稱")
	get("/show/1", "詳細資料", "Green tea", "價格")
	req := httptest.NewRequest("POST", "/admin/products/_brume/actions/inspect", strings.NewReader(`{"target":"row","ids":["1"]}`))
	for _, c := range first.Result().Cookies() {
		req.AddCookie(c)
		if c.Name == "XSRF-TOKEN" {
			req.Header.Set("X-XSRF-TOKEN", c.Value)
		}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "查看編號 #1") {
		t.Fatal(w.Code, w.Body)
	}
	locale = "en"
	get("/show/1", "Details", "Green tea", "price")
}
