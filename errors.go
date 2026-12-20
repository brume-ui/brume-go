package brume

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"runtime/debug"
	"strings"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/optrace"
)

// Errors a page's build func returns to answer an error page instead of its
// page. Wrapped errors count too: fmt.Errorf("order %d: %w", id, brume.ErrNotFound).
var (
	// ErrNotFound answers the 404 page.
	ErrNotFound = errors.New("brume: not found")
	// ErrForbidden answers the 403 page.
	ErrForbidden = errors.New("brume: forbidden")
)

// fail answers an error page: the page inside the shell (or as an Inertia
// visit), or an ErrorResponse whose message is the page title for a JSON
// request that is not an Inertia visit.
func (a *Admin) fail(w http.ResponseWriter, r *http.Request, page PageNode) {
	status := page["status"].(int)
	if wantsJSON(r) && !isInertia(r) {
		writeJSONError(w, status, page["title"].(string))
		return
	}
	a.render(w, r, page, status)
}

// serverError answers the 500 page (or a 500 ErrorResponse) for a failure
// the caller has already logged.
func (a *Admin) serverError(w http.ResponseWriter, r *http.Request) {
	a.fail(w, r, a.ServerErrorPage(r))
}

// expired answers a failed CSRF check with 419: the expired error page (an
// Inertia visit or a page load), or an ErrorResponse for a JSON request that
// is not an Inertia visit.
func (a *Admin) expired(w http.ResponseWriter, r *http.Request) {
	if wantsJSON(r) && !isInertia(r) {
		writeJSONError(w, 419, i18n.T(a.locale(r), "error.expired", nil))
		return
	}
	a.render(w, r, a.expiredPage(r), 419)
}

func (a *Admin) recoverPanic(w *sessionWriter, r *http.Request) {
	rec := recover()
	if rec == nil {
		return
	}
	if t := optrace.From(r.Context()); t != nil {
		t.Failed = true
	}
	if rec == http.ErrAbortHandler {
		panic(rec)
	}
	a.logger.Error("brume: panic serving request", "panic", fmt.Sprint(rec), "path", r.URL.Path, "stack", string(debug.Stack()))
	if w.wroteHeader {
		// Too late for an error page: abort the response so the client sees it failed.
		panic(http.ErrAbortHandler)
	}
	a.renderServerError(w, r)
}

func isInertia(r *http.Request) bool { return r.Header.Get("X-Inertia") != "" }

// wantsJSON mirrors Laravel's expectsJson: an XHR accepting anything, or an
// Accept header whose first type is JSON. A form dialog's X-Brume-Form header
// counts too, as for brume-laravel's 401, 403 and 404 answers.
func wantsJSON(r *http.Request) bool {
	if strings.HasSuffix(r.URL.Path, "/_brume/step") || strings.HasSuffix(r.URL.Path, "/_brume/draft") || hasFormHeader(r) || r.Header.Get("X-Brume-Metric") != "" || r.Header.Get("X-Brume-Fragment") != "" {
		return true
	}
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

// renderServerError answers the 500 page in degraded mode (no menu, no user,
// no host callbacks), so whatever panicked is not called again. If even that
// panics, the answer is a plain-text 500.
func (a *Admin) renderServerError(w *sessionWriter, r *http.Request) {
	defer func() {
		rec := recover()
		if rec == nil {
			return
		}
		if t := optrace.From(r.Context()); t != nil {
			t.Failed = true
		}
		if rec == http.ErrAbortHandler {
			panic(rec)
		}
		a.logger.Error("brume: panic rendering the 500 page", "panic", fmt.Sprint(rec), "path", r.URL.Path, "stack", string(debug.Stack()))
		if w.wroteHeader {
			panic(http.ErrAbortHandler)
		}
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
	}()
	a.state(r).degraded = true
	a.fail(w, r, a.ServerErrorPage(r))
}
