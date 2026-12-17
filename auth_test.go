package brume

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/internal/session"
)

var errAccountDisabled = fmt.Errorf("%w: account disabled", auth.ErrInvalidCredentials)

// pwAuth signs users in by login and password; "disabled" is refused with an
// error wrapping auth.ErrInvalidCredentials whatever the password.
type pwAuth struct {
	users     map[string]testUser // by login
	passwords map[string]string   // by login
}

func newPwAuth() pwAuth {
	return pwAuth{
		users:     map[string]testUser{"admin": admin, "disabled": {id: "2", name: "Off", login: "disabled"}, "a@b.co": {id: "3", name: "Mail", login: "a@b.co"}},
		passwords: map[string]string{"admin": "secret", "disabled": "secret", "a@b.co": "secret"},
	}
}

func (p pwAuth) Attempt(_ context.Context, login, password string) (auth.User, error) {
	if login == "disabled" {
		return nil, errAccountDisabled
	}
	u, ok := p.users[login]
	if !ok || p.passwords[login] != password {
		return nil, auth.ErrInvalidCredentials
	}
	return u, nil
}

func (p pwAuth) Find(_ context.Context, id string) (auth.User, error) {
	for _, u := range p.users {
		if u.id == id {
			return u, nil
		}
	}
	return nil, auth.ErrUserNotFound
}

func builtInConfig() Config {
	cfg := testConfig(nil)
	cfg.CurrentUser, cfg.LoginURL = nil, ""
	cfg.Auth = newPwAuth()
	return cfg
}

// client is a browser: it keeps cookies and sends the XSRF token back.
type client struct {
	t   *testing.T
	h   http.Handler
	jar map[string]*http.Cookie
	ip  string
}

func newClient(t *testing.T, h http.Handler) *client {
	return &client{t: t, h: h, jar: map[string]*http.Cookie{}, ip: "192.0.2.1"}
}

func (c *client) do(method, target, body string, hdr map[string]string) *httptest.ResponseRecorder {
	c.t.Helper()
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.RemoteAddr = net.JoinHostPort(c.ip, "5555")
	for _, ck := range c.jar {
		r.AddCookie(ck)
	}
	if x, ok := c.jar["XSRF-TOKEN"]; ok {
		r.Header.Set("X-XSRF-TOKEN", x.Value)
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		if ck.MaxAge < 0 {
			delete(c.jar, ck.Name)
		} else {
			c.jar[ck.Name] = ck
		}
	}
	return w
}

func (c *client) get(target string, hdr map[string]string) *httptest.ResponseRecorder {
	return c.do("GET", target, "", hdr)
}

// login posts the Inertia login form as JSON (what brume-ui's useForm sends).
func (c *client) login(username, password string) *httptest.ResponseRecorder {
	c.t.Helper()
	if _, ok := c.jar["XSRF-TOKEN"]; !ok {
		c.get("/admin/login", inertiaHdr)
	}
	body, _ := json.Marshal(map[string]any{"username": username, "password": password, "remember": true})
	return c.do("POST", "/admin/login", string(body), map[string]string{"X-Inertia": "true", "Content-Type": "application/json"})
}

func (c *client) session(a *Admin) *session.Session {
	r := httptest.NewRequest("GET", "/admin", nil)
	for _, ck := range c.jar {
		r.AddCookie(ck)
	}
	return a.store.Load(r)
}

// setSession stores the session in the client's cookies.
func (c *client) setSession(a *Admin, sess *session.Session) {
	rec := httptest.NewRecorder()
	if err := a.store.Save(rec, httptest.NewRequest("GET", "/admin", nil), sess); err != nil {
		c.t.Fatal(err)
	}
	for _, ck := range rec.Result().Cookies() {
		c.jar[ck.Name] = ck
	}
}

// loginErrors follows a failed login to the login page and returns its errors prop.
func (c *client) loginErrors(w *httptest.ResponseRecorder) map[string]any {
	c.t.Helper()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/admin/login" {
		c.t.Fatalf("failed login: %d %v %s", w.Code, w.Header(), w.Body)
	}
	p := pageOf(c.t, c.get("/admin/login", inertiaHdr))
	errs, _ := p.Props["errors"].(map[string]any)
	return errs
}

func wantRedirect(t *testing.T, w *httptest.ResponseRecorder, code int, loc string) {
	t.Helper()
	if w.Code != code || w.Header().Get("Location") != loc {
		t.Fatalf("got %d Location %q, want %d %q (%s)", w.Code, w.Header().Get("Location"), code, loc, w.Body)
	}
}

func TestLoginPageProps(t *testing.T) {
	a := newTestAdmin(t, builtInConfig())
	c := newClient(t, a)
	w := c.get("/admin/login", inertiaHdr)
	p := pageOf(t, w)
	if w.Code != 200 || p.Component != "brume/login" || p.URL != "/admin/login" {
		t.Fatalf("%d %+v", w.Code, p)
	}
	b := brumeProps(t, p)
	contract.Assert(t, map[string]any{"brume": b}, "SharedProps")
	if b["auth"].(map[string]any)["user"] != nil || len(b["menu"].([]any)) != 0 {
		t.Errorf("guest props %v", b)
	}
	if !reflect.DeepEqual(p.Props["errors"], map[string]any{}) {
		t.Errorf("errors %v", p.Props["errors"])
	}
	if _, ok := p.Props["status"]; ok {
		t.Errorf("status should be absent: %v", p.Props)
	}
	if _, ok := p.Props["loginField"]; ok {
		t.Errorf("loginField should be absent: %v", p.Props)
	}
	contract.Assert(t, map[string]any{}, "LoginPageProps")

	// A flashed status shows once.
	sess := c.session(a)
	sess.Flash("status", "密碼已重設。")
	c.setSession(a, sess)
	p = pageOf(t, c.get("/admin/login", inertiaHdr))
	if p.Props["status"] != "密碼已重設。" {
		t.Errorf("status %v", p.Props["status"])
	}
	contract.Assert(t, map[string]any{"status": p.Props["status"]}, "LoginPageProps")
	if p = pageOf(t, c.get("/admin/login", inertiaHdr)); p.Props["status"] != nil {
		t.Errorf("status shown twice")
	}

	// The HTML shell for a first visit.
	if w := c.get("/admin/login", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `<div id="app"`) || pageOf(t, w).Component != "brume/login" {
		t.Errorf("html login: %d", w.Code)
	}
}

func TestLoginSuccessRedirectsHomeAndRegenerates(t *testing.T) {
	a := newTestAdmin(t, builtInConfig())
	c := newClient(t, a)
	c.get("/admin/login", inertiaHdr)
	before := c.session(a)
	w := c.login("admin", "secret")
	wantRedirect(t, w, http.StatusSeeOther, "/admin")
	after := c.session(a)
	if after.ID() == before.ID() || after.CSRFToken() == before.CSRFToken() {
		t.Errorf("session not regenerated")
	}
	if id, _ := after.Get("brume.user_id"); id != "1" {
		t.Errorf("user id %v", id)
	}
	b := brumeProps(t, pageOf(t, c.get("/admin", inertiaHdr)))
	if u, _ := b["auth"].(map[string]any)["user"].(map[string]any); u["username"] != "admin" {
		t.Errorf("not signed in: %v", b["auth"])
	}

	// A form post (no JavaScript) works too: 302 for a plain POST.
	f := newClient(t, a)
	f.get("/admin/login", nil)
	form := url.Values{"username": {"admin"}, "password": {"secret"}, "remember": {"on"}, "_token": {f.jar["XSRF-TOKEN"].Value}}
	w = f.do("POST", "/admin/login", form.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded", "X-XSRF-TOKEN": ""})
	wantRedirect(t, w, http.StatusFound, "/admin")
}

func TestLoginFailureFlashesError(t *testing.T) {
	a := newTestAdmin(t, builtInConfig())
	c := newClient(t, a)
	errs := c.loginErrors(c.login("admin", "wrong"))
	if !reflect.DeepEqual(errs, map[string]any{"username": "帳號或密碼不正確，請再試一次。"}) {
		t.Errorf("errors %v", errs)
	}
	// Shown once.
	if p := pageOf(t, c.get("/admin/login", inertiaHdr)); len(p.Props["errors"].(map[string]any)) != 0 {
		t.Errorf("errors kept: %v", p.Props["errors"])
	}
	if id, ok := c.session(a).Get("brume.user_id"); ok {
		t.Errorf("signed in after a failure: %v", id)
	}

	// Required fields, reported together; whitespace is empty.
	errs = c.loginErrors(c.login("  ", " "))
	want := map[string]any{"username": "請輸入帳號。", "password": "請輸入密碼。"}
	if !reflect.DeepEqual(errs, want) {
		t.Errorf("required errors %v", errs)
	}
	// In English.
	c.jar["brume_locale"] = &http.Cookie{Name: "brume_locale", Value: "en"}
	errs = c.loginErrors(c.login("admin", "wrong"))
	if errs["username"] != "The username or password is incorrect. Check them and try again." {
		t.Errorf("en errors %v", errs)
	}

	// A JSON client that is not Inertia gets a 422 ErrorResponse.
	j := newClient(t, a)
	j.get("/admin/login", nil)
	w := j.do("POST", "/admin/login", `{"username":"admin","password":"wrong"}`, map[string]string{"Content-Type": "application/json", "Accept": "application/json"})
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("json failure %d %s", w.Code, w.Body)
	}
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	contract.Assert(t, body, "ErrorResponse")
	if body["message"] != "帳號或密碼不正確，請再試一次。" || !reflect.DeepEqual(body["errors"], map[string]any{"username": []any{"帳號或密碼不正確，請再試一次。"}}) {
		t.Errorf("json body %v", body)
	}

	// More than one error: the first, then Laravel's "(and N more error)" summary.
	w = j.do("POST", "/admin/login", `{"username":"","password":""}`, map[string]string{"Content-Type": "application/json", "Accept": "application/json"})
	body = nil
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	contract.Assert(t, body, "ErrorResponse")
	if w.Code != http.StatusUnprocessableEntity || body["message"] != "請輸入帳號。 (and 1 more error)" {
		t.Errorf("two errors: %d %v", w.Code, body)
	}
	if !reflect.DeepEqual(body["errors"], map[string]any{"username": []any{"請輸入帳號。"}, "password": []any{"請輸入密碼。"}}) {
		t.Errorf("two errors fields %v", body["errors"])
	}

	// A body that is not JSON reads as empty fields.
	w = j.do("POST", "/admin/login", `{bad`, map[string]string{"Content-Type": "application/json", "X-Inertia": "true"})
	if errs := j.loginErrors(w); errs["username"] != "請輸入帳號。" {
		t.Errorf("bad json %v", errs)
	}
}

func TestRefusedAccountLooksLikeWrongPassword(t *testing.T) {
	a := newTestAdmin(t, builtInConfig())
	c := newClient(t, a)
	wrong := c.loginErrors(c.login("admin", "wrong"))
	refused := c.loginErrors(c.login("disabled", "secret"))
	if !reflect.DeepEqual(wrong, refused) {
		t.Errorf("refused %v, wrong password %v", refused, wrong)
	}
}

func throttleSeconds(t *testing.T, msg any) string {
	t.Helper()
	m := regexp.MustCompile(`^嘗試次數過多，請在 (\d+) 秒後再試。$`).FindStringSubmatch(msg.(string))
	if m == nil {
		t.Fatalf("not the throttle message: %q", msg)
	}
	return m[1]
}

func TestThrottleAfterFiveFailures(t *testing.T) {
	cfg := builtInConfig()
	cfg.Throttle = auth.NewMemoryThrottle(5, time.Minute)
	a := newTestAdmin(t, cfg)
	c := newClient(t, a)
	failed := "帳號或密碼不正確，請再試一次。"
	// Validation failures do not count.
	for range 6 {
		c.loginErrors(c.login("", "x"))
	}
	for i := 1; i <= 5; i++ {
		if errs := c.loginErrors(c.login("admin", "wrong")); errs["username"] != failed {
			t.Fatalf("attempt %d: %v", i, errs)
		}
	}
	// The 6th is refused before checking, even with the right password; the login is case-insensitive.
	// The window started at the first failure on the real clock: 60 seconds, or 59 on a slow run.
	errs := c.loginErrors(c.login("ADMIN", "secret"))
	if s := throttleSeconds(t, errs["username"]); s != "60" && s != "59" {
		t.Errorf("seconds %s", s)
	}
	if _, ok := c.session(a).Get("brume.user_id"); ok {
		t.Fatal("signed in while throttled")
	}
	// Another ip is not throttled.
	other := newClient(t, a)
	other.ip = "192.0.2.2"
	wantRedirect(t, other.login("admin", "secret"), http.StatusSeeOther, "/admin")

	// Success clears the counter.
	b := newTestAdmin(t, builtInConfig())
	d := newClient(t, b)
	for range 4 {
		d.loginErrors(d.login("admin", "wrong"))
	}
	wantRedirect(t, d.login("admin", "secret"), http.StatusSeeOther, "/admin")
	d = newClient(t, b)
	for range 5 {
		if errs := d.loginErrors(d.login("admin", "wrong")); errs["username"] != failed {
			t.Fatalf("counter not cleared by the success: %v", errs)
		}
	}
}

// recThrottle records keys and is always "too many" after one hit. A non-nil
// tooManyErr, hitErr or clearErr is returned by that method.
type recThrottle struct {
	hits, clears, checks         []string
	tooManyErr, hitErr, clearErr error
}

func (r *recThrottle) TooMany(_ context.Context, key string) (bool, time.Duration, error) {
	r.checks = append(r.checks, key)
	return len(r.hits) > 0, 1500 * time.Millisecond, r.tooManyErr
}
func (r *recThrottle) Hit(_ context.Context, key string) (int, time.Duration, error) {
	r.hits = append(r.hits, key)
	return len(r.hits), time.Second, r.hitErr
}
func (r *recThrottle) Clear(_ context.Context, key string) error {
	r.clears = append(r.clears, key)
	return r.clearErr
}

func TestCustomThrottleKeyAndSeconds(t *testing.T) {
	// The login part is sha256(lower(trimmed login)), so every key has a fixed size.
	sum := sha256.Sum256([]byte("admin"))
	adminHash := hex.EncodeToString(sum[:])
	th := &recThrottle{}
	cfg := builtInConfig()
	cfg.Throttle = th
	a := newTestAdmin(t, cfg)
	c := newClient(t, a)
	wantRedirect(t, c.login("admin", "secret"), http.StatusSeeOther, "/admin")
	c = newClient(t, a)
	c.ip = "2001:db8::1"
	c.loginErrors(c.login(" Admin ", "wrong"))
	if !reflect.DeepEqual(th.clears, []string{"brume-login:" + adminHash + "|192.0.2.1"}) || !reflect.DeepEqual(th.hits, []string{"brume-login:" + adminHash + "|2001:db8::1"}) {
		t.Errorf("clears %v hits %v", th.clears, th.hits)
	}
	// ceil(1.5s) = 2.
	if s := throttleSeconds(t, c.loginErrors(c.login("admin", "secret"))["username"]); s != "2" {
		t.Errorf("seconds %s, want 2", s)
	}
}

func TestIntendedURLOnlyInsidePrefix(t *testing.T) {
	a := newTestAdmin(t, builtInConfig())
	a.Page("/orders", "Orders", func(*http.Request) (PageNode, error) { return Dashboard("O"), nil })

	// The page a guest asked for, with its query.
	c := newClient(t, a)
	wantRedirect(t, c.get("/admin/orders?x=1", nil), http.StatusFound, "/admin/login")
	wantRedirect(t, c.login("admin", "secret"), http.StatusSeeOther, "/admin/orders?x=1")
	if _, ok := c.session(a).Get("brume.intended"); ok {
		t.Error("intended kept after use")
	}

	for stored, want := range map[any]string{
		"/admin":                          "/admin",
		"/admin/orders?x=1&y=%2F":         "/admin/orders?x=1&y=%2F",
		"//evil.com":                      "/admin",
		"//evil.com/admin":                "/admin",
		"/\\evil.com":                     "/admin",
		"/admin\\..\\..\\evil":            "/admin",
		"https://evil.com/admin":          "/admin",
		"http://example.com/admin/orders": "/admin",
		"javascript:alert(1)":             "/admin",
		"/other":                          "/admin",
		"/adminx":                         "/admin",
		"/admin/../x":                     "/admin",
		"/admin/%2e%2e/x":                 "/admin",
		"/admin@evil":                     "/admin",
		"/admin/a%2Fb?q=1":                "/admin/a%2Fb?q=1",
		"/admin/x%2Fy/../../z":            "/admin",
		"/admin/./orders":                 "/admin",
		"/admin/login":                    "/admin",
		"/admin/logout?x=1":               "/admin",
		"/admin/%5Cevil":                  "/admin",
		"admin/orders":                    "/admin",
		"":                                "/admin",
		"/admin/orders\r\nX: y":           "/admin",
		42.0:                              "/admin",
	} {
		c := newClient(t, a)
		c.get("/admin/login", nil)
		sess := c.session(a)
		sess.Put("brume.intended", stored)
		c.setSession(a, sess)
		if w := c.login("admin", "secret"); w.Header().Get("Location") != want {
			t.Errorf("stored %q: Location %q, want %q", stored, w.Header().Get("Location"), want)
		}
	}

	// The logout page is never remembered.
	c = newClient(t, a)
	wantRedirect(t, c.get("/admin/logout", nil), http.StatusFound, "/admin/login")
	if v, ok := c.session(a).Get("brume.intended"); ok {
		t.Errorf("GET logout stored intended %v", v)
	}

	// Only GET pages are remembered.
	c = newClient(t, a)
	c.get("/admin/login", nil)
	wantRedirect(t, c.do("POST", "/admin/orders", "", inertiaHdr), http.StatusSeeOther, "/admin/login")
	if _, ok := c.session(a).Get("brume.intended"); ok {
		t.Error("POST stored an intended url")
	}

	// Mounted at the root, any local path is inside.
	cfg := builtInConfig()
	cfg.Prefix = "/"
	root := newTestAdmin(t, cfg)
	r := newClient(t, root)
	wantRedirect(t, r.get("/reports?y=2", nil), http.StatusFound, "/login")
	body, _ := json.Marshal(map[string]any{"username": "admin", "password": "secret"})
	w := r.do("POST", "/login", string(body), map[string]string{"X-Inertia": "true", "Content-Type": "application/json"})
	wantRedirect(t, w, http.StatusSeeOther, "/reports?y=2")
	for stored, want := range map[string]string{
		"/%5Cevil.com":    "/",
		"/%2F%2Fevil.com": "/",
		"/a%2Fb":          "/a%2Fb",
		"/login":          "/",
		"/logout":         "/",
	} {
		r := newClient(t, root)
		r.get("/login", nil)
		sess := r.session(root)
		sess.Put("brume.intended", stored)
		r.setSession(root, sess)
		w := r.do("POST", "/login", string(body), map[string]string{"X-Inertia": "true", "Content-Type": "application/json"})
		if got := w.Header().Get("Location"); got != want {
			t.Errorf("root, stored %q: Location %q, want %q", stored, got, want)
		}
	}
}

// countingAuth counts Attempt calls.
type countingAuth struct {
	pwAuth
	attempts *int
}

func (c countingAuth) Attempt(ctx context.Context, login, password string) (auth.User, error) {
	*c.attempts++
	return c.pwAuth.Attempt(ctx, login, password)
}

func TestOversizedCredentialsFailWithoutThrottleOrAttempt(t *testing.T) {
	th := &recThrottle{}
	var attempts int
	cfg := builtInConfig()
	cfg.Auth = countingAuth{pwAuth: newPwAuth(), attempts: &attempts}
	cfg.Throttle = th
	a := newTestAdmin(t, cfg)
	c := newClient(t, a)
	failed := "帳號或密碼不正確，請再試一次。"
	for _, tc := range []struct{ login, password string }{
		{strings.Repeat("a", 256), "secret"},
		{strings.Repeat("a", 4<<20), "secret"},
		{"admin", strings.Repeat("p", 1025)},
	} {
		if errs := c.loginErrors(c.login(tc.login, tc.password)); !reflect.DeepEqual(errs, map[string]any{"username": failed}) {
			t.Errorf("len %d/%d: %v", len(tc.login), len(tc.password), errs)
		}
	}
	if attempts != 0 || len(th.hits)+len(th.checks)+len(th.clears) != 0 {
		t.Errorf("attempts %d, throttle hits %v checks %v clears %v", attempts, th.hits, th.checks, th.clears)
	}
	// The limits themselves are allowed.
	c.loginErrors(c.login(strings.Repeat("a", 255), strings.Repeat("p", 1024)))
	if attempts != 1 || len(th.hits) != 1 || len(th.hits[0]) != len("brume-login:")+64+len("|192.0.2.1") {
		t.Errorf("at the limits: attempts %d hits %v", attempts, th.hits)
	}
}

func TestGuestJSONGets401(t *testing.T) {
	jsonHdr := map[string]string{"Accept": "application/json"}
	for name, cfg := range map[string]Config{"built-in": builtInConfig(), "host-owned": testConfig(nil)} {
		a := newTestAdmin(t, cfg)
		for _, target := range []string{"/admin", "/admin/nope"} {
			c := newClient(t, a)
			w := c.get(target, jsonHdr)
			if w.Code != http.StatusUnauthorized || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("%s %s: %d %v", name, target, w.Code, w.Header())
			}
			var body map[string]any
			_ = json.Unmarshal(w.Body.Bytes(), &body)
			contract.Assert(t, body, "ErrorResponse")
			if body["message"] != "登入已逾時，請重新登入。" {
				t.Errorf("%s message %v", name, body["message"])
			}
			if _, ok := c.session(a).Get("brume.intended"); ok {
				t.Errorf("%s: JSON request stored an intended url", name)
			}
		}
		// XHR too.
		if w := do(a, "GET", "/admin", map[string]string{"X-Requested-With": "XMLHttpRequest", "Accept": "*/*"}); w.Code != 401 {
			t.Errorf("%s xhr: %d", name, w.Code)
		}
		// An Inertia visit is redirected, not given a 401.
		if w := do(a, "GET", "/admin", map[string]string{"Accept": "application/json", "X-Inertia": "true"}); w.Code == 401 {
			t.Errorf("%s inertia: 401", name)
		}
	}
}

func TestGuestNeverSeesA404(t *testing.T) {
	a := newTestAdmin(t, builtInConfig())
	for _, target := range []string{"/admin", "/admin/", "/admin/nope", "/admin/a/b?c=d"} {
		wantRedirect(t, do(a, "GET", target, nil), http.StatusFound, "/admin/login")
	}
	// Assets still load for guests (the login page needs them).
	w := do(a, "GET", "/admin/login", nil)
	m := regexp.MustCompile(`src="(/admin/_brume/assets/[^"]+\.js)"`).FindStringSubmatch(w.Body.String())
	if m == nil {
		t.Fatalf("no script tag")
	}
	if w := do(a, "GET", m[1], nil); w.Code != 200 {
		t.Errorf("asset for a guest: %d", w.Code)
	}
}

func TestSignedInUserOnLoginGoesHome(t *testing.T) {
	a := newTestAdmin(t, builtInConfig())
	c := newClient(t, a)
	c.login("admin", "secret")
	wantRedirect(t, c.get("/admin/login", nil), http.StatusFound, "/admin")
	wantRedirect(t, c.login("admin", "secret"), http.StatusSeeOther, "/admin")
}

func TestLogoutInvalidates(t *testing.T) {
	a := newTestAdmin(t, builtInConfig())
	c := newClient(t, a)
	c.login("admin", "secret")
	sess := c.session(a)
	sess.Put("other", "x")
	c.setSession(a, sess)

	// GET does not sign out: it goes home.
	wantRedirect(t, c.get("/admin/logout", nil), http.StatusFound, "/admin")
	if _, ok := c.session(a).Get("brume.user_id"); !ok {
		t.Fatal("GET logout signed out")
	}
	if w := c.do("DELETE", "/admin/logout", "", nil); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD, POST" {
		t.Errorf("DELETE logout: %d %v", w.Code, w.Header())
	}
	// Without the token: 419, still signed in.
	r := httptest.NewRequest("POST", "/admin/logout", nil)
	for _, ck := range c.jar {
		r.AddCookie(ck)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 419 {
		t.Errorf("logout without token: %d", w.Code)
	}

	before := c.session(a)
	wantRedirect(t, c.do("POST", "/admin/logout", "", inertiaHdr), http.StatusSeeOther, "/admin/login")
	after := c.session(a)
	if after.ID() == before.ID() || after.CSRFToken() == before.CSRFToken() {
		t.Error("session id or token not renewed")
	}
	if _, ok := after.Get("brume.user_id"); ok {
		t.Error("still signed in")
	}
	if _, ok := after.Get("other"); ok {
		t.Error("session data kept")
	}
	wantRedirect(t, c.get("/admin", nil), http.StatusFound, "/admin/login")
}

func TestHostOwnedModeRedirectsToLoginURL(t *testing.T) {
	a := newTestAdmin(t, testConfig(nil))
	wantRedirect(t, do(a, "GET", "/admin/orders", nil), http.StatusFound, "/login")
	// No login route: a guest is sent to the host's login.
	wantRedirect(t, do(a, "GET", "/admin/login", nil), http.StatusFound, "/login")
	// An Inertia visit leaves the SPA with a full page load.
	w := do(a, "GET", "/admin", inertiaHdr)
	if w.Code != http.StatusConflict || w.Header().Get("X-Inertia-Location") != "/login" {
		t.Errorf("inertia guest: %d %v", w.Code, w.Header())
	}
	c := newClient(t, a)
	c.get("/admin/x?y=1", nil)
	if _, ok := c.session(a).Get("brume.intended"); ok {
		t.Error("host-owned mode stored brume.intended")
	}

	// Signed in: the login path is an ordinary unknown page; GET logout goes home.
	s := newTestAdmin(t, testConfig(admin))
	if w := do(s, "GET", "/admin/login", nil); w.Code != 404 {
		t.Errorf("/admin/login: %d", w.Code)
	}
	wantRedirect(t, do(s, "GET", "/admin/logout", nil), http.StatusFound, "/admin")
}

func TestHostOwnedLogout(t *testing.T) {
	for _, tc := range []struct{ logoutURL, want string }{{"", "/login"}, {"/signout?next=/", "/signout?next=/"}} {
		cfg := testConfig(admin)
		cfg.LogoutURL = tc.logoutURL
		a := newTestAdmin(t, cfg)

		// The UI always posts to Brume's own logout route.
		b := brumeProps(t, pageOf(t, do(a, "GET", "/admin", inertiaHdr)))
		contract.Assert(t, map[string]any{"brume": b}, "SharedProps")
		if got := b["app"].(map[string]any)["logoutUrl"]; got != "/admin/logout" {
			t.Errorf("logoutUrl %q", got)
		}

		c := newClient(t, a)
		c.get("/admin", nil)
		// CSRF-checked by Brume.
		r := httptest.NewRequest("POST", "/admin/logout", nil)
		for _, ck := range c.jar {
			r.AddCookie(ck)
		}
		r.Header.Set("X-Inertia", "true")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 419 || w.Header().Get("X-Inertia-Location") != "" {
			t.Errorf("logout without token: %d %v", w.Code, w.Header())
		}

		// An Inertia POST leaves the SPA for the host's sign-out with a full GET.
		before := c.session(a)
		before.Put("other", "x")
		c.setSession(a, before)
		w = c.do("POST", "/admin/logout", "", inertiaHdr)
		if w.Code != http.StatusConflict || w.Header().Get("X-Inertia-Location") != tc.want {
			t.Errorf("inertia logout: %d %v", w.Code, w.Header())
		}
		after := c.session(a)
		if after.ID() == before.ID() || after.CSRFToken() == before.CSRFToken() {
			t.Error("session id or token not renewed")
		}
		if _, ok := after.Get("other"); ok {
			t.Error("session data kept")
		}

		// A plain form post is redirected with 303 (the browser follows with a GET).
		f := newClient(t, a)
		f.get("/admin", nil)
		form := url.Values{"_token": {f.jar["XSRF-TOKEN"].Value}}
		w = f.do("POST", "/admin/logout", form.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded", "X-XSRF-TOKEN": ""})
		wantRedirect(t, w, http.StatusSeeOther, tc.want)
	}
}

func TestAuthorizerDeniesPage403(t *testing.T) {
	cfg := builtInConfig()
	cfg.Authorizer = denyKeys{"secret.view": true}
	a := newTestAdmin(t, cfg)
	a.Page("/secret", "Secret", func(*http.Request) (PageNode, error) { return Dashboard("S"), nil }, PermissionKey("secret"))
	c := newClient(t, a)
	wantRedirect(t, c.login("admin", "secret"), http.StatusSeeOther, "/admin")
	w := c.get("/admin/secret", nil)
	if w.Code != 403 {
		t.Fatalf("%d", w.Code)
	}
	pg := envelopePage(t, pageOf(t, w))
	if pg["type"] != "error" || pg["status"] != 403.0 || pg["title"] != "你沒有權限使用這個功能" {
		t.Errorf("403 page %v", pg)
	}
	if w := c.get("/admin/secret", map[string]string{"Accept": "application/json"}); w.Code != 403 {
		t.Errorf("json 403: %d", w.Code)
	}
}

func TestEmailLoginField(t *testing.T) {
	cfg := builtInConfig()
	cfg.LoginField = &LoginField{Type: "email"}
	a := newTestAdmin(t, cfg)
	c := newClient(t, a)
	p := pageOf(t, c.get("/admin/login", inertiaHdr))
	want := map[string]any{"label": "Email", "type": "email", "autocomplete": "email"}
	if !reflect.DeepEqual(p.Props["loginField"], want) {
		t.Errorf("loginField %v", p.Props["loginField"])
	}
	contract.Assert(t, map[string]any{"loginField": p.Props["loginField"]}, "LoginPageProps")

	if errs := c.loginErrors(c.login("", "x")); errs["username"] != "請輸入 Email。" {
		t.Errorf("required %v", errs)
	}
	for _, bad := range []string{"admin", "a@", "Name <a@b.co>", "a b@c.d"} {
		if errs := c.loginErrors(c.login(bad, "secret")); errs["username"] != "請輸入有效的 Email。" {
			t.Errorf("%q: %v", bad, errs)
		}
	}
	wantRedirect(t, c.login("a@b.co", "secret"), http.StatusSeeOther, "/admin")

	// A custom label and autocomplete are sent as given.
	cfg = builtInConfig()
	cfg.LoginField = &LoginField{Label: "員工編號", Type: "text", Autocomplete: "off"}
	b := newTestAdmin(t, cfg)
	p = pageOf(t, do(b, "GET", "/admin/login", inertiaHdr))
	if !reflect.DeepEqual(p.Props["loginField"], map[string]any{"label": "員工編號", "type": "text", "autocomplete": "off"}) {
		t.Errorf("custom loginField %v", p.Props["loginField"])
	}

	cfg.LoginField = &LoginField{Type: "phone"}
	if _, err := New(cfg); err == nil {
		t.Error("LoginField type phone accepted")
	}
	cfg.LoginField = &LoginField{Type: "text"}
	if _, err := New(cfg); err == nil {
		t.Error("text LoginField without a label accepted")
	}
}

// funcAuth is an Authenticator made of two funcs.
type funcAuth struct {
	attempt func(ctx context.Context, login, password string) (auth.User, error)
	find    func(ctx context.Context, id string) (auth.User, error)
}

func (f funcAuth) Attempt(ctx context.Context, login, password string) (auth.User, error) {
	return f.attempt(ctx, login, password)
}
func (f funcAuth) Find(ctx context.Context, id string) (auth.User, error) { return f.find(ctx, id) }

func want500Page(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("got %d %v %s, want 500", w.Code, w.Header(), w.Body)
	}
	if pg := envelopePage(t, pageOf(t, w)); pg["type"] != "error" || pg["status"] != 500.0 {
		t.Errorf("not the 500 page: %v", pg)
	}
}

func want500JSON(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusInternalServerError || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("got %d %v %s, want a 500 ErrorResponse", w.Code, w.Header(), w.Body)
	}
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	contract.Assert(t, body, "ErrorResponse")
}

func TestAttemptErrorIs500WithoutThrottleHit(t *testing.T) {
	var logs strings.Builder
	th := &recThrottle{}
	cfg := builtInConfig()
	cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	cfg.Throttle = th
	cfg.Auth = funcAuth{
		attempt: func(context.Context, string, string) (auth.User, error) { return nil, errors.New("db down") },
		find:    newPwAuth().Find,
	}
	a := newTestAdmin(t, cfg)
	c := newClient(t, a)
	want500Page(t, c.login("admin", "secret"))
	j := newClient(t, a)
	j.get("/admin/login", nil)
	want500JSON(t, j.do("POST", "/admin/login", `{"username":"admin","password":"secret"}`, map[string]string{"Content-Type": "application/json", "Accept": "application/json"}))
	if len(th.hits) != 0 || len(th.clears) != 0 {
		t.Errorf("throttle hits %v clears %v", th.hits, th.clears)
	}
	if !strings.Contains(logs.String(), "level=ERROR") || !strings.Contains(logs.String(), "db down") {
		t.Errorf("not logged at Error: %s", logs.String())
	}
	if _, ok := c.session(a).Get("brume.user_id"); ok {
		t.Error("signed in after a failure")
	}
}

func TestRefusalsCountTowardsTheThrottle(t *testing.T) {
	failed := map[string]any{"username": "帳號或密碼不正確，請再試一次。"}
	for name, attempt := range map[string]func(context.Context, string, string) (auth.User, error){
		"wrapped ErrInvalidCredentials": func(context.Context, string, string) (auth.User, error) { return nil, errAccountDisabled },
		"nil user, nil error":           func(context.Context, string, string) (auth.User, error) { return nil, nil },
		"user without id":               func(context.Context, string, string) (auth.User, error) { return testUser{}, nil },
	} {
		th := &recThrottle{}
		cfg := builtInConfig()
		cfg.Throttle = th
		cfg.Auth = funcAuth{attempt: attempt, find: newPwAuth().Find}
		a := newTestAdmin(t, cfg)
		c := newClient(t, a)
		if errs := c.loginErrors(c.login("admin", "secret")); !reflect.DeepEqual(errs, failed) {
			t.Errorf("%s: %v", name, errs)
		}
		if len(th.hits) != 1 {
			t.Errorf("%s: hits %v", name, th.hits)
		}
	}
}

func TestFindErrors(t *testing.T) {
	var logs strings.Builder
	findErr := errors.New("db down")
	cfg := builtInConfig()
	cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	cfg.Auth = funcAuth{
		attempt: newPwAuth().Attempt,
		find:    func(context.Context, string) (auth.User, error) { return nil, findErr },
	}
	a := newTestAdmin(t, cfg)
	c := newClient(t, a)
	wantRedirect(t, c.login("admin", "secret"), http.StatusSeeOther, "/admin")
	// Any Find error but ErrUserNotFound is a 500, not a guest.
	want500Page(t, c.get("/admin", nil))
	want500Page(t, c.get("/admin", inertiaHdr))
	want500JSON(t, c.get("/admin", map[string]string{"Accept": "application/json"}))
	if !strings.Contains(logs.String(), "level=ERROR") || !strings.Contains(logs.String(), "db down") {
		t.Errorf("not logged at Error: %s", logs.String())
	}
	if _, ok := c.session(a).Get("brume.user_id"); !ok {
		t.Error("the session was dropped by a Find failure")
	}

	// ErrUserNotFound (wrapped) and (nil, nil) are guests.
	for _, err := range []error{fmt.Errorf("deleted: %w", auth.ErrUserNotFound), nil} {
		findErr = err
		wantRedirect(t, c.get("/admin", nil), http.StatusFound, "/admin/login")
	}
}

func TestThrottleErrorsFailClosed(t *testing.T) {
	var logs strings.Builder
	setup := func(th *recThrottle) (*Admin, *int) {
		var attempts int
		cfg := builtInConfig()
		cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		cfg.Auth = countingAuth{pwAuth: newPwAuth(), attempts: &attempts}
		cfg.Throttle = th
		return newTestAdmin(t, cfg), &attempts
	}

	// TooMany fails: the password is not tried.
	a, attempts := setup(&recThrottle{tooManyErr: errors.New("redis down")})
	c := newClient(t, a)
	want500Page(t, c.login("admin", "secret"))
	if *attempts != 0 {
		t.Errorf("Attempt called %d times after a TooMany error", *attempts)
	}
	if _, ok := c.session(a).Get("brume.user_id"); ok {
		t.Error("signed in without the throttle check")
	}

	// Hit fails: 500 instead of the refusal.
	a, _ = setup(&recThrottle{hitErr: errors.New("redis down")})
	c = newClient(t, a)
	want500Page(t, c.login("admin", "wrong"))

	// Clear fails: logged only, the sign-in goes through.
	th := &recThrottle{clearErr: errors.New("clear failed")}
	a, _ = setup(th)
	c = newClient(t, a)
	wantRedirect(t, c.login("admin", "secret"), http.StatusSeeOther, "/admin")
	if _, ok := c.session(a).Get("brume.user_id"); !ok {
		t.Error("not signed in after a Clear error")
	}
	for _, msg := range []string{"redis down", "clear failed"} {
		if !strings.Contains(logs.String(), msg) {
			t.Errorf("%q not logged: %s", msg, logs.String())
		}
	}
}

func TestRememberDuration(t *testing.T) {
	a := newTestAdmin(t, builtInConfig())
	c := newClient(t, a)
	c.login("admin", "secret")
	if c.jar["brume_session"].MaxAge != 30*86400 {
		t.Fatal("persistent cookie lifetime")
	}
	c.do("POST", "/admin/logout", "{}", map[string]string{"Content-Type": "application/json"})
	if c.jar["brume_session"].MaxAge != 7200 {
		t.Fatal("logout retained long lifetime")
	}
}
