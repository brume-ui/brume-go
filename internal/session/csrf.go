package session

import (
	"crypto/subtle"
	"mime"
	"net/http"
)

// VerifyCSRF reports whether r is allowed to mutate state. GET, HEAD and
// OPTIONS always pass; other methods need the session token in the
// X-XSRF-TOKEN header or, for form posts, the _token field.
func (s *Store) VerifyCSRF(r *http.Request, sess *Session) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	want := sess.CSRFToken()
	got := r.Header.Get("X-XSRF-TOKEN")
	if got == "" {
		mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mt == "application/x-www-form-urlencoded" || mt == "multipart/form-data" {
			got = r.PostFormValue("_token")
		}
	}
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
