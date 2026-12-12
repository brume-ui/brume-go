package upload

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var secret = []byte("0123456789abcdef0123456789abcdef")

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipBytes(t *testing.T, entries ...[2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(e[1]))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sniff(b []byte) (string, string) { return Sniff(bytes.NewReader(b), int64(len(b))) }

func TestSniffRejectsDisguisedFiles(t *testing.T) {
	// Whatever the client called them, markup is never a safe type.
	for name, content := range map[string]string{
		"html named .png":     "<!DOCTYPE html><html><script>alert(1)</script></html>",
		"html, leading space": "  \n<html><body>x</body></html>",
		"svg named .png":      `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		"svg with xml prolog": `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`,
		"script tag":          "<script>alert(1)</script>",
		"unknown binary":      "\x00\x01\x02\x03binary",
	} {
		if mime, ext := sniff([]byte(content)); ext != "" {
			t.Errorf("%s: sniffed %s, safe extension %q", name, mime, ext)
		}
	}

	// A GIF/JS polyglot is a GIF: it keeps the .gif extension of its sniffed type, never the
	// client's .js, and is served as image/gif with nosniff.
	if mime, ext := sniff([]byte("GIF89a/*\x00\x00*/=alert(1);//")); mime != "image/gif" || ext != "gif" {
		t.Errorf("polyglot: %s %s", mime, ext)
	}

	for name, c := range map[string]struct {
		content   []byte
		mime, ext string
	}{
		"png":  {pngBytes(t), "image/png", "png"},
		"pdf":  {[]byte("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n1 0 obj"), "application/pdf", "pdf"},
		"csv":  {[]byte("name,amount\nAnn,10\n"), "text/plain", "txt"},
		"docx": {zipBytes(t, [2]string{"[Content_Types].xml", "<Types/>"}, [2]string{"word/document.xml", "<w/>"}), "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "docx"},
		"xlsx": {zipBytes(t, [2]string{"[Content_Types].xml", "<Types/>"}, [2]string{"xl/workbook.xml", "<x/>"}), "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "xlsx"},
		"pptx": {zipBytes(t, [2]string{"ppt/presentation.xml", "<p/>"}), "application/vnd.openxmlformats-officedocument.presentationml.presentation", "pptx"},
		"odt":  {zipBytes(t, [2]string{"mimetype", "application/vnd.oasis.opendocument.text"}, [2]string{"content.xml", "<x/>"}), "application/vnd.oasis.opendocument.text", "odt"},
		"ods":  {zipBytes(t, [2]string{"mimetype", "application/vnd.oasis.opendocument.spreadsheet"}), "application/vnd.oasis.opendocument.spreadsheet", "ods"},
		"zip":  {zipBytes(t, [2]string{"a.txt", "a"}), "application/zip", "zip"},
		"gzip": {[]byte("\x1f\x8b\x08\x00\x00\x00\x00\x00\x00\x03"), "application/x-gzip", "gz"},
	} {
		if mime, ext := sniff(c.content); mime != c.mime || ext != c.ext {
			t.Errorf("%s: %s %s, want %s %s", name, mime, ext, c.mime, c.ext)
		}
	}
}

func TestRaster(t *testing.T) {
	for _, m := range []string{"image/jpeg", "image/png", "image/webp", "image/gif"} {
		if !Raster(m) {
			t.Errorf("%s not raster", m)
		}
	}
	for _, m := range []string{"image/svg+xml", "text/html", "application/pdf", ""} {
		if Raster(m) {
			t.Errorf("%s raster", m)
		}
	}
}

func TestSafePath(t *testing.T) {
	for _, p := range []string{"a.png", "brume/brume.orders/x.png", "a/b/c-d_e.f"} {
		if !SafePath(p) {
			t.Errorf("%q unsafe", p)
		}
	}
	for _, p := range []string{"", "/abs.png", "../x", "a/../b", "a/./b", "./a", "a/", "a//b", `a\b`, "a\x00b", "a\nb", ".", ".."} {
		if SafePath(p) {
			t.Errorf("%q safe", p)
		}
	}
}

func TestLocalStorage(t *testing.T) {
	dir := t.TempDir()
	l := Local{Dir: dir, BaseURL: "https://cdn.example/storage/"}
	ctx := context.Background()
	if err := l.Put(ctx, "brume/brume.orders/a b.png", strings.NewReader("data")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "brume", "brume.orders", "a b.png")); err != nil || string(b) != "data" {
		t.Errorf("stored %q %v", b, err)
	}
	if got := l.URL("brume/brume.orders/a b.png"); got != "https://cdn.example/storage/brume/brume.orders/a%20b.png" {
		t.Errorf("url %q", got)
	}
	if err := l.Put(ctx, "brume/brume.orders/a b.png", strings.NewReader("again")); err == nil {
		t.Error("Put overwrote an existing file")
	}
	if err := l.Delete(ctx, "brume/brume.orders/a b.png"); err != nil {
		t.Fatal(err)
	}
	if err := l.Delete(ctx, "brume/brume.orders/a b.png"); err != nil {
		t.Errorf("deleting a missing file: %v", err)
	}
	// Paths leaving Dir are refused, before touching the disk.
	outside := filepath.Join(filepath.Dir(dir), "escaped.txt")
	for _, p := range []string{"../escaped.txt", "/tmp/escaped.txt", "a/../../escaped.txt", `..\escaped.txt`} {
		if err := l.Put(ctx, p, strings.NewReader("x")); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("Put %q: %v", p, err)
		}
		if err := l.Delete(ctx, p); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("Delete %q: %v", p, err)
		}
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("a file escaped Dir")
	}
	// A symlink inside Dir cannot lead out of it.
	if err := os.Symlink(filepath.Dir(dir), filepath.Join(dir, "link")); err == nil {
		if err := l.Put(ctx, "link/escaped.txt", strings.NewReader("x")); err == nil {
			t.Error("Put followed a symlink out of Dir")
		}
	}
}

func TestTokenRoundTripAndExpiry(t *testing.T) {
	tk, err := NewTokens(secret)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	rec := "5"
	c := Claims{User: "1", Form: "brume.orders", Field: "cover", Record: &rec, Temp: "0123456789abcdef0123456789abcdef.png",
		Mime: "image/png", Size: 42, Name: "封面.png", Expires: now.Add(time.Hour)}
	s, err := tk.Seal(c)
	if err != nil {
		t.Fatal(err)
	}
	got, err := tk.Open(s, now)
	if err != nil || got.User != "1" || got.Form != c.Form || got.Field != "cover" || got.Record == nil || *got.Record != "5" ||
		got.Temp != c.Temp || got.Mime != "image/png" || got.Size != 42 || got.Name != "封面.png" || !got.Expires.Equal(c.Expires) {
		t.Fatalf("open: %+v %v", got, err)
	}
	if _, err := tk.Open(s, now.Add(time.Hour)); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("expired token opened: %v", err)
	}
	// Two seals of the same claims differ (random nonce).
	if s2, _ := tk.Seal(c); s2 == s {
		t.Error("deterministic token")
	}
}

func TestTamperedTokenRejected(t *testing.T) {
	tk, _ := NewTokens(secret)
	now := time.Now()
	s, _ := tk.Seal(Claims{User: "1", Form: "f", Field: "cover", Temp: "0123456789abcdef0123456789abcdef.png", Expires: now.Add(time.Hour)})
	flip := []byte(s)
	i := len(flip) / 2
	if flip[i] == 'A' {
		flip[i] = 'B'
	} else {
		flip[i] = 'A'
	}
	other, _ := NewTokens([]byte("another-secret-another-secret-xx"))
	for name, bad := range map[string]string{
		"flipped": string(flip), "truncated": s[:len(s)-4], "empty": "", "garbage": "not a token!",
		"huge": strings.Repeat("A", 10000), "extended": s + "AAAA",
	} {
		if _, err := tk.Open(bad, now); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := other.Open(s, now); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("another secret opened it: %v", err)
	}
}

func TestTempReceiveClaimRelease(t *testing.T) {
	tmp := Temp{Dir: filepath.Join(t.TempDir(), "uploads")}
	part, size, err := tmp.Receive(strings.NewReader("hello"))
	if err != nil || size != 5 {
		t.Fatal(size, err)
	}
	f, err := tmp.OpenPart(part)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	name, err := tmp.Commit(part, "txt")
	if err != nil || !strings.HasSuffix(name, ".txt") || len(name) != 36 {
		t.Fatalf("commit %q %v", name, err)
	}
	if fi, err := os.Stat(tmp.Dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("temp dir mode %v %v", fi.Mode(), err)
	}
	if !tmp.Exists(name) {
		t.Fatal("committed file missing")
	}
	// Exactly one of many concurrent claims wins.
	var wins int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if tmp.Claim(name) == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wins != 1 || tmp.Exists(name) {
		t.Fatalf("wins %d, exists %v", wins, tmp.Exists(name))
	}
	if err := tmp.Release(name); err != nil || !tmp.Exists(name) {
		t.Fatalf("release %v", err)
	}
	if err := tmp.Claim(name); err != nil {
		t.Fatal(err)
	}
	rc, err := tmp.OpenClaimed(name)
	if err != nil {
		t.Fatal(err)
	}
	rc.Close()
	if err := tmp.RemoveClaimed(name); err != nil {
		t.Fatal(err)
	}
	if tmp.Exists(name) || tmp.Claim(name) == nil {
		t.Error("claimed file still there")
	}
	// Names that are not ours never reach the disk.
	for _, bad := range []string{"../x.png", "x.png", "0123456789abcdef0123456789abcdef.png/..", ""} {
		if tmp.Exists(bad) || tmp.Claim(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestTempClean(t *testing.T) {
	tmp := Temp{Dir: t.TempDir()}
	old := time.Now().Add(-25 * time.Hour)
	files := map[string]bool{ // name → removed by Clean when old
		"0123456789abcdef0123456789abcdef.png":       true,
		"0123456789abcdef0123456789abcdef.part":      true,
		"0123456789abcdef0123456789abcdee.pdf.claim": true,
		"keep.txt":                                 false,
		"0123456789abcdefg123456789abcdef.png":     false,
		"0123456789abcdef0123456789abcdef.png.bak": false,
		"0123456789abcdef0123456789abcde.png":      false,
	}
	for name := range files {
		p := filepath.Join(tmp.Dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	fresh, _, _ := tmp.Receive(strings.NewReader("new"))
	if err := tmp.Clean(time.Now(), 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	for name, removed := range files {
		_, err := os.Stat(filepath.Join(tmp.Dir, name))
		if gone := errors.Is(err, os.ErrNotExist); gone != removed {
			t.Errorf("%s: removed %v, want %v", name, gone, removed)
		}
	}
	if _, err := os.Stat(filepath.Join(tmp.Dir, fresh)); err != nil {
		t.Errorf("fresh file removed: %v", err)
	}
	// A missing directory is nothing to clean.
	if err := (Temp{Dir: filepath.Join(tmp.Dir, "none")}).Clean(time.Now(), time.Hour); err != nil {
		t.Error(err)
	}
}
