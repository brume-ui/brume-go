package brume

import (
	"net/http"
	"strings"
	"testing"
)

func TestDetailPages(t *testing.T) {
	for _, prefix := range []string{"", "/admin"} {
		cfg := testConfig(admin)
		cfg.Prefix = prefix + "/"
		cfg.Authorizer = denyKeys{"private": true}
		a := newTestAdmin(t, cfg)
		detail := func(r *http.Request) (PageNode, error) {
			if r.PathValue("id") == "missing" {
				return nil, ErrNotFound
			}
			return Dashboard("item-" + r.PathValue("id")), nil
		}
		a.PagePattern("/items/{id}", "Detail", detail)
		a.PagePattern("/private/{id}", "Private", detail, PermissionKey("private"))
		a.Page("/items/new", "New", func(*http.Request) (PageNode, error) { return Dashboard("fixed"), nil })
		for path, status := range map[string]int{"/items/123": 200, "/items/new": 200, "/items/123/edit": 404, "/items/missing": 404, "/items/_brume": 404, "/items/%2F": 404, "/private/42": 403} {
			for _, hdr := range []map[string]string{nil, inertiaHdr} {
				w := do(a, "GET", prefix+path, hdr)
				if w.Code != status {
					t.Fatalf("%s got %d want %d", path, w.Code, status)
				}
				if path == "/items/123" && !strings.Contains(w.Body.String(), "item-123") || path == "/items/new" && !strings.Contains(w.Body.String(), "fixed") {
					t.Fatal(path)
				}
			}
		}
	}
}
func TestAmbiguousPattern(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	a.PagePattern("/items/{id}", "", a.defaultHome)
	defer func() {
		if recover() == nil {
			t.Fatal("expected ambiguous pattern to panic")
		}
	}()
	a.PagePattern("/items/{slug}", "", a.defaultHome)
}
