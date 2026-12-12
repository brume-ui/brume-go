// Package inertia implements the server half of the Inertia protocol:
// page objects, JSON and HTML responses, partial reloads, version
// mismatch and redirects. It depends on the standard library only.
package inertia

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
)

// Page is the Inertia page object.
type Page struct {
	Component      string         `json:"component"`
	Props          map[string]any `json:"props"`
	URL            string         `json:"url"`
	Version        string         `json:"version"`
	ClearHistory   bool           `json:"clearHistory"`
	EncryptHistory bool           `json:"encryptHistory"`
}

// Render writes p as JSON for Inertia requests and as the HTML shell
// otherwise. A prop whose value is func() any is lazy: it is evaluated only
// when it is included in the response. A zero status means 200.
func Render(w http.ResponseWriter, r *http.Request, p Page, shell Shell, status int) {
	if status == 0 {
		status = http.StatusOK
	}
	isInertia := r.Header.Get("X-Inertia") != ""
	p.Props = resolveProps(r, p)

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(true)
	if err := enc.Encode(p); err != nil {
		http.Error(w, "inertia: encode page: "+err.Error(), http.StatusInternalServerError)
		return
	}
	data := bytes.TrimRight(buf.Bytes(), "\n")

	w.Header().Add("Vary", "X-Inertia")
	if isInertia {
		w.Header().Set("X-Inertia", "true")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(data)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(shell.render(string(data)))
}

// Always wraps a prop that is sent on every response, partial reloads
// included, whatever X-Inertia-Partial-Data and -Except say (inertia-laravel's
// Inertia::always). Value may itself be a lazy func() any.
type Always struct{ Value any }

func resolveProps(r *http.Request, p Page) map[string]any {
	out := make(map[string]any, len(p.Props))
	only := splitList(r.Header.Get("X-Inertia-Partial-Data"))
	except := splitList(r.Header.Get("X-Inertia-Partial-Except"))
	partial := r.Header.Get("X-Inertia") != "" && r.Header.Get("X-Inertia-Partial-Component") == p.Component
	for k, v := range p.Props {
		always, isAlways := v.(Always)
		if isAlways {
			v = always.Value
		}
		if partial && !isAlways {
			if len(only) > 0 && !only[k] {
				continue
			}
			if except[k] {
				continue
			}
		}
		if f, ok := v.(func() any); ok {
			v = f()
		}
		out[k] = v
	}
	return out
}

func splitList(s string) map[string]bool {
	m := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			m[part] = true
		}
	}
	return m
}

// VersionMismatch reports whether r is an Inertia GET carrying an asset
// version different from version.
func VersionMismatch(r *http.Request, version string) bool {
	if r.Method != http.MethodGet || r.Header.Get("X-Inertia") == "" {
		return false
	}
	got, ok := r.Header["X-Inertia-Version"]
	return ok && got[0] != version
}

// Location sends the client to url with a full page load: 409 plus
// X-Inertia-Location for Inertia requests, a plain redirect otherwise.
func Location(w http.ResponseWriter, r *http.Request, url string) {
	if r.Header.Get("X-Inertia") != "" {
		w.Header().Set("X-Inertia-Location", url)
		w.WriteHeader(http.StatusConflict)
		return
	}
	http.Redirect(w, r, url, http.StatusSeeOther)
}

// Redirect redirects with 303 for PUT/PATCH/DELETE (and Inertia POST) so the
// browser follows with GET, and 302 otherwise.
func Redirect(w http.ResponseWriter, r *http.Request, url string) {
	code := http.StatusFound
	switch r.Method {
	case http.MethodPut, http.MethodPatch, http.MethodDelete:
		code = http.StatusSeeOther
	case http.MethodPost:
		if r.Header.Get("X-Inertia") != "" {
			code = http.StatusSeeOther
		}
	}
	http.Redirect(w, r, url, code)
}
