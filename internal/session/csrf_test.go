package session

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestCSRFSafeMethodsPass(t *testing.T) {
	s := newStore(t, Options{})
	sess := s.Load(httptest.NewRequest("GET", "/", nil))
	for _, m := range []string{"GET", "HEAD", "OPTIONS"} {
		if !s.VerifyCSRF(httptest.NewRequest(m, "/", nil), sess) {
			t.Fatalf("%s should pass", m)
		}
	}
}

func TestCSRFHeaderMatches(t *testing.T) {
	s := newStore(t, Options{})
	sess := s.Load(httptest.NewRequest("GET", "/", nil))
	r := httptest.NewRequest("POST", "/", nil)
	r.Header.Set("X-XSRF-TOKEN", sess.CSRFToken())
	if !s.VerifyCSRF(r, sess) {
		t.Fatal("header should match")
	}
	form := url.Values{"_token": {sess.CSRFToken()}}
	r = httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if !s.VerifyCSRF(r, sess) {
		t.Fatal("_token should match")
	}
}

func TestCSRFMismatchFails(t *testing.T) {
	s := newStore(t, Options{})
	sess := s.Load(httptest.NewRequest("GET", "/", nil))
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		r := httptest.NewRequest(m, "/", nil)
		if s.VerifyCSRF(r, sess) {
			t.Fatalf("%s without token passed", m)
		}
		r.Header.Set("X-XSRF-TOKEN", "wrong")
		if s.VerifyCSRF(r, sess) {
			t.Fatalf("%s with wrong token passed", m)
		}
	}
	// JSON body with _token must not be read.
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"_token":"`+sess.CSRFToken()+`"}`))
	r.Header.Set("Content-Type", "application/json")
	if s.VerifyCSRF(r, sess) {
		t.Fatal("JSON body token accepted")
	}
}

func TestCSRFLowercaseMethodRejected(t *testing.T) {
	s := newStore(t, Options{})
	sess := s.Load(httptest.NewRequest("GET", "/", nil))
	r := httptest.NewRequest("POST", "/", nil)
	r.Method = "post"
	if s.VerifyCSRF(r, sess) {
		t.Fatal("lowercase post passed without token")
	}
}

func TestCSRFWrongHeaderCorrectFormRejected(t *testing.T) {
	s := newStore(t, Options{})
	sess := s.Load(httptest.NewRequest("GET", "/", nil))
	form := url.Values{"_token": {sess.CSRFToken()}}
	r := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-XSRF-TOKEN", "wrong")
	if s.VerifyCSRF(r, sess) {
		t.Fatal("wrong header with correct _token passed")
	}
}

func TestCSRFMultipartTokenNotRead(t *testing.T) {
	s := newStore(t, Options{})
	sess := s.Load(httptest.NewRequest("GET", "/", nil))
	body := "--b\r\nContent-Disposition: form-data; name=\"_token\"\r\n\r\n" + sess.CSRFToken() + "\r\n--b--\r\n"
	r := httptest.NewRequest("POST", "/", strings.NewReader(body))
	r.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	if s.VerifyCSRF(r, sess) {
		t.Fatal("multipart _token passed")
	}
	if r.MultipartForm != nil || r.PostForm != nil {
		t.Error("the multipart body was parsed")
	}
}
