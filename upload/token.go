package upload

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

// Claims are the facts an upload token carries: who uploaded what for which form slot. A save
// accepts the token only for the same user, form, field, row and record (C§3.1); the temp file
// name is random and never derived from the token.
type Claims struct {
	Digest  string    `json:"d,omitempty"`
	User    string    `json:"u"`
	Form    string    `json:"f"`
	Field   string    `json:"t"`           // the field's template: its path, items.*.photo inside repeater rows
	Row     []RowRef  `json:"c,omitempty"` // the row chain of a field in repeater rows, outermost first; none at the root
	Record  *string   `json:"r"`           // the edited record's key; nil for a create form
	Temp    string    `json:"p"`           // the temp file's name in Temp.Dir
	Mime    string    `json:"m"`           // sniffed
	Size    int64     `json:"s"`
	Name    string    `json:"n"` // the client's file name, for display only
	Expires time.Time `json:"e"`
}

// ErrInvalidToken is every refusal of Open: malformed, tampered, sealed with another key, or
// expired. The reasons are not told apart.
var ErrInvalidToken = errors.New("upload: invalid token")

// tokenLabel is the HKDF info of the token key. The session cookie uses its own label ("brume
// session enc"), so neither can be decrypted as the other (C§7.15).
const tokenLabel = "brume upload token"

// tokenAAD binds a ciphertext to this format.
var tokenAAD = []byte("brume upload token v1")

// maxTokenLen bounds what Open decodes (a token is a few hundred bytes).
const maxTokenLen = 4096

// Tokens seals and opens upload tokens: AES-256-GCM under a key derived from the app secret.
type Tokens struct{ aead cipher.AEAD }

// NewTokens derives the token key from secret with HKDF-SHA256 and the label "brume upload token".
func NewTokens(secret []byte) (*Tokens, error) {
	if len(secret) < 32 {
		return nil, errors.New("upload: secret must be at least 32 bytes")
	}
	key, err := hkdf.Key(sha256.New, secret, nil, tokenLabel, 32)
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
	return &Tokens{aead: aead}, nil
}

// Seal encrypts c into a URL-safe token (base64url of nonce and ciphertext).
func (t *Tokens) Seal(c Claims) (string, error) {
	plain, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, t.aead.NonceSize(), t.aead.NonceSize()+len(plain)+t.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(t.aead.Seal(nonce, nonce, plain, tokenAAD)), nil
}

// Open decrypts token and returns its claims when it has not expired at now; any failure is
// ErrInvalidToken.
func (t *Tokens) Open(token string, now time.Time) (Claims, error) {
	if len(token) > maxTokenLen {
		return Claims{}, ErrInvalidToken
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) < t.aead.NonceSize()+t.aead.Overhead() {
		return Claims{}, ErrInvalidToken
	}
	n := t.aead.NonceSize()
	plain, err := t.aead.Open(nil, raw[:n], raw[n:], tokenAAD)
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	var c Claims
	if err := json.Unmarshal(plain, &c); err != nil || !now.Before(c.Expires) {
		return Claims{}, ErrInvalidToken
	}
	return c, nil
}

// RowRef is one link of the repeater row chain an upload token is bound to: the template of the
// repeater ("items", "items.*.lines") and the row's key (_brume.key). A token without a chain
// (every token issued before rows had uploads) is a root field's.
type RowRef struct {
	ID   string `json:"i,omitempty"`
	Path string `json:"p"`
	Key  string `json:"k"`
}
