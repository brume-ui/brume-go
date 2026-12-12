package brume

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"

	"github.com/brume-ui/brume-go/assets"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/inertia"
	"github.com/brume-ui/brume-go/session"
)

// Config configures an Admin. Zero values take the documented defaults.
type Config struct {
	Prefix             string // default "/admin"; "/" mounts at the root
	AppName            string // default "Brume"
	LogoURL            string
	Accent             string   // "#rrggbb", default "#0e7490"
	MenuPosition       string   // "side" | "top", default "side"
	SidebarCollapsible *bool    // default true
	Breadcrumbs        *bool    // default true
	Locale             string   // default "zh_TW"
	Locales            []string // default zh_TW, en, zh_CN

	// Secret keys the session cookie; at least 32 bytes.
	Secret        []byte
	SecureCookies bool

	// Exactly one of Auth (built-in login) and CurrentUser (the host signs
	// admins in; LoginURL is then required) must be set.
	Auth        auth.Authenticator
	CurrentUser func(*http.Request) (auth.User, bool)
	LoginURL    string

	Authorizer auth.Authorizer // default auth.AllowAll
	CSPNonce   func(*http.Request) string
	Logger     *slog.Logger // default slog.Default()
}

// Admin serves the admin pages under Config.Prefix. Mount it on both the
// prefix and the prefix with a trailing slash (mux.Handle("/admin", a);
// mux.Handle("/admin/", a)).
type Admin struct {
	cfg        Config
	prefix     string // "" or "/admin" (no trailing slash)
	locales    []string
	authorizer auth.Authorizer
	logger     *slog.Logger
	store      *session.Store
	assets     http.Handler

	mu     sync.RWMutex
	routes map[string]*route
	menu   []MenuItem
}

type route struct {
	title      string
	permission string
	build      func(*http.Request) PageNode
}

// RouteOption configures a page registered with Admin.Page.
type RouteOption func(*route)

// PermissionKey makes the page need "<key>.view": the user must pass the
// Authorizer to open it, and menu links to it are hidden otherwise.
func PermissionKey(key string) RouteOption {
	return func(rt *route) { rt.permission = key }
}

const (
	assetsPath    = "/_brume/assets"
	localeCookie  = "brume_locale"
	userIDKey     = "brume.user_id"
	maxBodyBytes  = 8 << 20
	componentName = "brume/page"
)

var accentRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// New validates cfg and returns an Admin.
func New(cfg Config) (*Admin, error) {
	if len(cfg.Secret) < 32 {
		return nil, errors.New("brume: Secret must be at least 32 bytes")
	}
	switch {
	case cfg.Auth != nil && cfg.CurrentUser != nil:
		return nil, errors.New("brume: set Auth or CurrentUser, not both")
	case cfg.Auth == nil && cfg.CurrentUser == nil:
		return nil, errors.New("brume: set Auth (built-in login) or CurrentUser (host login)")
	case cfg.CurrentUser != nil && cfg.LoginURL == "":
		return nil, errors.New("brume: CurrentUser needs LoginURL")
	}
	if cfg.AppName == "" {
		cfg.AppName = "Brume"
	}
	if cfg.Accent == "" {
		cfg.Accent = "#0e7490"
	}
	if !accentRe.MatchString(cfg.Accent) {
		return nil, fmt.Errorf("brume: Accent %q is not #rrggbb", cfg.Accent)
	}
	if cfg.MenuPosition == "" {
		cfg.MenuPosition = "side"
	}
	if cfg.MenuPosition != "side" && cfg.MenuPosition != "top" {
		return nil, fmt.Errorf("brume: MenuPosition %q is not side or top", cfg.MenuPosition)
	}
	if cfg.SidebarCollapsible == nil {
		cfg.SidebarCollapsible = ptr(true)
	}
	if cfg.Breadcrumbs == nil {
		cfg.Breadcrumbs = ptr(true)
	}
	if cfg.Locale == "" {
		cfg.Locale = i18n.Default
	}
	if len(cfg.Locales) == 0 {
		cfg.Locales = []string{"zh_TW", "en", "zh_CN"}
	}
	for _, l := range cfg.Locales {
		if !i18n.Supported(l) {
			return nil, fmt.Errorf("brume: unsupported locale %q", l)
		}
	}
	if !slices.Contains(cfg.Locales, cfg.Locale) {
		return nil, fmt.Errorf("brume: Locale %q is not in Locales", cfg.Locale)
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	prefix := cfg.Prefix
	if prefix == "" {
		prefix = "/admin"
	}
	prefix = strings.TrimRight(prefix, "/")
	if prefix != "" && !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	cookiePath := prefix
	if cookiePath == "" {
		cookiePath = "/"
	}
	store, err := session.NewStore(cfg.Secret, session.Options{Path: cookiePath, Secure: cfg.SecureCookies, Logger: cfg.Logger})
	if err != nil {
		return nil, err
	}
	a := &Admin{
		cfg:        cfg,
		prefix:     prefix,
		locales:    slices.Clone(cfg.Locales),
		authorizer: cfg.Authorizer,
		logger:     cfg.Logger,
		store:      store,
		assets:     http.StripPrefix(prefix+assetsPath, assets.Handler()),
		routes:     map[string]*route{},
		menu:       []MenuItem{{Title: "menu.dashboard", Icon: "layout-dashboard", URL: "/"}},
	}
	if a.authorizer == nil {
		a.authorizer = auth.AllowAll
	}
	a.routes["/"] = &route{build: a.defaultHome}
	return a, nil
}

func ptr[T any](v T) *T { return &v }

// Page registers a page at uri (relative to the prefix; exact match, no
// parameters). build returns the page to render for each GET.
func (a *Admin) Page(uri, title string, build func(r *http.Request) PageNode, opts ...RouteOption) {
	if build == nil {
		panic("brume: Page " + uri + " has a nil build func")
	}
	rt := &route{title: title, build: build}
	for _, o := range opts {
		o(rt)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.routes[normalizeURI(uri)] = rt
}

// Home replaces the home page (the default is a welcome dashboard).
func (a *Admin) Home(build func(r *http.Request) PageNode) {
	a.Page("/", "", build)
}

func normalizeURI(uri string) string {
	return "/" + strings.Trim(uri, "/")
}

func (a *Admin) homeURL() string {
	if a.prefix == "" {
		return "/"
	}
	return a.prefix
}

// url prefixes a path relative to the admin ("/" is the home page).
func (a *Admin) url(p string) string {
	p = normalizeURI(p)
	if p == "/" {
		return a.homeURL()
	}
	return a.prefix + p
}

// within returns the part of path after the prefix ("" or "/..."), or false
// when path is outside the prefix (/adminx is not /admin).
func (a *Admin) within(path string) (string, bool) {
	switch {
	case a.prefix == "":
		return path, true
	case path == a.prefix:
		return "", true
	case strings.HasPrefix(path, a.prefix+"/"):
		return path[len(a.prefix):], true
	}
	return "", false
}

// locale resolves the brume_locale cookie (frontend form, e.g. zh-TW) to an
// enabled locale, falling back to Config.Locale.
func (a *Admin) locale(r *http.Request) string {
	if st, ok := r.Context().Value(stateKey{}).(*reqState); ok {
		return st.locale
	}
	return a.resolveLocale(r)
}

func (a *Admin) resolveLocale(r *http.Request) string {
	if c, err := r.Cookie(localeCookie); err == nil {
		if l := strings.ReplaceAll(c.Value, "-", "_"); slices.Contains(a.locales, l) {
			return l
		}
	}
	return a.cfg.Locale
}

// reqState is what Brume resolved for the current request.
type reqState struct {
	sess   *session.Session
	user   auth.User
	locale string
}

type stateKey struct{}

// state returns the request's state, resolving it (with an unsaved session)
// when r did not come through ServeHTTP.
func (a *Admin) state(r *http.Request) *reqState {
	if st, ok := r.Context().Value(stateKey{}).(*reqState); ok {
		return st
	}
	sess := a.store.Load(r)
	return &reqState{sess: sess, user: a.resolveUser(r, sess), locale: a.resolveLocale(r)}
}

func sessionFrom(r *http.Request) *session.Session {
	if st, ok := r.Context().Value(stateKey{}).(*reqState); ok {
		return st.sess
	}
	return nil
}

// resolveUser finds the signed-in user: the host's CurrentUser, or the
// session's brume.user_id through Auth.Find. Anything else is a guest (nil).
func (a *Admin) resolveUser(r *http.Request, sess *session.Session) auth.User {
	if a.cfg.CurrentUser != nil {
		if u, ok := a.cfg.CurrentUser(r); ok && u != nil {
			return u
		}
		return nil
	}
	v, _ := sess.Get(userIDKey)
	id, ok := v.(string)
	if !ok || id == "" {
		return nil
	}
	u, err := a.cfg.Auth.Find(r.Context(), id)
	if err != nil || u == nil {
		return nil
	}
	return u
}

// ServeHTTP serves the home page, registered pages and the frontend assets
// under the prefix; any other path under the prefix is the 404 page.
func (a *Admin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rest, ok := a.within(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(rest, assetsPath+"/") {
		a.assets.ServeHTTP(w, r)
		return
	}

	sess := a.store.Load(r)
	sw := &sessionWriter{ResponseWriter: w, save: func() {
		if err := a.store.Save(w, r, sess); err != nil {
			a.logger.Error("brume: save session", "err", err, "path", r.URL.Path)
		}
	}}
	defer sw.commit()

	st := &reqState{sess: sess, locale: a.resolveLocale(r)}
	ctx := context.WithValue(r.Context(), stateKey{}, st)
	r = r.WithContext(ctx)
	defer a.recoverPanic(sw, r)

	if st.user = a.resolveUser(r, sess); st.user != nil {
		r = r.WithContext(auth.WithUser(r.Context(), st.user))
	}
	a.route(sw, r, rest)
}

func (a *Admin) route(w *sessionWriter, r *http.Request, rest string) {
	if inertia.VersionMismatch(r, assets.Version()) {
		inertia.Location(w, r, r.URL.RequestURI())
		return
	}
	st := a.state(r)
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		r.Body = http.MaxBytesReader(w.ResponseWriter, r.Body, maxBodyBytes)
		if !a.store.VerifyCSRF(r, st.sess) {
			a.expired(w, r)
			return
		}
	}

	if rest == "" {
		rest = "/"
	}
	a.mu.RLock()
	rt := a.routes[rest]
	a.mu.RUnlock()
	if rt == nil {
		a.fail(w, r, a.NotFoundPage(r))
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSONError(w, http.StatusMethodNotAllowed, http.StatusText(http.StatusMethodNotAllowed))
		return
	}
	if rt.permission != "" && (st.user == nil || !a.authorizer.Can(r.Context(), st.user, rt.permission, "view")) {
		a.fail(w, r, a.ForbiddenPage(r))
		return
	}
	a.Render(w, r, rt.build(r), http.StatusOK)
}

// fail answers an error page: the page inside the shell (or as an Inertia
// visit), or an ErrorResponse whose message is the page title for a JSON
// request that is not an Inertia visit.
func (a *Admin) fail(w http.ResponseWriter, r *http.Request, page PageNode) {
	status := page["status"].(int)
	if wantsJSON(r) && !isInertia(r) {
		writeJSONError(w, status, page["title"].(string))
		return
	}
	a.Render(w, r, page, status)
}

// expired answers a failed CSRF check with 419.
func (a *Admin) expired(w http.ResponseWriter, r *http.Request) {
	loc := a.locale(r)
	msg := i18n.T(loc, "error.expired", nil)
	if wantsJSON(r) || isInertia(r) {
		writeJSONError(w, 419, msg)
		return
	}
	a.Render(w, r, ErrorPage(419, msg, "", i18n.T(loc, "error.not_found.action", nil), a.homeURL()), 419)
}

func (a *Admin) recoverPanic(w *sessionWriter, r *http.Request) {
	rec := recover()
	if rec == nil {
		return
	}
	if rec == http.ErrAbortHandler {
		panic(rec)
	}
	a.logger.Error("brume: panic serving request", "panic", fmt.Sprint(rec), "path", r.URL.Path, "stack", string(debug.Stack()))
	if w.wroteHeader {
		return
	}
	a.fail(w, r, a.ServerErrorPage(r))
}

// Render answers node as the brume/page Inertia component with the shared
// props. A page that cannot be JSON-encoded is logged and replaced by the 500 page.
func (a *Admin) Render(w http.ResponseWriter, r *http.Request, node PageNode, status int) {
	st := a.state(r)
	envelope := map[string]any{"schemaVersion": SchemaVersion, "page": node}
	if _, err := json.Marshal(envelope); err != nil {
		a.logger.Error("brume: encode page", "err", err, "path", r.URL.Path)
		envelope["page"] = a.ServerErrorPage(r)
		status = http.StatusInternalServerError
	}
	props := map[string]any{
		"envelope": envelope,
		"brume":    func() any { return a.sharedProps(r, st) },
		"errors":   validationErrors(st.sess),
	}
	var nonce string
	if a.cfg.CSPNonce != nil {
		nonce = a.cfg.CSPNonce(r)
	}
	tags, err := assets.Tags(a.prefix+assetsPath, nonce)
	if err != nil {
		a.logger.Error("brume: asset tags", "err", err)
	}
	inertia.Render(w, r,
		inertia.Page{Component: componentName, Props: props, URL: r.URL.RequestURI(), Version: assets.Version()},
		inertia.Shell{Lang: toFrontend(st.locale), Accent: a.cfg.Accent, Title: a.cfg.AppName, AssetTags: tags, Nonce: nonce},
		status)
}

func isInertia(r *http.Request) bool { return r.Header.Get("X-Inertia") != "" }

// wantsJSON mirrors Laravel's expectsJson: an XHR accepting anything, or an
// Accept header whose first type is JSON.
func wantsJSON(r *http.Request) bool {
	accept := r.Header.Get("Accept")
	first, _, _ := strings.Cut(accept, ",")
	mt, _, _ := mime.ParseMediaType(strings.TrimSpace(first))
	if strings.Contains(mt, "/json") || strings.Contains(mt, "+json") {
		return true
	}
	xhr := r.Header.Get("X-Requested-With") == "XMLHttpRequest"
	return xhr && (accept == "" || strings.Contains(accept, "*/*"))
}

// writeJSONError writes the protocol's ErrorResponse, {message}.
func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
}

// sessionWriter saves the session exactly once, just before the first
// WriteHeader or Write (cookies set after the header are lost), or at the end
// of the request when nothing was written.
type sessionWriter struct {
	http.ResponseWriter
	save        func()
	saved       bool
	wroteHeader bool
}

func (w *sessionWriter) commit() {
	if !w.saved {
		w.saved = true
		w.save()
	}
}

func (w *sessionWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.commit()
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *sessionWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (w *sessionWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *sessionWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
