package brume

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
)

func menuOf(t *testing.T, a *Admin, target string) (menu, crumbs []any) {
	t.Helper()
	b := brumeProps(t, pageOf(t, do(a, "GET", target, inertiaHdr)))
	contract.Assert(t, map[string]any{"brume": b}, "SharedProps")
	return b["menu"].([]any), b["breadcrumbs"].([]any)
}

func TestDefaultMenu(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	menu, _ := menuOf(t, a, "/admin")
	if got := mustJSON(menu); got != `[{"icon":"layout-dashboard","title":"儀表板","url":"/admin"}]` {
		t.Errorf("default menu %s", got)
	}
}

func TestMenuFiltersByAuthorizer(t *testing.T) {
	cfg := testConfig(admin)
	cfg.Authorizer = denyKeys{"users.view": true, "reports.export": true, "audit": true}
	a := newTestAdmin(t, cfg)
	noop := func(*http.Request) PageNode { return Dashboard("x") }
	a.Page("/users", "Users", noop, PermissionKey("users"))
	a.Page("/posts", "Posts", noop, PermissionKey("posts"))
	a.Menu(
		MenuItem{Title: "menu.dashboard", Icon: "layout-dashboard", URL: "/"},
		MenuItem{Title: "People", Icon: "users", Children: []MenuItem{
			MenuItem{Title: "Users", URL: "/users"},             // page key denied
			MenuItem{Title: "Users tab", URL: "/users?tab=1"},   // same page with a query: denied
			MenuItem{Title: "Users anchor", URL: "/users/#top"}, // same page with a fragment: denied
		}},
		MenuItem{Title: "Content", Children: []MenuItem{
			MenuItem{Title: "Posts", URL: "/posts"},                                 // allowed key
			MenuItem{Title: "Unregistered", URL: "/somewhere"},                      // no page: everyone
			MenuItem{Title: "Export", URL: "/export", Permission: "reports.export"}, // item permission denied
			MenuItem{Title: "Docs", URL: "https://example.com/docs"},                // absolute: kept
			MenuItem{Title: "Audit", URL: "//example.com/a", Permission: "audit"},   // absolute with denied permission
		}},
	)
	menu, _ := menuOf(t, a, "/admin")
	want := `[{"icon":"layout-dashboard","title":"儀表板","url":"/admin"},` +
		`{"children":[{"title":"Posts","url":"/admin/posts"},{"title":"Unregistered","url":"/admin/somewhere"},{"title":"Docs","url":"https://example.com/docs"}],"title":"Content"}]`
	if got := mustJSON(menu); got != want {
		t.Errorf("menu\n got %s\nwant %s", got, want)
	}
}

func TestBreadcrumbs(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	noop := func(*http.Request) PageNode { return Dashboard("x") }
	a.Page("/users", "Users", noop)
	a.Page("/users/edit", "Edit", noop)
	a.Page("/reports", "Reports", noop)
	a.Menu(
		MenuItem{Title: "menu.dashboard", Icon: "layout-dashboard", URL: "/"},
		MenuItem{Title: "使用者", Icon: "users", Children: []MenuItem{
			MenuItem{Title: "使用者列表", URL: "/users"},
		}},
	)
	crumbs := func(target string) string {
		_, c := menuOf(t, a, target)
		b, _ := json.Marshal(c)
		return string(b)
	}
	if got := crumbs("/admin"); got != `[]` {
		t.Errorf("home %s", got)
	}
	if got := crumbs("/admin/users/edit"); got != `[{"title":"儀表板","url":"/admin"},{"title":"使用者"},{"title":"使用者列表","url":"/admin/users"}]` {
		t.Errorf("prefix match %s", got)
	}
	if got := crumbs("/admin/users"); got != `[{"title":"儀表板","url":"/admin"},{"title":"使用者"},{"title":"使用者列表","url":"/admin/users"}]` {
		t.Errorf("exact %s", got)
	}
	if got := crumbs("/admin/reports"); got != `[]` {
		t.Errorf("off menu %s", got)
	}

	// Without a home item in the menu the first crumb is menu.home.
	b := newTestAdmin(t, testConfig(admin))
	b.Page("/users", "Users", noop)
	b.Menu(MenuItem{Title: "Users", URL: "/users"})
	_, c := menuOf(t, b, "/admin/users")
	if got := mustJSON(c); got != `[{"title":"首頁","url":"/admin"},{"title":"Users","url":"/admin/users"}]` {
		t.Errorf("home crumb %s", got)
	}
}
