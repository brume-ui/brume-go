package session

import (
	"crypto/tls"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var secret = []byte("0123456789abcdef0123456789abcdef")

func newStore(t *testing.T, o Options) *Store {
	t.Helper()
	s, err := NewStore(secret, o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// save persists sess and returns the response cookies.
func save(t *testing.T, s *Store, r *http.Request, sess *Session) []*http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	if err := s.Save(w, r, sess); err != nil {
		t.Fatal(err)
	}
	return w.Result().Cookies()
}

func reqWith(cs []*http.Cookie) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	for _, c := range cs {
		r.AddCookie(c)
	}
	return r
}

func find(cs []*http.Cookie, name string) *http.Cookie {
	for _, c := range cs {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestRoundTrip(t *testing.T) {
	s := newStore(t, Options{})
	r := httptest.NewRequest("GET", "/", nil)
	sess := s.Load(r)
	sess.Put("user", "herb")
	sess.Put("n", 3)
	cs := save(t, s, r, sess)
	c := find(cs, "brume_session")
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 7200 {
		t.Fatalf("bad session cookie: %+v", c)
	}
	got := s.Load(reqWith(cs))
	if v, ok := got.Get("user"); !ok || v != "herb" {
		t.Fatalf("user = %v %v", v, ok)
	}
	if v, _ := got.Get("n"); v != float64(3) {
		t.Fatalf("n = %#v", v)
	}
	if got.ID() != sess.ID() || got.CSRFToken() != sess.CSRFToken() {
		t.Fatal("id/csrf not persisted")
	}
	got.Forget("user")
	if _, ok := got.Get("user"); ok {
		t.Fatal("forget failed")
	}
	got.Put("p", 1)
	if v, ok := got.Pull("p"); !ok || v == nil {
		t.Fatal("pull failed")
	}
	if _, ok := got.Get("p"); ok {
		t.Fatal("pull did not remove")
	}
}

func TestFlashLivesOneRequest(t *testing.T) {
	s := newStore(t, Options{})
	r := httptest.NewRequest("GET", "/", nil)
	s1 := s.Load(r)
	s1.Flash("msg", "hi")
	if _, ok := s1.Flashed("msg"); ok {
		t.Fatal("flash must not be readable in the same request")
	}
	cs := save(t, s, r, s1)
	r2 := reqWith(cs)
	s2 := s.Load(r2)
	if v, ok := s2.Flashed("msg"); !ok || v != "hi" {
		t.Fatalf("flash missing on next request: %v %v", v, ok)
	}
	cs2 := save(t, s, r2, s2)
	s3 := s.Load(reqWith(cs2))
	if _, ok := s3.Flashed("msg"); ok {
		t.Fatal("flash survived two requests")
	}
}

func TestTamperedCookieIsGuest(t *testing.T) {
	s := newStore(t, Options{})
	r := httptest.NewRequest("GET", "/", nil)
	sess := s.Load(r)
	sess.Put("user", "herb")
	c := find(save(t, s, r, sess), "brume_session")

	flipped := []byte(c.Value)
	mid := len(flipped) / 2
	if flipped[mid] == 'A' {
		flipped[mid] = 'B'
	} else {
		flipped[mid] = 'A'
	}
	other, err := NewStore([]byte("ffffffffffffffffffffffffffffffff"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"flipped":   string(flipped),
		"truncated": c.Value[:len(c.Value)/2],
		"tiny":      c.Value[:3],
		"garbage":   "!!!not base64!!!",
		"empty":     "",
		"huge":      strings.Repeat("A", 20000),
	}
	for name, v := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.AddCookie(&http.Cookie{Name: "brume_session", Value: v})
		got := s.Load(req)
		if got == nil {
			t.Fatalf("%s: nil session", name)
		}
		if _, ok := got.Get("user"); ok {
			t.Fatalf("%s: tampered cookie accepted", name)
		}
	}
	// other secret
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(c)
	if _, ok := other.Load(req).Get("user"); ok {
		t.Fatal("cookie from another secret accepted")
	}
	// expired
	s2 := newStore(t, Options{Lifetime: time.Minute})
	s2.now = func() time.Time { return time.Now().Add(-2 * time.Minute) }
	r2 := httptest.NewRequest("GET", "/", nil)
	e := s2.Load(r2)
	e.Put("user", "herb")
	ec := find(save(t, s2, r2, e), "brume_session")
	s2.now = time.Now
	req = httptest.NewRequest("GET", "/", nil)
	req.AddCookie(ec)
	if _, ok := s2.Load(req).Get("user"); ok {
		t.Fatal("expired cookie accepted")
	}
}

func TestShortSecretRefused(t *testing.T) {
	if _, err := NewStore([]byte("short"), Options{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestRegenerateChangesIDAndToken(t *testing.T) {
	s := newStore(t, Options{})
	sess := s.Load(httptest.NewRequest("GET", "/", nil))
	sess.Put("k", "v")
	id, tok := sess.ID(), sess.CSRFToken()
	if len(tok) != 40 {
		t.Fatalf("token length %d", len(tok))
	}
	sess.Regenerate()
	if sess.ID() == id || sess.CSRFToken() == tok {
		t.Fatal("regenerate did not change id/token")
	}
	if _, ok := sess.Get("k"); !ok {
		t.Fatal("regenerate dropped data")
	}
	id, tok = sess.ID(), sess.CSRFToken()
	sess.Invalidate()
	if sess.ID() == id || sess.CSRFToken() == tok {
		t.Fatal("invalidate did not change id/token")
	}
	if _, ok := sess.Get("k"); ok {
		t.Fatal("invalidate kept data")
	}
}

func TestXSRFCookieNotHttpOnly(t *testing.T) {
	s := newStore(t, Options{Path: "/admin", Secure: true})
	r := httptest.NewRequest("GET", "/", nil)
	sess := s.Load(r)
	cs := save(t, s, r, sess)
	x := find(cs, "XSRF-TOKEN")
	if x == nil || x.HttpOnly || x.Value != sess.CSRFToken() || x.Path != "/admin" || !x.Secure || x.SameSite != http.SameSiteLaxMode {
		t.Fatalf("bad XSRF cookie: %+v", x)
	}
	if c := find(cs, "brume_session"); !c.HttpOnly || !c.Secure || c.Path != "/admin" {
		t.Fatalf("bad session cookie: %+v", c)
	}
}

func TestOversizedSessionDropsFlashFirst(t *testing.T) {
	s := newStore(t, Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	r := httptest.NewRequest("GET", "/", nil)
	sess := s.Load(r)
	sess.Put("user", "herb")
	sess.Flash("big", strings.Repeat("x", 4000))
	cs := save(t, s, r, sess)
	got := s.Load(reqWith(cs))
	if _, ok := got.Flashed("big"); ok {
		t.Fatal("flash should have been dropped")
	}
	if v, _ := got.Get("user"); v != "herb" {
		t.Fatal("data lost")
	}

	sess = s.Load(r)
	sess.Put("big", strings.Repeat("x", 5000))
	w := httptest.NewRecorder()
	if err := s.Save(w, r, sess); err == nil {
		t.Fatal("expected error")
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("cookies written on failure")
	}
}

func TestCookieNameBoundAsAAD(t *testing.T) {
	a := newStore(t, Options{CookieName: "a_session"})
	b := newStore(t, Options{CookieName: "b_session"})
	r := httptest.NewRequest("GET", "/", nil)
	sess := a.Load(r)
	sess.Put("user", "herb")
	c := find(save(t, a, r, sess), "a_session")
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "b_session", Value: c.Value})
	if _, ok := b.Load(req).Get("user"); ok {
		t.Fatal("cookie accepted under a different cookie name")
	}
	req = httptest.NewRequest("GET", "/", nil)
	req.AddCookie(c)
	if _, ok := a.Load(req).Get("user"); !ok {
		t.Fatal("own cookie rejected")
	}
}

func TestSecureWhenTLS(t *testing.T) {
	s := newStore(t, Options{})
	r := httptest.NewRequest("GET", "https://example.com/", nil)
	r.TLS = &tls.ConnectionState{}
	cs := save(t, s, r, s.Load(r))
	if !find(cs, "brume_session").Secure || !find(cs, "XSRF-TOKEN").Secure {
		t.Fatal("Secure not set for TLS request")
	}
	r = httptest.NewRequest("GET", "/", nil)
	if find(save(t, s, r, s.Load(r)), "brume_session").Secure {
		t.Fatal("Secure set for plain request")
	}
}

func TestReflashKeepsFlashOneMoreRequest(t *testing.T) {
	s := newStore(t, Options{})
	r := httptest.NewRequest("GET", "/", nil)
	s1 := s.Load(r)
	s1.Flash("msg", "hi")
	s1.Flash("other", "old")
	r2 := reqWith(save(t, s, r, s1))
	s2 := s.Load(r2)
	s2.Flash("other", "new") // a value flashed now wins over the reflashed one
	s2.Reflash()
	s3 := s.Load(reqWith(save(t, s, r2, s2)))
	if v, _ := s3.Flashed("msg"); v != "hi" {
		t.Fatalf("msg after reflash: %v", v)
	}
	if v, _ := s3.Flashed("other"); v != "new" {
		t.Fatalf("other after reflash: %v", v)
	}
}
