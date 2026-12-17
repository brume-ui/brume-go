// Package session implements a stateless, encrypted cookie session with
// one-request flash data and a CSRF token, using the standard library only.
package session

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

const (
	defaultCookieName = "brume_session"
	defaultLifetime   = 120 * time.Minute
	maxCookieBytes    = 4000
	xsrfCookieName    = "XSRF-TOKEN"
)

// Options configures a Store.
type Options struct {
	RememberLifetime time.Duration
	CookieName       string        // default "brume_session"
	Path             string        // cookie path, default "/"
	Secure           bool          // force the Secure flag (also set when the request is TLS)
	Lifetime         time.Duration // idle lifetime, default 120 minutes
	Logger           *slog.Logger  // default slog.Default()
}

// Store loads and saves sessions in an AES-256-GCM encrypted cookie.
type Store struct {
	aead cipher.AEAD
	opts Options
	now  func() time.Time
}

// NewStore derives the cookie key from secret (at least 32 bytes) with HKDF-SHA256.
func NewStore(secret []byte, opts Options) (*Store, error) {
	if len(secret) < 32 {
		return nil, errors.New("session: secret must be at least 32 bytes")
	}
	if opts.CookieName == "" {
		opts.CookieName = defaultCookieName
	}
	if opts.Path == "" {
		opts.Path = "/"
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Lifetime <= 0 {
		opts.Lifetime = defaultLifetime
	}
	key, err := hkdf.Key(sha256.New, secret, nil, "brume session enc", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Store{aead: aead, opts: opts, now: time.Now}, nil
}

// Session is the per-request session state. It is not safe for concurrent use.
//
// Values are JSON-serialised when saved, so after a round trip Get returns
// JSON-decoded types: float64 for numbers, map[string]any for objects,
// []any for arrays.
type Session struct {
	id       string
	csrf     string
	data     map[string]any
	flashOld map[string]any // flashed by the previous request; readable now
	flashNew map[string]any // flashed by this request; readable next request
}

type payload struct {
	ID      string         `json:"id"`
	CSRF    string         `json:"csrf,omitempty"`
	Data    map[string]any `json:"data"`
	Flash   map[string]any `json:"flash"`
	Expires int64          `json:"expires"`
}

func newSession() *Session {
	return &Session{
		id:       randomHex(32),
		data:     map[string]any{},
		flashOld: map[string]any{},
		flashNew: map[string]any{},
	}
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("session: no randomness: " + err.Error())
	}
	return b
}

func randomHex(n int) string { return hex.EncodeToString(randomBytes(n)) }

const alnum = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// randomToken returns n URL-safe alphanumeric characters, without modulo bias.
func randomToken(n int) string {
	out := make([]byte, 0, n)
	for len(out) < n {
		for _, b := range randomBytes(n) {
			if b < 248 { // 248 = 62*4
				out = append(out, alnum[int(b)%62])
				if len(out) == n {
					break
				}
			}
		}
	}
	return string(out)
}

// Load reads the session from the request cookie. A missing, tampered,
// truncated, expired or oversized cookie yields a fresh empty session.
func (s *Store) Load(r *http.Request) *Session {
	c, err := r.Cookie(s.opts.CookieName)
	if err != nil || c.Value == "" || len(c.Value) > maxCookieBytes*2 {
		return newSession()
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(raw) < s.aead.NonceSize()+s.aead.Overhead() {
		return newSession()
	}
	ns := s.aead.NonceSize()
	plain, err := s.aead.Open(nil, raw[:ns], raw[ns:], []byte(s.opts.CookieName))
	if err != nil {
		return newSession()
	}
	var p payload
	if err := json.Unmarshal(plain, &p); err != nil || p.ID == "" || p.Expires < s.now().Unix() {
		return newSession()
	}
	sess := &Session{id: p.ID, csrf: p.CSRF, data: p.Data, flashOld: p.Flash, flashNew: map[string]any{}}
	if sess.data == nil {
		sess.data = map[string]any{}
	}
	if sess.flashOld == nil {
		sess.flashOld = map[string]any{}
	}
	return sess
}

func (s *Store) lifetime(sess *Session) time.Duration {
	if remember, _ := sess.Get("brume.remember"); remember == true && s.opts.RememberLifetime > 0 {
		return s.opts.RememberLifetime
	}
	return s.opts.Lifetime
}

func (s *Store) encode(sess *Session, withFlash bool) (string, error) {
	p := payload{ID: sess.id, CSRF: sess.CSRFToken(), Data: sess.data, Flash: map[string]any{}, Expires: s.now().Add(s.lifetime(sess)).Unix()}
	if withFlash {
		p.Flash = sess.flashNew
	}
	plain, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	nonce := randomBytes(s.aead.NonceSize())
	sealed := s.aead.Seal(nonce, nonce, plain, []byte(s.opts.CookieName))
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Save writes the session cookie and the XSRF-TOKEN cookie. When the encoded
// cookie exceeds 4000 bytes the pending flash is dropped and the encoding
// retried once; if it is still too large an error is returned and nothing is
// written.
func (s *Store) Save(w http.ResponseWriter, r *http.Request, sess *Session) error {
	val, err := s.encode(sess, true)
	if err != nil {
		return err
	}
	if len(s.opts.CookieName)+len(val) > maxCookieBytes {
		s.opts.Logger.Warn("session: cookie too large, dropping flash", "bytes", len(val))
		if val, err = s.encode(sess, false); err != nil {
			return err
		}
		if len(s.opts.CookieName)+len(val) > maxCookieBytes {
			return errors.New("session: data too large for cookie")
		}
	}
	secure := s.opts.Secure || r.TLS != nil
	maxAge := int(s.lifetime(sess) / time.Second)
	http.SetCookie(w, &http.Cookie{Name: s.opts.CookieName, Value: val, Path: s.opts.Path, MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
	http.SetCookie(w, &http.Cookie{Name: xsrfCookieName, Value: sess.CSRFToken(), Path: s.opts.Path, MaxAge: maxAge, Secure: secure, SameSite: http.SameSiteLaxMode})
	return nil
}

// ID returns the session id.
func (sess *Session) ID() string { return sess.id }

// Get returns a stored value.
func (sess *Session) Get(key string) (any, bool) { v, ok := sess.data[key]; return v, ok }

// Put stores a value.
func (sess *Session) Put(key string, v any) { sess.data[key] = v }

// Forget removes a value.
func (sess *Session) Forget(key string) { delete(sess.data, key) }

// Pull returns a value and removes it.
func (sess *Session) Pull(key string) (any, bool) {
	v, ok := sess.data[key]
	delete(sess.data, key)
	return v, ok
}

// Flash stores a value readable (via Flashed) on the next request only.
func (sess *Session) Flash(key string, v any) { sess.flashNew[key] = v }

// Reflash keeps the values flashed by the previous request for one more
// request. A value flashed during this request under the same key wins.
func (sess *Session) Reflash() {
	for k, v := range sess.flashOld {
		if _, ok := sess.flashNew[k]; !ok {
			sess.flashNew[k] = v
		}
	}
}

// Flashed returns a value flashed by the previous request.
func (sess *Session) Flashed(key string) (any, bool) { v, ok := sess.flashOld[key]; return v, ok }

// Regenerate issues a new id and CSRF token, keeping data.
func (sess *Session) Regenerate() {
	sess.id = randomHex(32)
	sess.csrf = randomToken(40)
}

// Invalidate clears all data and flash and regenerates the id and token.
func (sess *Session) Invalidate() {
	sess.data = map[string]any{}
	sess.flashOld = map[string]any{}
	sess.flashNew = map[string]any{}
	sess.Regenerate()
}

// CSRFToken returns the 40-character token, creating it lazily.
func (sess *Session) CSRFToken() string {
	if sess.csrf == "" {
		sess.csrf = randomToken(40)
	}
	return sess.csrf
}
