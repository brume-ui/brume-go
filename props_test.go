package brume

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/internal/contract"
)

func TestSharedPropsMatchSchema(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	p := pageOf(t, do(a, "GET", "/admin", inertiaHdr))
	b := brumeProps(t, p)
	contract.Assert(t, map[string]any{"brume": b}, "SharedProps")

	app := b["app"].(map[string]any)
	wantApp := map[string]any{
		"name": "Brume", "logo": nil, "locale": "zh-TW", "locales": []any{"zh-TW", "en", "zh-CN"},
		"homeUrl": "/admin", "logoutUrl": "/admin/logout",
		"layout": map[string]any{"menuPosition": "side", "accent": "#0e7490", "sidebarCollapsible": true, "breadcrumbs": true},
	}
	if !reflect.DeepEqual(app, wantApp) {
		t.Errorf("app %v", app)
	}
	wantUser := map[string]any{"id": "1", "name": "管理員", "username": "admin", "avatar": nil}
	if got := b["auth"].(map[string]any)["user"]; !reflect.DeepEqual(got, wantUser) {
		t.Errorf("user %v", got)
	}
	if b["flash"] != nil || b["schemaVersion"] != SchemaVersion {
		t.Errorf("flash %v schemaVersion %v", b["flash"], b["schemaVersion"])
	}
	if !reflect.DeepEqual(p.Props["errors"], map[string]any{}) {
		t.Errorf("errors %v", p.Props["errors"])
	}

	// Config values reach the props; a guest (on the built-in login page) has
	// no user and no menu, and built-in mode signs out at <prefix>/logout.
	f := false
	cfg := builtInConfig()
	cfg.AppName, cfg.LogoURL, cfg.Accent, cfg.MenuPosition, cfg.Breadcrumbs, cfg.Prefix = "Ops", "/logo.png", "#112233", "top", &f, "/ops/"
	g := newTestAdmin(t, cfg)
	gb := brumeProps(t, pageOf(t, do(g, "GET", "/ops/login", inertiaHdr)))
	contract.Assert(t, map[string]any{"brume": gb}, "SharedProps")
	gapp := gb["app"].(map[string]any)
	if gapp["name"] != "Ops" || gapp["logo"] != "/logo.png" || gapp["homeUrl"] != "/ops" || gapp["logoutUrl"] != "/ops/logout" {
		t.Errorf("guest app %v", gapp)
	}
	if l := gapp["layout"].(map[string]any); l["accent"] != "#112233" || l["menuPosition"] != "top" || l["breadcrumbs"] != false || l["sidebarCollapsible"] != true {
		t.Errorf("layout %v", l)
	}
	if gb["auth"].(map[string]any)["user"] != nil || len(gb["menu"].([]any)) != 0 {
		t.Errorf("guest auth %v menu %v", gb["auth"], gb["menu"])
	}
}

func TestBuiltInModeResolvesUserFromSession(t *testing.T) {
	a := newTestAdmin(t, Config{Secret: testSecret, Auth: stubAuth{users: map[string]auth.User{"1": admin}}})
	var seen auth.User
	a.Page("/who", "Who", func(r *http.Request) (PageNode, error) {
		seen, _ = auth.UserFrom(r.Context())
		return Dashboard("who"), nil
	})
	// No session: a guest, sent to the login.
	if w := do(a, "GET", "/admin/who", inertiaHdr); w.Code != 302 || w.Header().Get("Location") != "/admin/login" || seen != nil {
		t.Fatalf("expected the login redirect, got %d %v", w.Code, w.Header())
	}
	// A session holding brume.user_id.
	sess := a.store.Load(httptest.NewRequest("GET", "/", nil))
	sess.Put("brume.user_id", "1")
	rec := httptest.NewRecorder()
	if err := a.store.Save(rec, httptest.NewRequest("GET", "/", nil), sess); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/admin/who", nil)
	r.Header.Set("X-Inertia", "true")
	for _, c := range rec.Result().Cookies() {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	b := brumeProps(t, pageOf(t, w))
	if u := b["auth"].(map[string]any)["user"].(map[string]any); u["username"] != "admin" || seen == nil || seen.ID() != "1" {
		t.Errorf("user %v seen %v", u, seen)
	}
	// An id Find refuses reads as a guest.
	sess.Put("brume.user_id", "9")
	rec = httptest.NewRecorder()
	_ = a.store.Save(rec, httptest.NewRequest("GET", "/", nil), sess)
	r = httptest.NewRequest("GET", "/admin/who", nil)
	r.Header.Set("X-Inertia", "true")
	for _, c := range rec.Result().Cookies() {
		r.AddCookie(c)
	}
	w = httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 302 || w.Header().Get("Location") != "/admin/login" {
		t.Errorf("unknown id should be a guest: %d %v", w.Code, w.Header())
	}
}

func TestFlashAndErrorsFromSession(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	a.Page("/save", "Save", func(r *http.Request) (PageNode, error) {
		s := sessionFrom(r)
		s.Flash("brume.flash", map[string]any{"type": "success", "message": "已儲存"})
		s.Flash("errors", map[string]any{"name": "必填"})
		return Dashboard("saved"), nil
	})
	first := do(a, "GET", "/admin/save", nil)
	r := httptest.NewRequest("GET", "/admin", nil)
	r.Header.Set("X-Inertia", "true")
	for _, c := range first.Result().Cookies() {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	p := pageOf(t, w)
	b := brumeProps(t, p)
	contract.Assert(t, map[string]any{"brume": b}, "SharedProps")
	flash, _ := b["flash"].(map[string]any)
	if flash["type"] != "success" || flash["message"] != "已儲存" || len(flash["id"].(string)) != 36 {
		t.Errorf("flash %v", b["flash"])
	}
	if !reflect.DeepEqual(p.Props["errors"], map[string]any{"name": "必填"}) {
		t.Errorf("errors %v", p.Props["errors"])
	}
}

func TestLocaleFallback(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	get := func(cookie string) (*httptest.ResponseRecorder, map[string]any) {
		r := httptest.NewRequest("GET", "/admin", nil)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "brume_locale", Value: cookie})
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w, brumeProps(t, pageOf(t, w))
	}
	for cookie, want := range map[string]string{"": "zh-TW", "fr": "zh-TW", "zh_TW": "zh-TW", "en": "en", "zh-CN": "zh-CN"} {
		w, b := get(cookie)
		if got := b["app"].(map[string]any)["locale"]; got != want {
			t.Errorf("cookie %q: locale %v", cookie, got)
		}
		if !strings.Contains(w.Body.String(), `<html lang="`+want+`"`) {
			t.Errorf("cookie %q: html lang", cookie)
		}
	}
	_, b := get("en")
	if b["menu"].([]any)[0].(map[string]any)["title"] != "Dashboard" {
		t.Errorf("menu not translated: %v", b["menu"])
	}

	// A locale the project did not enable falls back too.
	cfg := testConfig(admin)
	cfg.Locales = []string{"zh_TW", "en"}
	a = newTestAdmin(t, cfg)
	_, b = get("zh-CN")
	if b["app"].(map[string]any)["locale"] != "zh-TW" || len(b["app"].(map[string]any)["locales"].([]any)) != 2 {
		t.Errorf("not enabled: %v", b["app"])
	}
}

func TestCurrentUserOnContext(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	var got auth.User
	a.Page("/me", "Me", func(r *http.Request) (PageNode, error) {
		got, _ = auth.UserFrom(r.Context())
		return Dashboard("me"), nil
	})
	do(a, "GET", "/admin/me", nil)
	if got == nil || got.Login() != "admin" {
		t.Errorf("user on context: %v", got)
	}
	if _, ok := auth.UserFrom(context.Background()); ok {
		t.Error("empty context has a user")
	}
}
