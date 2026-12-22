package brume

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/geocode"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/inertia"
	"github.com/brume-ui/brume-go/internal/assets"
	"github.com/brume-ui/brume-go/internal/optrace"
	"github.com/brume-ui/brume-go/internal/session"
	"github.com/brume-ui/brume-go/upload"
)

// Config configures an Admin. Zero values take the documented defaults.
type Config struct {
	DraftStore         DraftStore
	DraftDir           string // private directory outside the web root for Steps drafts
	Frontend           fs.FS  // optional Vite dist root, including .vite/manifest.json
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
	Secret            []byte
	SecureCookies     bool
	RememberLifetime  time.Duration // zero: 30 days, negative: disable extended logins
	SessionCookieName string        // optional, default brume_session

	// Operations observes resource and grid requests after completion.
	Operations OperationSink
	// OperationID optionally supplies a trusted request identifier shared across retries.
	OperationID func(context.Context) string
	// Exactly one of Auth (built-in login) and CurrentUser (the host signs
	// admins in; LoginURL is then required) must be set.
	Auth        auth.Authenticator
	CurrentUser func(*http.Request) (auth.User, bool)
	LoginURL    string
	// LogoutURL is the host's sign-out address (host-owned mode). The UI
	// always signs out with a POST to <prefix>/logout; Brume clears its own
	// session there and then sends the browser to LogoutURL (LoginURL when
	// unset) with a full-page GET, so LogoutURL must sign out on a GET.
	LogoutURL string

	// LoginField changes the login page's first field (built-in mode), e.g.
	// &LoginField{Type: "email"} for email logins. nil keeps the UI's 帳號 field.
	LoginField *LoginField
	// Throttle limits failed logins (built-in mode). Default: in-memory, 5
	// failures per login and IP every 60 seconds. Use a shared one when
	// running several instances.
	Throttle auth.Throttle

	// Storage keeps the files of image and file fields (upload.Local, say). Without it a
	// form with an upload field answers 500 when a file is uploaded or shown.
	Storage upload.Storage
	// PrivateUploads configures shared private storage instead of Storage and UploadTemp.
	PrivateUploads *PrivateUploads
	// UploadTemp is the private directory uploads wait in until their form is saved; default
	// <os.TempDir>/brume-uploads-<hash of Secret>. It is created 0700.
	UploadTemp string
	// UploadTTL is how long an uploaded file waits for its form's save (its token's lifetime);
	// default 24h. Admin.CleanUploads deletes older temp files.
	UploadTTL time.Duration
	// MaxImageDimension is the largest width or height, in pixels, of an image uploaded into a
	// markdown or rich text editor; default 12000.
	MaxImageDimension int

	// RichText cleans the HTML of RichText fields. Without Sanitize, a form with a RichText field
	// answers 500.
	RichText RichTextConfig

	// Map is the defaults of map fields: provider, centre, zoom, Leaflet tiles and the google key.
	// The zero value is leaflet over OpenStreetMap, centred on Taipei at zoom 15 (ruling G4b-R8);
	// the google provider needs Map.Google.Key, or its forms answer 500.
	Map form.MapSettings

	// Geocoder answers the address search of Leaflet map fields (GET <prefix>/_brume/geocode, 30
	// a minute per user). nil, the default, turns the search off: Brume sends no query to a third
	// party unless the host opts in, e.g. with &geocode.Nominatim{UserAgent: "Acme admin
	// (ops@acme.test)"} (ruling G4b-R3).
	Geocoder geocode.Geocoder

	// Captcha draws and checks the images of form captchas (Form.Captcha), served at GET
	// <prefix>/_brume/captcha[/{config}] to signed-in users. nil, the default, answers that
	// route 404 and makes any form holding a captcha answer 500: a forgotten provider never
	// silently drops the check (ruling G4b-R5). Verify must consume the challenge (G4b-R4).
	Captcha CaptchaProvider

	Authorizer auth.Authorizer // default auth.AllowAll
	CSPNonce   func(*http.Request) string
	Logger     *slog.Logger // default slog.Default()
}

// RichTextConfig is how rich text HTML is cleaned (ruling G4b-R1, G4b-R2).
//
// Sanitize is the security boundary: rich text HTML reaches the database and the browser only
// through it, on every save and on every read (stored values, Value readers and defaults alike).
// It must return HTML safe to print raw, such as a bluemonday policy's Sanitize (see the README
// for one close to brume-laravel's whitelist). A sanitiser that panics answers 500.
//
// Limits bound the submitted HTML (bytes) and the sanitised HTML (bytes, depth, elements,
// attribute sizes); the zero value is form.DefaultHTMLLimits, -1 in a limit lifts it.
type RichTextConfig struct {
	Sanitize func(html string) string
	Limits   form.HTMLLimits
}

// Admin serves the admin pages under Config.Prefix. Mount it on both the
// prefix and the prefix with a trailing slash (mux.Handle("/admin", a);
// mux.Handle("/admin/", a)).
type Admin struct {
	profile    *Profile
	files      http.Handler
	cfg        Config
	prefix     string // "" or "/admin" (no trailing slash)
	locales    []string
	authorizer auth.Authorizer
	throttle   auth.Throttle
	logger     *slog.Logger
	store      *session.Store
	frontend   *assets.Bundle
	assets     http.Handler
	uploads    *upload.Uploads
	// uploadThrottle limits uploads to 60 a minute per user and route.
	uploadThrottle auth.Throttle
	// geocodeThrottle limits address searches to 30 a minute per user.
	geocodeThrottle auth.Throttle
	sweepMu         sync.Mutex
	lastSweep       time.Time // the last opportunistic temp-file sweep
	draftsOff       sync.Once // the warning that stepped forms have nowhere to save drafts

	mu         sync.RWMutex
	routes     map[string]*route
	details    map[string]*route
	menu       []MenuItem
	management *Management

	// serveEndpoint answers a grid endpoint; tests replace it to see the dispatch.
	serveEndpoint func(g *grid.Grid, ctx context.Context, env grid.Env, w http.ResponseWriter, r *http.Request, ep grid.Endpoint, param string)
}

// route is a page registered with Page (build), Grid (grid, uri) or Resource (grid, uri, res).
type route struct {
	extensionName string
	enabled       func(context.Context) bool
	layout        func(*http.Request) PageNode
	param         string
	title         string
	permission    string
	build         func(*http.Request) (PageNode, error)
	uri           string
	grid          func(*http.Request, *grid.Grid) error
	res           *resourceRoute
}

// RouteOption configures a page registered with Admin.Page, Admin.Grid or Admin.Resource.
type RouteOption func(*route)

// PermissionKey makes the page need "<key>.view": the user must pass the
// Authorizer to open it, and menu links to it are hidden otherwise. On a grid
// (Admin.Grid) its other abilities are checked as "<key>.<ability>"; a grid
// without a key still asks the Authorizer about them, with an empty key.
func PermissionKey(key string) RouteOption {
	return func(rt *route) { rt.permission = key }
}

const (
	assetsPath               = "/_brume/assets"
	localeCookie             = "brume_locale"
	userGuardKey             = "brume.guard"
	userIDKey                = "brume.user_id"
	maxBodyBytes             = 8 << 20
	defaultUploadTTL         = 24 * time.Hour
	defaultMaxImageDimension = 12000
	uploadMaxPerMinute       = 60
	geocodeMaxPerMinute      = 30
	componentName            = "brume/page"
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
	if f := cfg.LoginField; f != nil {
		switch {
		case f.Type != "" && f.Type != "text" && f.Type != "email":
			return nil, fmt.Errorf("brume: LoginField.Type %q is not text or email", f.Type)
		case f.Type != "email" && f.Label == "":
			return nil, errors.New("brume: LoginField needs a Label unless Type is email")
		}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Operations != nil {
		cfg.Logger = slog.New(operationLogger{cfg.Logger.Handler()})
	}
	switch {
	case cfg.UploadTTL < 0:
		return nil, errors.New("brume: UploadTTL must not be negative")
	case cfg.UploadTTL == 0:
		cfg.UploadTTL = defaultUploadTTL
	}
	switch {
	case cfg.MaxImageDimension < 0:
		return nil, errors.New("brume: MaxImageDimension must not be negative")
	case cfg.MaxImageDimension == 0:
		cfg.MaxImageDimension = defaultMaxImageDimension
	}
	tokens, err := upload.NewTokens(cfg.Secret)
	if err != nil {
		return nil, err
	}

	prefix := cfg.Prefix
	if prefix == "" {
		prefix = "/admin"
	}
	prefix = strings.TrimRight(prefix, "/")
	if prefix != "" && !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	if p := cfg.PrivateUploads; p != nil {
		if err := p.configure(&cfg, prefix); err != nil {
			return nil, err
		}
	}
	if cfg.UploadTemp == "" {
		cfg.UploadTemp = upload.DefaultTempDir(cfg.Secret)
	}
	cookiePath := prefix
	if cookiePath == "" {
		cookiePath = "/"
	}
	if cfg.RememberLifetime == 0 {
		cfg.RememberLifetime = 30 * 24 * time.Hour
	}
	store, err := session.NewStore(cfg.Secret, session.Options{RememberLifetime: cfg.RememberLifetime, CookieName: cfg.SessionCookieName, Path: cookiePath, Secure: cfg.SecureCookies, Logger: cfg.Logger})
	if err != nil {
		return nil, err
	}
	frontend, err := assets.Open(cfg.Frontend)
	if err != nil {
		return nil, err
	}
	a := &Admin{
		frontend:   frontend,
		cfg:        cfg,
		prefix:     prefix,
		locales:    slices.Clone(cfg.Locales),
		authorizer: cfg.Authorizer,
		logger:     cfg.Logger,
		store:      store,
		assets:     http.StripPrefix(prefix+assetsPath, frontend),
		routes:     map[string]*route{},
		details:    map[string]*route{},
		menu:       []MenuItem{{Title: "menu.dashboard", Icon: "layout-dashboard", URL: "/"}},

		serveEndpoint: (*grid.Grid).ServeEndpoint,

		uploads: &upload.Uploads{
			Verify: cfg.PrivateUploads != nil, Storage: cfg.Storage, Temp: upload.Temp{Dir: cfg.UploadTemp}, Tokens: tokens,
			TTL: cfg.UploadTTL, Logger: cfg.Logger,
		},
		uploadThrottle:  auth.NewMemoryThrottle(uploadMaxPerMinute, time.Minute),
		geocodeThrottle: auth.NewMemoryThrottle(geocodeMaxPerMinute, time.Minute),
	}
	if a.authorizer == nil {
		a.authorizer = auth.AllowAll
	}
	if a.throttle = cfg.Throttle; a.throttle == nil {
		a.throttle = auth.NewMemoryThrottle(loginMaxAttempts, loginDecay)
	}
	if cfg.PrivateUploads != nil {
		a.files = a.privateHandler()
	}
	a.routes["/"] = &route{build: a.defaultHome}
	return a, nil
}

func ptr[T any](v T) *T { return &v }

// Page registers a page at uri (relative to the prefix; exact match, no
// parameters). build returns the page to render for each GET: an error
// wrapping ErrNotFound answers the 404 page, ErrForbidden the 403 page, and
// any other error is logged and answered with the 500 page. title names the
// page in the breadcrumbs when the menu has no item for uri (it may be an
// i18n key, like menu titles).
func (a *Admin) Page(uri, title string, build func(r *http.Request) (PageNode, error), opts ...RouteOption) {
	if build == nil {
		panic("brume: Page " + uri + " has a nil build func")
	}
	rt := &route{title: title, build: build}
	for _, o := range opts {
		o(rt)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.protectExtension(normalizeURI(uri))
	a.routes[normalizeURI(uri)] = rt
}

// Home replaces the home page (the default is a welcome dashboard).
func (a *Admin) Home(build func(r *http.Request) (PageNode, error)) {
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
	// degraded is set while rendering the 500 page after a panic: no host
	// callback (Authorizer, CSPNonce, user methods) is called again.
	degraded bool
	// rawBody is the request body before the global size limit: the upload endpoint applies
	// its own limit to it instead (ruling G3-R9).
	rawBody io.ReadCloser
}

type stateKey struct{}

// state returns the request's state, resolving it (with an unsaved session)
// when r did not come through ServeHTTP.
func (a *Admin) state(r *http.Request) *reqState {
	if st, ok := r.Context().Value(stateKey{}).(*reqState); ok {
		return st
	}
	sess := a.store.Load(r)
	u, err := a.resolveUser(r, sess)
	if err != nil {
		a.logger.Error("brume: find user", "err", err, "path", r.URL.Path)
	}
	return &reqState{sess: sess, user: u, locale: a.resolveLocale(r)}
}

func sessionFrom(r *http.Request) *session.Session {
	if st, ok := r.Context().Value(stateKey{}).(*reqState); ok {
		return st.sess
	}
	return nil
}

// resolveUser finds the signed-in user: the host's CurrentUser, or the
// session's brume.user_id through Auth.Find. A guest is a nil user. Find's
// ErrUserNotFound (or a nil user) is a guest; any other Find error is returned.
func (a *Admin) resolveUser(r *http.Request, sess *session.Session) (auth.User, error) {
	if a.cfg.CurrentUser != nil {
		if u, ok := a.cfg.CurrentUser(r); ok && auth.Guard(u) != "" {
			return u, nil
		}
		return nil, nil
	}
	v, _ := sess.Get(userIDKey)
	id, ok := v.(string)
	if !ok || id == "" {
		return nil, nil
	}
	u, err := a.cfg.Auth.Find(r.Context(), id)
	switch {
	case errors.Is(err, auth.ErrUserNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	guard, exists := sess.Get(userGuardKey)
	if !exists {
		guard = auth.DefaultGuard
	}
	if u == nil || u.ID() != id || auth.Guard(u) == "" || guard != auth.Guard(u) {
		return nil, nil
	}
	return u, nil
}

// ServeHTTP serves the home page, registered pages and grids (with their
// <uri>/_brume endpoints) and the frontend assets under the prefix; any other
// path under the prefix is the 404 page.
func (a *Admin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rest, ok := a.within(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if a.profile != nil {
		if existing, ok := ProfileFrom(r.Context()); ok && existing != a.profile {
			http.Error(w, "profile mismatch", http.StatusForbidden)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), profileContextKey{}, a.profile))
	}
	if a.files != nil && strings.HasPrefix(rest, privateFiles) {
		a.files.ServeHTTP(w, r)
		return
	}
	if strings.HasPrefix(rest, assetsPath+"/") {
		a.assets.ServeHTTP(w, r)
		return
	}
	// Every page and JSON answer is per-user: never reuse it unchecked, never
	// store it in a shared cache. (Hashed assets above keep their long cache.)
	// This is only the default: a handler may replace it before writing, as the
	// grid's Excel export does with "no-store, private" (TestExportCacheControl).
	w.Header().Set("Cache-Control", "no-cache, private")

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
	if a.cfg.Operations != nil {
		trace := a.operationTrace(r)
		if trace != nil {
			r = r.WithContext(optrace.With(r.Context(), trace))
			defer func() { a.reportOperation(r, sw, trace) }()
		}
	}
	defer a.recoverPanic(sw, r)

	u, err := a.resolveUser(r, sess)
	if err != nil {
		a.logger.Error("brume: find user", "err", err, "path", r.URL.Path)
		a.serverError(sw, r)
		return
	}
	if st.user = u; u != nil {
		r = r.WithContext(auth.WithUser(r.Context(), u))
		if t := optrace.From(r.Context()); t != nil {
			t.Actor = auth.Subject(u)
		}
	}
	a.route(sw, r, rest)
}

func (a *Admin) route(w *sessionWriter, r *http.Request, rest string) {
	st := a.state(r)
	if inertia.VersionMismatch(r, a.frontend.Version()) {
		// The client reloads the page: keep the flash for that request.
		st.sess.Reflash()
		inertia.Location(w, r, r.URL.RequestURI())
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		st.rawBody = r.Body
		r.Body = http.MaxBytesReader(w.ResponseWriter, r.Body, maxBodyBytes)
		if !a.store.VerifyCSRF(r, st.sess) {
			a.expired(w, r)
			return
		}
	}

	rest = normalizeURI(rest)
	esc, _ := a.within(r.URL.EscapedPath())
	if hasFormHeader(r) || a.isResourcePath(esc) {
		// A Resource's answers, its 401 and 403 included, differ for the dialog's X-Brume-Form.
		varyOnForm(w)
	}
	if a.authenticate(w, r, rest) {
		return
	}
	if rest == geocodePath && a.cfg.Geocoder != nil {
		a.serveGeocode(w, r)
		return
	}
	if isCaptchaPath(rest) {
		a.serveCaptcha(w, r, rest)
		return
	}
	if token, ok := strings.CutPrefix(rest, previewPath); ok {
		a.servePreview(w, r, token)
		return
	}
	a.mu.RLock()
	rt := a.pageAt(rest)
	a.mu.RUnlock()
	if rt == nil || rt.param != "" {
		if a.serveGridEndpoint(w, r) || a.serveResourcePath(w, r, esc) {
			return
		}
		if rt == nil || strings.Contains(strings.ToLower(esc), "%2f") {
			a.fail(w, r, a.NotFoundPage(r))
			return
		}
		r.SetPathValue(rt.param, rest[strings.LastIndexByte(rest, '/')+1:])
	}
	if rt.res != nil {
		a.serveResourceList(w, r, rt)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSONError(w, http.StatusMethodNotAllowed, http.StatusText(http.StatusMethodNotAllowed))
		return
	}
	if rt.enabled != nil && !rt.enabled(r.Context()) {
		a.fail(w, r, a.NotFoundPage(r))
		return
	}
	if rt.permission != "" && (st.user == nil || !a.authorizer.Can(r.Context(), st.user, rt.permission, "view")) {
		a.fail(w, r, a.ForbiddenPage(r))
		return
	}
	if rt.grid != nil {
		a.serveGridPage(w, r, rt)
		return
	}
	w.Header().Add("Vary", "X-Brume-Fragment")
	node, err := rt.build(r)
	switch {
	case errors.Is(err, ErrNotFound):
		a.fail(w, r, a.NotFoundPage(r))
	case errors.Is(err, ErrForbidden):
		a.fail(w, r, a.ForbiddenPage(r))
	case err != nil:
		a.logger.Error("brume: build page", "err", err, "path", r.URL.Path)
		a.serverError(w, r)
	case node == nil:
		a.logger.Error("brume: build page returned no page", "path", r.URL.Path)
		a.serverError(w, r)
	case node["fragment"] != nil && r.Header.Get("X-Brume-Fragment") == "1":
		renderFragment(w, node["fragment"].(Fragment))
	case node["type"] == "page" || r.Header.Get("X-Brume-Metric") != "":
		a.renderCustom(w, r, node)
	default:
		a.render(w, r, node, http.StatusOK)
	}
}

// render answers node as the brume/page Inertia component with the shared
// props. The envelope is encoded once, here, and handed to inertia.Render as
// raw JSON. A page that cannot be JSON-encoded is logged and replaced by the
// 500 page.
func (a *Admin) render(w http.ResponseWriter, r *http.Request, node PageNode, status int) {
	envelope, err := json.Marshal(map[string]any{"schemaVersion": SchemaVersion, "page": node})
	if err != nil {
		a.logger.Error("brume: encode page", "err", err, "path", r.URL.Path)
		status = http.StatusInternalServerError
		if envelope, err = json.Marshal(map[string]any{"schemaVersion": SchemaVersion, "page": a.ServerErrorPage(r)}); err != nil {
			panic(err) // the 500 page is strings and an int: unreachable
		}
	}
	a.renderComponent(w, r, componentName, map[string]any{"envelope": json.RawMessage(envelope)}, status)
}

// renderComponent answers an Inertia component with props plus the shared
// "brume" and "errors" props.
func (a *Admin) renderComponent(w http.ResponseWriter, r *http.Request, component string, props map[string]any, status int) {
	st := a.state(r)
	props["brume"] = func() any { return a.sharedProps(r, st) }
	props["errors"] = inertia.Always{Value: validationErrors(st.sess)}
	var nonce string
	if a.cfg.CSPNonce != nil && !st.degraded {
		nonce = a.cfg.CSPNonce(r)
	}
	tags, err := a.frontend.Tags(a.prefix+assetsPath, nonce)
	if err != nil {
		a.logger.Error("brume: asset tags", "err", err)
	}
	inertia.Render(w, r,
		inertia.Page{Component: component, Props: props, URL: r.URL.RequestURI(), Version: a.frontend.Version()},
		inertia.Shell{Lang: toFrontend(st.locale), Accent: a.cfg.Accent, Title: a.cfg.AppName, AssetTags: tags, Nonce: nonce},
		status)
}

// RequireUser guards a read-only JSON endpoint with the same session as the UI.
// The host checks resource permissions. This handler never refreshes the cookie.
func (a *Admin) RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		u, err := a.resolveUser(r, a.store.Load(r))
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if u == nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), u)))
	})
}
