package assets

import (
	"crypto/md5"
	"encoding/hex"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const manifest = `{
  "src/app.tsx": {"file": "assets/app-abc.js", "isEntry": true, "css": ["assets/app-abc.css", "assets/extra-def.css"]},
  "other.ts": {"file": "assets/other-123.js"}
}`

func useFixture(t *testing.T, m string) {
	t.Helper()
	fsys := fstest.MapFS{
		".vite/manifest.json": {Data: []byte(m)},
		"assets/app-abc.js":   {Data: []byte("console.log(1)")},
		"assets/app-abc.css":  {Data: []byte("a{}")},
		"licenses/nunito.txt": {Data: []byte("licence")},
	}
	Use(fsys)
	t.Cleanup(func() { Use(nil) })
}

func TestTagsListCSSThenScript(t *testing.T) {
	useFixture(t, manifest)
	html, err := Tags("/admin/_brume/assets", "")
	if err != nil {
		t.Fatal(err)
	}
	want := `<link rel="stylesheet" href="/admin/_brume/assets/assets/app-abc.css">` + "\n" +
		`<link rel="stylesheet" href="/admin/_brume/assets/assets/extra-def.css">` + "\n" +
		`<script type="module" src="/admin/_brume/assets/assets/app-abc.js"></script>`
	if string(html) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", html, want)
	}
	if strings.Count(string(html), "<script") != 1 {
		t.Fatal("expected exactly one script")
	}
}

func TestTagsNonce(t *testing.T) {
	useFixture(t, manifest)
	html, err := Tags("/b", `a"b`)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(html), ` nonce="a&#34;b"`); n != 3 {
		t.Fatalf("nonce on %d tags, want 3: %s", n, html)
	}
}

func TestTagsErrors(t *testing.T) {
	Use(fstest.MapFS{})
	if _, err := Tags("/b", ""); err == nil {
		t.Fatal("missing manifest must error")
	}
	useFixture(t, `{"other.ts": {"file": "x.js"}}`)
	if _, err := Tags("/b", ""); err == nil || !strings.Contains(err.Error(), Entry) {
		t.Fatalf("missing entry must error naming %s, got %v", Entry, err)
	}
	Use(nil)
	if _, err := Tags("/b", ""); err == nil {
		t.Fatal("no filesystem must error")
	}
}

func TestVersionIsManifestMD5(t *testing.T) {
	useFixture(t, manifest)
	sum := md5.Sum([]byte(manifest))
	if got, want := Version(), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("Version() = %q, want %q", got, want)
	}
	Use(fstest.MapFS{})
	if Version() != "" {
		t.Fatal("Version() must be empty without a manifest")
	}
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "http://example.test/", nil)
	req.URL.Path = path
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHandlerServesHashedFilesImmutable(t *testing.T) {
	useFixture(t, manifest)
	rec := get(Handler(), "/assets/app-abc.js")
	if rec.Code != 200 || rec.Body.String() != "console.log(1)" {
		t.Fatalf("code %d body %q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("Content-Type = %q", ct)
	}
	lic := get(Handler(), "/licenses/nunito.txt")
	if lic.Code != 200 || lic.Header().Get("Cache-Control") == "public, max-age=31536000, immutable" {
		t.Fatalf("licence: code %d cache %q", lic.Code, lic.Header().Get("Cache-Control"))
	}
}

func TestHandlerHidesManifestAndDirs(t *testing.T) {
	useFixture(t, manifest)
	for _, p := range []string{"/.vite/manifest.json", "/.vite", "/.vite/", "/", "/assets/", "/assets", "/licenses/", "/missing.js", "/assets/missing.js"} {
		if rec := get(Handler(), p); rec.Code != 404 {
			t.Errorf("%s: code %d, want 404", p, rec.Code)
		}
	}
}

func TestHandlerRejectsTraversal(t *testing.T) {
	useFixture(t, manifest)
	for _, p := range []string{"/../go.mod", "/assets/../.vite/manifest.json", "/assets/%2e%2e/go.mod", `/assets\..\go.mod`, "/assets/app-abc.js/../../go.mod"} {
		if rec := get(Handler(), p); rec.Code != 404 {
			t.Errorf("%s: code %d, want 404", p, rec.Code)
		}
	}
}

func TestHandlerOnlyGetAndHead(t *testing.T) {
	useFixture(t, manifest)
	req := httptest.NewRequest(http.MethodPost, "/assets/app-abc.js", nil)
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST code %d", rec.Code)
	}
}

// countingFS counts how often the manifest is opened.
type countingFS struct {
	fstest.MapFS
	manifestOpens *int
}

func (c countingFS) Open(name string) (fs.File, error) {
	if name == manifestPath {
		*c.manifestOpens++
	}
	return c.MapFS.Open(name)
}

func (c countingFS) ReadFile(name string) ([]byte, error) {
	if name == manifestPath {
		*c.manifestOpens++
	}
	return c.MapFS.ReadFile(name)
}

func TestManifestReadOncePerUse(t *testing.T) {
	var opens int
	Use(countingFS{MapFS: fstest.MapFS{".vite/manifest.json": {Data: []byte(manifest)}}, manifestOpens: &opens})
	t.Cleanup(func() { Use(nil) })
	for range 3 {
		if _, err := Tags("/b", "n"); err != nil {
			t.Fatal(err)
		}
		if Version() == "" {
			t.Fatal("no version")
		}
	}
	if opens != 1 {
		t.Errorf("manifest opened %d times, want 1 (at Use)", opens)
	}
}
