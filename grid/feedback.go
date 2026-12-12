package grid

import (
	"encoding/json"
	"fmt"
	"slices"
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
	if safeHref(url) {
		f.redirect = url
	}
	return f
}

// Download downloads url after the action, saved as filename ("" leaves the name to the
// browser). The URL is checked as Redirect's; an unsafe one drops the download.
func (f *Feedback) Download(url, filename string) *Feedback {
	f.download = nil
	if safeHref(url) {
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
