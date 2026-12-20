package brume

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/inertia"
)

// LoginField changes how the built-in login page shows its first field. The
// UI still posts the value as "username".
type LoginField struct {
	Label        string // default "Email" (auth.email_label) for Type "email"; required for "text"
	Type         string // "text" (default) or "email"; "email" also validates the address
	Autocomplete string // default "email" or "username"
}

const (
	intendedKey      = "brume.intended"
	loginComponent   = "brume/login"
	throttleNS       = "brume-login:" // never shares a counter with the host's own limiter
	loginMaxAttempts = 5
	loginDecay       = 60 * time.Second
	maxLoginBytes    = 255
	maxPasswordBytes = 1024
)

func (a *Admin) builtInLogin() bool { return a.cfg.Auth != nil }

// loginURL is where guests are sent: <prefix>/login, or the host's LoginURL.
func (a *Admin) loginURL() string {
	if a.builtInLogin() {
		return a.url("/login")
	}
	return a.cfg.LoginURL
}

// logoutURL is shared as app.logoutUrl: <prefix>/logout in both modes. The UI
// signs out with an Inertia POST there; in host-owned mode Brume then sends
// the browser on to the host's LogoutURL (or LoginURL).
func (a *Admin) logoutURL() string { return a.url("/logout") }

// authenticate serves the login (built-in mode) and logout routes and keeps
// guests out of everything else. It reports whether it answered the request.
func (a *Admin) authenticate(w http.ResponseWriter, r *http.Request, rest string) bool {
	switch {
	case rest == "/login" && a.builtInLogin():
		a.serveLogin(w, r)
		return true
	case rest == "/logout" && r.Method == http.MethodPost:
		a.logout(w, r)
		return true
	}
	if a.state(r).user == nil {
		a.unauthenticated(w, r, rest)
		return true
	}
	if rest == "/logout" {
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			// Signing out takes a POST; a GET (an old link, a reload) just goes home.
			inertia.Redirect(w, r, a.homeURL())
		default:
			w.Header().Set("Allow", "GET, HEAD, POST")
			writeJSONError(w, http.StatusMethodNotAllowed, http.StatusText(http.StatusMethodNotAllowed))
		}
		return true
	}
	return false
}

// unauthenticated answers a guest: a JSON (non-Inertia) request gets a 401
// ErrorResponse; a page is redirected to the login, remembering a GET so the
// login can return to it (built-in mode only).
func (a *Admin) unauthenticated(w http.ResponseWriter, r *http.Request, rest string) {
	if wantsJSON(r) && !isInertia(r) {
		writeJSONError(w, http.StatusUnauthorized, i18n.T(a.locale(r), "auth.unauthenticated", nil))
		return
	}
	if !a.builtInLogin() {
		if isInertia(r) {
			// The host's login is not an Inertia page: leave the SPA with a full load.
			inertia.Location(w, r, a.cfg.LoginURL)
			return
		}
		inertia.Redirect(w, r, a.cfg.LoginURL)
		return
	}
	if r.Method == http.MethodGet && a.rememberable(rest) {
		a.state(r).sess.Put(intendedKey, r.URL.RequestURI())
	}
	inertia.Redirect(w, r, a.loginURL())
}

func (a *Admin) serveLogin(w http.ResponseWriter, r *http.Request) {
	if a.state(r).user != nil {
		inertia.Redirect(w, r, a.homeURL())
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		a.renderLogin(w, r)
	case http.MethodPost:
		a.attemptLogin(w, r)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeJSONError(w, http.StatusMethodNotAllowed, http.StatusText(http.StatusMethodNotAllowed))
	}
}

// renderLogin answers the brume/login component, LoginPageProps {status?, loginField?}.
func (a *Admin) renderLogin(w http.ResponseWriter, r *http.Request) {
	st := a.state(r)
	props := map[string]any{}
	if v, _ := st.sess.Flashed("status"); v != nil {
		if s, ok := v.(string); ok && s != "" {
			props["status"] = s
		}
	}
	if f := a.cfg.LoginField; f != nil {
		label, autocomplete := f.Label, f.Autocomplete
		typ := f.Type
		if typ == "" {
			typ = "text"
		}
		if label == "" {
			label = i18n.T(st.locale, "auth.email_label", nil)
		}
		if autocomplete == "" {
			autocomplete = "username"
			if typ == "email" {
				autocomplete = "email"
			}
		}
		props["loginField"] = map[string]any{"label": label, "type": typ, "autocomplete": autocomplete}
	}
	a.renderComponent(w, r, loginComponent, props, http.StatusOK)
}

// attemptLogin follows brume-laravel's AuthController::login: validate,
// refuse while throttled, try the credentials (any refusal reads as a wrong
// password and counts as a failure), then regenerate the session and go to
// the intended page.
func (a *Admin) attemptLogin(w http.ResponseWriter, r *http.Request) {
	st := a.state(r)
	loc := st.locale
	login, password, remember := loginInput(r)
	login = strings.TrimSpace(login)

	email := a.cfg.LoginField != nil && a.cfg.LoginField.Type == "email"
	errs := map[string]string{}
	switch {
	case login == "" && email:
		errs["username"] = i18n.T(loc, "auth.email_required", nil)
	case login == "":
		errs["username"] = i18n.T(loc, "auth.username_required", nil)
	case email && len(login) <= maxLoginBytes && !validEmail(login):
		errs["username"] = i18n.T(loc, "auth.email_invalid", nil)
	}
	if strings.TrimSpace(password) == "" {
		errs["password"] = i18n.T(loc, "auth.password_required", nil)
	}
	if len(errs) > 0 {
		a.loginFailed(w, r, errs)
		return
	}
	// Oversized credentials fail like a wrong password, before the throttle
	// (no entry is created) and before Attempt.
	if len(login) > maxLoginBytes || len(password) > maxPasswordBytes {
		a.loginFailed(w, r, map[string]string{"username": i18n.T(loc, "auth.failed", nil)})
		return
	}

	ctx := r.Context()
	key := throttleKey(login, clientIP(r))
	if a.profile != nil {
		key = a.profile.CacheKey(key)
	}
	too, retry, err := a.throttle.TooMany(ctx, key)
	if err != nil {
		// Fail closed: without the throttle's answer the password is not tried.
		a.logger.Error("brume: login throttle check", "err", err)
		a.serverError(w, r)
		return
	}
	if too {
		secs := max(int(math.Ceil(retry.Seconds())), 1)
		a.loginFailed(w, r, map[string]string{"username": i18n.T(loc, "auth.throttle", map[string]string{"seconds": strconv.Itoa(secs)})})
		return
	}

	u, err := a.cfg.Auth.Attempt(ctx, login, password)
	refused := errors.Is(err, auth.ErrInvalidCredentials)
	switch {
	case err != nil && !refused:
		// A failure (the user store is down, say), not a refusal: no throttle hit.
		a.logger.Error("brume: login attempt", "err", err)
		a.serverError(w, r)
		return
	case err == nil && auth.Guard(u) == "":
		a.logger.Info("brume: login refused", "err", "Attempt returned no user")
		refused = true
	case refused && err != auth.ErrInvalidCredentials:
		a.logger.Info("brume: login refused", "err", err)
	}
	if refused {
		if _, _, err := a.throttle.Hit(ctx, key); err != nil {
			a.logger.Error("brume: login throttle hit", "err", err)
			a.serverError(w, r)
			return
		}
		a.loginFailed(w, r, map[string]string{"username": i18n.T(loc, "auth.failed", nil)})
		return
	}

	if err := a.throttle.Clear(ctx, key); err != nil {
		a.logger.Error("brume: login throttle clear", "err", err)
	}
	st.sess.Regenerate()
	st.sess.Put(userIDKey, u.ID())
	st.sess.Put(userGuardKey, auth.Guard(u))
	st.sess.Put("brume.remember", remember)
	v, _ := st.sess.Pull(intendedKey)
	inertia.Redirect(w, r, a.intendedURL(v))
}

// loginFailed sends the field errors back to the login page (flashed as the
// "errors" prop), or as a 422 ErrorResponse to a JSON client.
func (a *Admin) loginFailed(w http.ResponseWriter, r *http.Request, errs map[string]string) {
	if wantsJSON(r) && !isInertia(r) {
		fields := make(map[string][]string, len(errs))
		for k, v := range errs {
			fields[k] = []string{v}
		}
		// Laravel's ValidationException::summarize: the first error, then a count of the rest.
		var msgs []string
		for _, k := range []string{"username", "password"} {
			if m := errs[k]; m != "" {
				msgs = append(msgs, m)
			}
		}
		msg := msgs[0]
		switch more := len(msgs) - 1; {
		case more == 1:
			msg += " (and 1 more error)"
		case more > 1:
			msg += fmt.Sprintf(" (and %d more errors)", more)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(map[string]any{"message": msg, "errors": fields})
		return
	}
	a.state(r).sess.Flash("errors", errs)
	inertia.Redirect(w, r, a.loginURL())
}

// logout signs out of Brume: a new, empty session (new id and CSRF token).
// Built-in mode then redirects to the login page. In host-owned mode the
// browser leaves the SPA with a full GET of the host's LogoutURL (LoginURL
// when unset), where the host ends its own sign-in.
func (a *Admin) logout(w http.ResponseWriter, r *http.Request) {
	a.state(r).sess.Invalidate()
	if a.builtInLogin() {
		inertia.Redirect(w, r, a.loginURL())
		return
	}
	dest := a.cfg.LogoutURL
	if dest == "" {
		dest = a.cfg.LoginURL
	}
	inertia.Location(w, r, dest)
}

// intendedURL returns the stored page to go back to after login when it is a
// local path inside the prefix, and the home page otherwise (no open redirect).
func (a *Admin) intendedURL(v any) string {
	home := a.homeURL()
	s, ok := v.(string)
	if !ok || !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.Contains(s, `\`) {
		return home
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" {
		return home
	}
	// Checked on the decoded path: no "//" or "\" (an encoded %2F%2F or %5C
	// included) and no dot segments (a browser resolves %2e too), so the path
	// the browser follows is the one checked here.
	p := u.Path
	if strings.HasPrefix(p, "//") || strings.Contains(p, `\`) {
		return home
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return home
		}
	}
	rest, inside := a.within(p)
	if !inside || !a.rememberable(rest) {
		return home
	}
	out := u.EscapedPath()
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out
}

// rememberable reports whether the admin path rest (after the prefix) may be
// the page to return to after login: never the login or logout page.
func (a *Admin) rememberable(rest string) bool {
	switch normalizeURI(rest) {
	case "/login", "/logout":
		return false
	}
	return true
}

// throttleKey is "brume-login:" + sha256 hex of the lowercased login + "|" +
// ip: a fixed-size key whatever the login's length. Only lowercasing is
// applied (no other normalisation).
func throttleKey(login, ip string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(login))))
	return throttleNS + hex.EncodeToString(sum[:]) + "|" + ip
}

// loginInput reads username and password from a JSON or form body. A value
// that is not a string reads as empty.
func loginInput(r *http.Request) (login, password string, remember bool) {
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt == "application/json" || strings.HasSuffix(mt, "+json") {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return "", "", false
		}
		login, _ = body["username"].(string)
		password, _ = body["password"].(string)
		remember, _ = body["remember"].(bool)
		return login, password, remember
	}
	v := r.PostFormValue("remember")
	return r.PostFormValue("username"), r.PostFormValue("password"), v == "on" || v == "1" || v == "true"
}

// clientIP is the host of r.RemoteAddr. X-Forwarded-For is never trusted:
// behind a proxy, set RemoteAddr from it in your own middleware.
func clientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// validEmail accepts a bare address (no display name), like Laravel's email rule.
func validEmail(s string) bool {
	addr, err := mail.ParseAddress(s)
	return err == nil && addr.Address == s && addr.Name == ""
}
