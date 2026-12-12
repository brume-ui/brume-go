package page

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// toastKinds are the toast types the page knows.
var toastKinds = []string{"success", "error", "info", "warning"}

// Feedback is what the page does after an action: a toast, a download, then a redirect or a
// refresh (a redirect wins when both are set). It is the protocol's ActionResponse.feedback.
type Feedback struct {
	toast    *toast
	refresh  bool
	redirect string
	download *download
}

type toast struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type download struct {
	URL      string `json:"url"`
	Filename string `json:"filename,omitempty"`
}

// Toast is feedback showing message as a toast of kind success, error, info or warning; any
// other kind panics.
func Toast(kind, message string) *Feedback {
	if !slices.Contains(toastKinds, kind) {
		panic(fmt.Sprintf("brume: Toast kind %q does not exist; use one of %v", kind, toastKinds))
	}
	return &Feedback{toast: &toast{Type: kind, Message: message}}
}

// Refresh reloads the list after the action.
func (f *Feedback) Refresh() *Feedback { f.refresh = true; return f }

// Redirect visits url after the action. Only http, https, mailto, tel or relative URLs are kept;
// any other (javascript:, data:..., or a protocol-relative //host) is dropped.
func (f *Feedback) Redirect(url string) *Feedback {
	f.redirect = ""
	if SafeHref(url) {
		f.redirect = url
	}
	return f
}

// Download downloads url after the action, saved as filename ("" leaves the name to the
// browser). The URL is checked as Redirect's; an unsafe one drops the download.
func (f *Feedback) Download(url, filename string) *Feedback {
	f.download = nil
	if SafeHref(url) {
		f.download = &download{URL: url, Filename: filename}
	}
	return f
}

// MarshalJSON writes the Feedback object, always an object, with only what was set.
func (f *Feedback) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Toast    *toast    `json:"toast,omitempty"`
		Refresh  bool      `json:"refresh,omitempty"`
		Redirect string    `json:"redirect,omitempty"`
		Download *download `json:"download,omitempty"`
	}{f.toast, f.refresh, f.redirect, f.download})
}

var (
	hrefNoise  = regexp.MustCompile(`[\x00-\x20\x7F]+`)
	hrefScheme = regexp.MustCompile(`^([a-z][a-z0-9+.\-]*):`)
)

// SafeHref reports a URL the page may follow: http, https, mailto, tel or relative, never
// javascript: or data:, nor protocol-relative (//host, which leaves the site; browsers read a
// backslash there as a slash, so \\host and /\host too). Browsers ignore whitespace and control
// characters around and inside a scheme, so they are dropped before it is read.
func SafeHref(href string) bool {
	compact := strings.ToLower(hrefNoise.ReplaceAllString(href, ""))
	if strings.HasPrefix(strings.ReplaceAll(compact, `\`, "/"), "//") {
		return false
	}
	m := hrefScheme.FindStringSubmatch(compact)
	return m == nil || slices.Contains([]string{"http", "https", "mailto", "tel"}, m[1])
}
