// Package assets serves the precompiled brume-ui frontend (the Vite build in dist/) and renders
// the tags that load it. The files themselves are embedded by the root package, which hands
// them over through Use; this package has no embed of its own so tests can pass an fstest.MapFS.
package assets

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync/atomic"
	"time"
)

// Entry is the key of the app entry in the Vite manifest, relative to the Vite root (frontend/).
const Entry = "src/app.tsx"

const manifestPath = ".vite/manifest.json"

// Bundle holds the filesystem plus what Tags and Version need from its manifest, read and
// parsed once.
type Bundle struct {
	fsys    fs.FS
	entry   manifestEntry
	err     error  // why the manifest or its entry is unusable; Tags returns it
	version string // hex MD5 of the manifest bytes, "" without a manifest
}

var current atomic.Pointer[Bundle]

// Use sets the filesystem that holds the build output, rooted at the dist directory, and reads
// its manifest once. A nil fsys removes it.
func Use(fsys fs.FS) {
	if fsys == nil {
		current.Store(nil)
		return
	}
	current.Store(parse(fsys))
}

// Open returns an isolated bundle, or the embedded default for a nil filesystem.
func Open(fsys fs.FS) (*Bundle, error) {
	if fsys == nil {
		return load()
	}
	h := parse(fsys)
	if h.err != nil {
		return nil, h.err
	}
	for _, name := range append([]string{h.entry.File}, h.entry.CSS...) {
		clean, ok := cleanName(name)
		if !ok || clean != name {
			return nil, fmt.Errorf("brume: invalid frontend file %q", name)
		}
		info, err := fs.Stat(fsys, name)
		if err != nil || info.IsDir() {
			return nil, fmt.Errorf("brume: missing frontend file %q", name)
		}
	}
	return h, nil
}

func parse(fsys fs.FS) *Bundle {
	h := &Bundle{fsys: fsys}
	raw, err := fs.ReadFile(fsys, manifestPath)
	if err != nil {
		h.err = fmt.Errorf("brume: cannot read the frontend manifest %s: %w", manifestPath, err)
		return h
	}
	sum := md5.Sum(raw)
	h.version = hex.EncodeToString(sum[:])
	var manifest map[string]manifestEntry
	if err := json.Unmarshal(raw, &manifest); err != nil {
		h.err = fmt.Errorf("brume: invalid frontend manifest: %w", err)
	} else if entry, ok := manifest[Entry]; !ok || entry.File == "" {
		h.err = fmt.Errorf("brume: the frontend manifest has no entry %s", Entry)
	} else {
		h.entry = entry
	}
	return h
}

func load() (*Bundle, error) {
	h := current.Load()
	if h == nil {
		return nil, errors.New("brume: the precompiled frontend is not available (assets.Use was never called)")
	}
	return h, nil
}

type manifestEntry struct {
	File string   `json:"file"`
	CSS  []string `json:"css"`
}

// Tags renders the stylesheet links of the entry followed by its module script. Every URL is
// base + "/" + file; a non-empty nonce is added to each tag.
func Tags(base string, nonce string) (template.HTML, error) {
	h, err := load()
	if err != nil {
		return "", err
	}
	return h.Tags(base, nonce)
}

func (h *Bundle) Tags(base, nonce string) (template.HTML, error) {
	if h.err != nil {
		return "", h.err
	}
	entry := h.entry

	attr := ""
	if nonce != "" {
		attr = ` nonce="` + html.EscapeString(nonce) + `"`
	}
	url := func(file string) string { return html.EscapeString(base + "/" + file) }

	var b strings.Builder
	for _, css := range entry.CSS {
		b.WriteString(`<link rel="stylesheet" href="` + url(css) + `"` + attr + ">\n")
	}
	b.WriteString(`<script type="module" src="` + url(entry.File) + `"` + attr + `></script>`)
	return template.HTML(b.String()), nil
}

// Version is the hex MD5 of the manifest bytes, used as the Inertia asset version. It is empty
// when there is no manifest.
func Version() string {
	h, err := load()
	if err != nil {
		return ""
	}
	return h.Version()
}

func (h *Bundle) Version() string { return h.version }

// Handler serves the build output by path relative to the dist root. Hashed files under assets/
// are immutable; everything else (licence notices) is served without a long cache. The manifest,
// directories, dot paths and traversal attempts are 404.
func Handler() http.Handler {
	return http.HandlerFunc(serve)
}

func serve(w http.ResponseWriter, r *http.Request) {
	h, err := load()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.ServeHTTP(w, r)
}

func (h *Bundle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name, ok := cleanName(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	fsys := h.fsys
	info, err := fs.Stat(fsys, name)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if ct := contentType(name); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

// cleanName turns a request path into a dist-relative file name, or reports false when the path
// is empty, a directory-style path, hidden (any dot segment, which covers .vite/) or tries to
// leave the root.
func cleanName(p string) (string, bool) {
	if p == "" || strings.ContainsAny(p, "\\\x00") || strings.HasSuffix(p, "/") {
		return "", false
	}
	for _, seg := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		if seg == "" || strings.HasPrefix(seg, ".") {
			return "", false
		}
	}
	name := path.Clean(strings.TrimPrefix(p, "/"))
	if !fs.ValidPath(name) || name == "." {
		return "", false
	}
	return name, true
}

var extraTypes = map[string]string{
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".woff2": "font/woff2",
	".txt":   "text/plain; charset=utf-8",
	".svg":   "image/svg+xml",
}

func contentType(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if ct, ok := extraTypes[ext]; ok {
		return ct
	}
	return mime.TypeByExtension(ext)
}
