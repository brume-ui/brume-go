package brume

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/upload"
)

// productsResource is a Resource with upload fields over src; fields replaces the default form.
type productsResource struct {
	src    *memSource
	fields func(f *form.Form)
}

func (p *productsResource) Source(*http.Request) source.DataSource { return p.src }

func (p *productsResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("name", "名稱")
	g.Deletable()
	return nil
}

func (p *productsResource) Form(_ *http.Request, f *form.Form) error {
	if p.fields != nil {
		p.fields(f)
		return nil
	}
	f.Text("name", "名稱")
	f.Image("cover", "封面")
	f.File("doc", "文件").MaxSize(1)
	f.Image("locked", "鎖定").ReadOnly()
	return nil
}

var productAbilities = abilities{"products.view": true, "products.create": true, "products.update": true, "products.delete": true}

// uploadEnv is an Admin with a products Resource, a Local storage and a temp dir.
type uploadEnv struct {
	a     *Admin
	src   *memSource
	res   *productsResource
	store string
	temp  string
}

func newUploadEnv(t *testing.T, user auth.User, authz auth.Authorizer, rows ...source.Record) uploadEnv {
	t.Helper()
	e := uploadEnv{src: newMemSource(rows...), store: t.TempDir(), temp: t.TempDir()}
	e.res = &productsResource{src: e.src}
	cfg := testConfig(user)
	cfg.Authorizer = authz
	cfg.Storage = upload.Local{Dir: e.store, BaseURL: "/storage"}
	cfg.UploadTemp = e.temp
	e.a = newTestAdmin(t, cfg)
	e.a.Resource("products", "商品", e.res, PermissionKey("products"))
	return e
}

func (e uploadEnv) stored(path string) bool {
	_, err := os.Stat(filepath.Join(e.store, filepath.FromSlash(path)))
	return err == nil
}

// storedFiles lists every file under the storage directory.
func (e uploadEnv) storedFiles(t *testing.T) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(e.store, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(e.store, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out
}

func pngFile(t *testing.T, pad int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 3, 3))); err != nil {
		t.Fatal(err)
	}
	return append(buf.Bytes(), make([]byte, pad)...)
}

// part is one multipart part; a file when filename is set.
type part struct{ name, filename, content string }

func multipartBody(parts ...part) (string, []byte) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, p := range parts {
		if p.filename != "" {
			w, _ := mw.CreateFormFile(p.name, p.filename)
			_, _ = w.Write([]byte(p.content))
		} else {
			_ = mw.WriteField(p.name, p.content)
		}
	}
	_ = mw.Close()
	return mw.FormDataContentType(), buf.Bytes()
}

var uploadHdr = map[string]string{"Accept": "application/json", "X-Requested-With": "XMLHttpRequest"}

// postUpload sends a multipart upload with the session's XSRF header.
func postUpload(a *Admin, target string, parts ...part) *httptest.ResponseRecorder {
	ct, body := multipartBody(parts...)
	return withTokenBody(a, "POST", target, string(body), map[string]string{
		"Content-Type": ct, "Accept": "application/json", "X-Requested-With": "XMLHttpRequest",
	})
}

func uploadPNG(t *testing.T, a *Admin, target, field string) map[string]any {
	t.Helper()
	w := postUpload(a, target, part{name: "field", content: field}, part{name: "file", filename: "photo.png", content: string(pngFile(t, 0))})
	if w.Code != 200 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	body := jsonBody(t, w)
	contract.Assert(t, body, "UploadTempResponse")
	return body
}

func errorsOf(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	body := jsonBody(t, w)
	contract.Assert(t, body, "ErrorResponse")
	errs, _ := body["errors"].(map[string]any)
	return errs
}

func TestUploadEndpointChecks(t *testing.T) {
	e := newUploadEnv(t, admin, productAbilities, source.Record{"name": "A"})
	png := string(pngFile(t, 0))
	cover := part{name: "field", content: "cover"}
	pngPart := part{name: "file", filename: "photo.png", content: png}
	for _, c := range []struct {
		name  string
		parts []part
		key   string
		msg   string
	}{
		{"bad rowContext json", []part{{name: "rowContext", content: "{bad"}, cover, pngPart}, "rowContext", "Invalid upload context."},
		{"rowContext object", []part{{name: "rowContext", content: "{}"}, cover, pngPart}, "rowContext", "Invalid upload context."},
		{"rowContext too long", []part{{name: "rowContext", content: "[" + strings.Repeat(" ", 65536) + "]"}, cover, pngPart}, "rowContext", "Invalid upload context."},
		{"bad ancestorSources json", []part{{name: "ancestorSources", content: "x"}, cover, pngPart}, "ancestorSources", "Invalid upload context."},
		{"ancestorSources object", []part{{name: "ancestorSources", content: "{}"}, cover, pngPart}, "rowContext", "Invalid upload context."},
		{"no field", []part{pngPart}, "field", "Invalid upload field."},
		{"unknown field", []part{{name: "field", content: "nope"}, {name: "rowContext", content: `[{"path":"x","key":"1"}]`}, pngPart}, "field", "Invalid upload field."},
		{"not an upload", []part{{name: "field", content: "name"}, pngPart}, "field", "Invalid upload field."},
		{"read-only", []part{{name: "field", content: "locked"}, pngPart}, "field", "Invalid upload field."},
		{"rowContext without repeaters", []part{cover, {name: "rowContext", content: `[{"path":"x","key":"1"}]`}, pngPart}, "rowContext", "Invalid options context."},
		{"ancestorSources unused", []part{cover, {name: "ancestorSources", content: `[{"field":"x"}]`}, pngPart}, "ancestorSources", "Invalid options context."},
		{"no file", []part{cover}, "file", "file 為必填。"},
		{"empty file name", []part{cover, {name: "file", filename: "", content: png}}, "file", "file 為必填。"},
		{"file as text", []part{cover, {name: "file", content: png}}, "file", "file 為必填。"},
		{"too large", []part{{name: "field", content: "doc"}, {name: "file", filename: "a.txt", content: strings.Repeat("a", 1025)}}, "file", "檔案超過 1 KB，請換一個較小的檔案。"},
		{"html as png", []part{cover, {name: "file", filename: "x.png", content: "<!DOCTYPE html><script>alert(1)</script>"}}, "file", "Unsupported file type."},
		{"svg as png", []part{cover, {name: "file", filename: "x.png", content: `<svg xmlns="http://www.w3.org/2000/svg"/>`}}, "file", "Unsupported file type."},
		{"svg as file", []part{{name: "field", content: "doc"}, {name: "file", filename: "x.svg", content: `<svg xmlns="http://www.w3.org/2000/svg"/>`}}, "file", "Unsupported file type."},
		{"pdf on image", []part{cover, {name: "file", filename: "x.png", content: "%PDF-1.4\n"}}, "file", "Unsupported file type."},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := postUpload(e.a, "/admin/products/_brume/upload", c.parts...)
			if w.Code != 422 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if errs := errorsOf(t, w); !reflect.DeepEqual(errs, map[string]any{c.key: []any{c.msg}}) {
				t.Errorf("errors %v", errs)
			}
		})
	}
	if entries, _ := os.ReadDir(e.temp); len(entries) != 0 {
		t.Errorf("refused uploads left %d temp files", len(entries))
	}

	// A CSV is a text/plain .txt on a file field; the record upload works on update.
	w := postUpload(e.a, "/admin/products/1/_brume/upload", part{name: "field", content: "doc"}, part{name: "file", filename: "a.csv", content: "a,b\n1,2\n"})
	if body := jsonBody(t, w); w.Code != 200 || body["mime"] != "text/plain" || body["name"] != "a.csv" || body["previewUrl"] != nil {
		t.Errorf("csv: %d %v", w.Code, body)
	}

	// Success: the sniffed type, the client's base name, a preview and the expiry in UTC.
	before := time.Now()
	w = postUpload(e.a, "/admin/products/_brume/upload", cover, part{name: "file", filename: `..\..\dir/../evil.png`, content: png})
	body := jsonBody(t, w)
	contract.Assert(t, body, "UploadTempResponse")
	token, _ := body["token"].(string)
	if w.Code != 200 || body["name"] != "evil.png" || body["size"] != float64(len(png)) || body["mime"] != "image/png" ||
		body["previewUrl"] != "/admin/_brume/uploads/"+token {
		t.Errorf("success: %d %v", w.Code, body)
	}
	exp, err := time.Parse(time.RFC3339, body["expiresAt"].(string))
	if err != nil || !strings.HasSuffix(body["expiresAt"].(string), "Z") || exp.Before(before.Add(24*time.Hour-time.Minute)) || exp.After(time.Now().Add(24*time.Hour)) {
		t.Errorf("expiresAt %v %v", body["expiresAt"], err)
	}
	for _, en := range mustReadDir(t, e.temp) {
		if strings.Contains(en, "evil") || !strings.HasSuffix(en, ".png") && !strings.HasSuffix(en, ".txt") {
			t.Errorf("temp name %q", en)
		}
	}
}

func mustReadDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, en := range entries {
		out = append(out, en.Name())
	}
	return out
}

func TestUploadEndpointGuards(t *testing.T) {
	png := string(pngFile(t, 0))
	parts := []part{{name: "field", content: "cover"}, {name: "file", filename: "a.png", content: png}}
	check := func(name string, w *httptest.ResponseRecorder, status int, msg string) {
		t.Helper()
		body := jsonBody(t, w)
		contract.Assert(t, body, "ErrorResponse")
		if w.Code != status || body["message"] != msg {
			t.Errorf("%s: %d %v", name, w.Code, body)
		}
	}
	// CSRF comes from the header only: a multipart _token is not read.
	e := newUploadEnv(t, admin, productAbilities, source.Record{"name": "A"})
	first := do(e.a, "GET", "/admin", nil)
	var token string
	for _, c := range first.Result().Cookies() {
		if c.Name == "XSRF-TOKEN" {
			token = c.Value
		}
	}
	ct, body := multipartBody(append([]part{{name: "_token", content: token}}, parts...)...)
	r := httptest.NewRequest("POST", "/admin/products/_brume/upload", bytes.NewReader(body))
	for _, c := range first.Result().Cookies() {
		r.AddCookie(c)
	}
	r.Header.Set("Content-Type", ct)
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	e.a.ServeHTTP(w, r)
	check("csrf", w, 419, "頁面已過期，請重新整理後再試一次。")

	check("guest", postUpload(newUploadEnv(t, nil, productAbilities).a, "/admin/products/_brume/upload", parts...), 401, "登入已逾時，請重新登入。")
	forbidden := "你沒有權限使用這個功能"
	check("view only", postUpload(newUploadEnv(t, admin, abilities{"products.view": true}, source.Record{}).a, "/admin/products/_brume/upload", parts...), 403, forbidden)
	check("create upload without create", postUpload(newUploadEnv(t, admin, abilities{"products.view": true, "products.update": true}).a, "/admin/products/_brume/upload", parts...), 403, forbidden)
	check("record upload without update", postUpload(newUploadEnv(t, admin, abilities{"products.view": true, "products.create": true}, source.Record{}).a, "/admin/products/1/_brume/upload", parts...), 403, forbidden)
	notFound := "網址可能打錯了，或這個頁面已經移除。"
	check("missing record", postUpload(e.a, "/admin/products/9/_brume/upload", parts...), 404, notFound)
	check("bad record id", postUpload(e.a, "/admin/products/x/_brume/upload", parts...), 404, notFound)
	nc := newUploadEnv(t, admin, productAbilities)
	nc.a.Resource("closed", "封存", noCreateProducts{nc.res}, PermissionKey("products"))
	check("not creatable", postUpload(nc.a, "/admin/closed/_brume/upload", parts...), 404, notFound)
	if w := withToken(e.a, "GET", "/admin/products/_brume/upload", uploadHdr); w.Code != 405 || w.Header().Get("Allow") != "POST" {
		t.Errorf("GET: %d %v", w.Code, w.Header())
	}

	// Without Config.Storage an upload is a 500.
	cfg := testConfig(admin)
	cfg.UploadTemp = t.TempDir()
	a := newTestAdmin(t, cfg)
	a.Resource("products", "商品", &productsResource{src: newMemSource()})
	if w := postUpload(a, "/admin/products/_brume/upload", parts...); w.Code != 500 {
		t.Errorf("no storage: %d %s", w.Code, w.Body)
	}

	// 60 uploads a minute per user and route.
	th := newUploadEnv(t, admin, productAbilities, source.Record{})
	for i := range 60 {
		if w := postUpload(th.a, "/admin/products/_brume/upload", parts...); w.Code != 200 {
			t.Fatalf("upload %d: %d", i, w.Code)
		}
	}
	w = postUpload(th.a, "/admin/products/_brume/upload", parts...)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Errorf("61st: %d %v", w.Code, w.Header())
	}
	if w := postUpload(th.a, "/admin/products/1/_brume/upload", parts...); w.Code != 200 {
		t.Errorf("another route is throttled apart: %d", w.Code)
	}
}

type noCreateProducts struct{ *productsResource }

func (noCreateProducts) Creatable(*http.Request) bool { return false }

// countingReader counts what the server read of the body.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func TestUploadBodyCap(t *testing.T) {
	e := newUploadEnv(t, admin, productAbilities)
	e.res.fields = func(f *form.Form) { f.File("doc", "文件").MaxSize(1) }
	limit := int64(1024 + 1<<20)
	ct, body := multipartBody(part{name: "field", content: "doc"}, part{name: "file", filename: "big.txt", content: strings.Repeat("a", 3<<20)})
	send := func(length int64) (*httptest.ResponseRecorder, *countingReader) {
		first := do(e.a, "GET", "/admin", nil)
		cr := &countingReader{r: bytes.NewReader(body)}
		r := httptest.NewRequest("POST", "/admin/products/_brume/upload", cr)
		r.ContentLength = length
		for _, c := range first.Result().Cookies() {
			r.AddCookie(c)
			if c.Name == "XSRF-TOKEN" {
				r.Header.Set("X-XSRF-TOKEN", c.Value)
			}
		}
		r.Header.Set("Content-Type", ct)
		r.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		e.a.ServeHTTP(w, r)
		return w, cr
	}
	// An unknown length is read up to the cap, then refused.
	w, cr := send(-1)
	if w.Code != 413 || cr.n > limit+64<<10 {
		t.Errorf("streamed: %d after %d bytes (cap %d)", w.Code, cr.n, limit)
	}
	contract.Assert(t, jsonBody(t, w), "ErrorResponse")
	// A declared length over the cap is refused unread.
	w, cr = send(int64(len(body)))
	if w.Code != 413 || cr.n != 0 {
		t.Errorf("declared: %d after %d bytes", w.Code, cr.n)
	}
	if entries, _ := os.ReadDir(e.temp); len(entries) != 0 {
		t.Errorf("%d temp files left", len(entries))
	}

	// The cap follows the largest maxSize: 9 MiB passes the global 8 MiB body limit.
	e.res.fields = func(f *form.Form) { f.Image("cover", "封面") }
	w = postUpload(e.a, "/admin/products/_brume/upload", part{name: "field", content: "cover"}, part{name: "file", filename: "big.png", content: string(pngFile(t, 9<<20))})
	if w.Code != 200 {
		t.Errorf("9 MiB image: %d %s", w.Code, w.Body)
	}
}

func TestPreviewHeaders(t *testing.T) {
	e := newUploadEnv(t, admin, productAbilities)
	img := pngFile(t, 0)
	up := uploadPNG(t, e.a, "/admin/products/_brume/upload", "cover")
	preview := up["previewUrl"].(string)
	w := do(e.a, "GET", preview, nil)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), img) {
		t.Fatalf("preview: %d", w.Code)
	}
	for k, v := range map[string]string{
		"Content-Type": "image/png", "X-Content-Type-Options": "nosniff",
		"Content-Security-Policy": "default-src 'none'", "Content-Disposition": "inline",
	} {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if w := do(e.a, "HEAD", preview, nil); w.Code != 200 {
		t.Errorf("HEAD %d", w.Code)
	}
	if w := withToken(e.a, "POST", preview, uploadHdr); w.Code != 405 {
		t.Errorf("POST %d", w.Code)
	}

	// Another user, a guest, a tampered or unknown token, a non-image, an expired token: 404 (or 401).
	other := testUser{id: "2", name: "other", login: "other"}
	cfg := testConfig(other)
	cfg.Storage, cfg.UploadTemp = upload.Local{Dir: e.store, BaseURL: "/storage"}, e.temp
	b := newTestAdmin(t, cfg)
	if w := do(b, "GET", preview, nil); w.Code != 404 {
		t.Errorf("other user: %d", w.Code)
	}
	if w := do(newUploadEnv(t, nil, productAbilities).a, "GET", preview, uploadHdr); w.Code != 401 {
		t.Errorf("guest: %d", w.Code)
	}
	tok := up["token"].(string)
	for _, bad := range []string{tok[:len(tok)-2] + "AA", "nope", strings.Repeat("A", 5000)} {
		if w := do(e.a, "GET", "/admin/_brume/uploads/"+bad, nil); w.Code != 404 {
			t.Errorf("bad token: %d", w.Code)
		}
	}
	doc := postUpload(e.a, "/admin/products/_brume/upload", part{name: "field", content: "doc"}, part{name: "file", filename: "a.pdf", content: "%PDF-1.4\n"})
	docTok := jsonBody(t, doc)["token"].(string)
	if w := do(e.a, "GET", "/admin/_brume/uploads/"+docTok, nil); w.Code != 404 {
		t.Errorf("pdf preview: %d", w.Code)
	}
	e.a.uploads.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if w := do(e.a, "GET", preview, nil); w.Code != 404 {
		t.Errorf("expired: %d", w.Code)
	}
}

func TestUploadSaveFlow(t *testing.T) {
	e := newUploadEnv(t, admin, productAbilities)
	up := uploadPNG(t, e.a, "/admin/products/_brume/upload", "cover")
	tok := up["token"].(string)
	w := withTokenBody(e.a, "POST", "/admin/products", saveBody(map[string]any{"name": "A", "cover": map[string]any{"token": tok}}), formHdr)
	if w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	path, _ := e.src.row(1)["cover"].(string)
	if !strings.HasPrefix(path, "brume/brume.products/") || !strings.HasSuffix(path, ".png") || !e.stored(path) {
		t.Fatalf("stored %q", path)
	}
	if left := mustReadDir(t, e.temp); len(left) != 0 {
		t.Errorf("temp left %v", left)
	}
	// The edit form shows {path, url}.
	pg := jsonBody(t, do(e.a, "GET", "/admin/products/1/edit", formHdr))["page"].(map[string]any)
	value := pg["values"].(map[string]any)["cover"]
	contract.Assert(t, value, "UploadValue")
	if !reflect.DeepEqual(value, map[string]any{"path": path, "url": "/storage/" + path}) {
		t.Errorf("value %v", value)
	}
	// The token was used up.
	w = withTokenBody(e.a, "POST", "/admin/products", saveBody(map[string]any{"name": "B", "cover": map[string]any{"token": tok}}), formHdr)
	if errs := errorsOf(t, w); w.Code != 422 || !reflect.DeepEqual(errs, map[string]any{"cover": []any{"這個檔案不屬於這筆資料，請重新上傳。"}}) {
		t.Errorf("replay: %d %v", w.Code, errs)
	}
	// A create token does not fit the edit form; the kept path does.
	tok2 := uploadPNG(t, e.a, "/admin/products/_brume/upload", "cover")["token"].(string)
	w = withTokenBody(e.a, "PUT", "/admin/products/1", saveBody(map[string]any{"name": "A", "cover": map[string]any{"token": tok2}}), formHdr)
	if w.Code != 422 {
		t.Errorf("create token on edit: %d %s", w.Code, w.Body)
	}
	w = withTokenBody(e.a, "PUT", "/admin/products/1", saveBody(map[string]any{"name": "A2", "cover": value}), formHdr)
	if w.Code != 200 || e.src.row(1)["cover"] != path || !e.stored(path) {
		t.Errorf("kept: %d %v", w.Code, e.src.row(1))
	}
}

func TestArchiveRollbackKeepsOldFile(t *testing.T) {
	e := newUploadEnv(t, admin, productAbilities, source.Record{"name": "A", "cover": "brume/brume.products/old.png"})
	if err := e.a.cfg.Storage.Put(context.Background(), "brume/brume.products/old.png", strings.NewReader("old")); err != nil {
		t.Fatal(err)
	}
	fail := true
	e.res.fields = func(f *form.Form) {
		f.Text("name", "名稱")
		f.Image("cover", "封面")
		f.Saved(func(context.Context, source.Record) (*bpage.Feedback, error) {
			if fail {
				return nil, errors.New("saved hook failed")
			}
			return nil, nil
		})
	}
	tok := uploadPNG(t, e.a, "/admin/products/1/_brume/upload", "cover")["token"].(string)
	save := saveBody(map[string]any{"name": "A", "cover": map[string]any{"token": tok}})
	if w := withTokenBody(e.a, "PUT", "/admin/products/1", save, formHdr); w.Code != 500 {
		t.Fatalf("failing save: %d %s", w.Code, w.Body)
	}
	if got := e.storedFiles(t); !reflect.DeepEqual(got, []string{"brume/brume.products/old.png"}) || e.src.row(1)["cover"] != "brume/brume.products/old.png" {
		t.Errorf("after rollback: files %v, row %v", got, e.src.row(1))
	}
	fail = false
	if w := withTokenBody(e.a, "PUT", "/admin/products/1", save, formHdr); w.Code != 200 {
		t.Fatalf("retry with the same token: %d %s", w.Code, w.Body)
	}
	newPath := e.src.row(1)["cover"].(string)
	if got := e.storedFiles(t); !reflect.DeepEqual(got, []string{newPath}) {
		t.Errorf("after commit: %v (row %s)", got, newPath)
	}
}

func TestDeleteRecordRemovesFilesAfterCommit(t *testing.T) {
	e := newUploadEnv(t, admin, productAbilities,
		source.Record{"name": "A", "cover": "brume/brume.products/a.png", "locked": "brume/brume.products/l.png"},
		source.Record{"name": "B", "cover": "brume/brume.products/b.png"})
	for _, p := range []string{"brume/brume.products/a.png", "brume/brume.products/l.png", "brume/brume.products/b.png"} {
		if err := e.a.cfg.Storage.Put(context.Background(), p, strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
	}
	var seenInTx []bool
	e.res.fields = func(f *form.Form) {
		f.Text("name", "名稱")
		f.Image("cover", "封面")
		f.Image("locked", "鎖定").ReadOnly()
		f.Deleting(func(_ context.Context, rec source.Record) (*bpage.Feedback, error) {
			if rec["name"] == "B" {
				return bpage.Toast("error", "B 不能刪"), nil
			}
			return nil, nil
		})
		f.Deleted(func(context.Context, source.Record) error {
			seenInTx = append(seenInTx, e.stored("brume/brume.products/a.png"))
			return nil
		})
	}
	// B refuses: A's delete rolls back and its files stay.
	w := withTokenBody(e.a, "POST", "/admin/products/_brume/actions/delete", `{"target":"batch","ids":[1,2]}`, formHdr)
	if w.Code != 200 || len(e.storedFiles(t)) != 3 {
		t.Fatalf("refused: %d %v", w.Code, e.storedFiles(t))
	}
	w = withTokenBody(e.a, "POST", "/admin/products/_brume/actions/delete", `{"target":"row","ids":[1]}`, formHdr)
	if w.Code != 200 || e.src.row(1) != nil {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if got := e.storedFiles(t); !reflect.DeepEqual(got, []string{"brume/brume.products/b.png"}) {
		t.Errorf("files %v", got)
	}
	if !reflect.DeepEqual(seenInTx, []bool{true, true}) {
		t.Errorf("files deleted before the commit: %v", seenInTx)
	}
}

func TestCleanUploads(t *testing.T) {
	e := newUploadEnv(t, admin, productAbilities)
	old := time.Now().Add(-25 * time.Hour)
	write := func(name string, mtime time.Time) {
		p := filepath.Join(e.temp, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	hex := func(c string) string { return strings.Repeat(c, 32) }
	write(hex("a")+".png", old)
	write(hex("b")+".pdf.claim", old)
	write(hex("c")+".png", time.Now())
	write("host-file.png", old)
	if err := e.a.CleanUploads(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := mustReadDir(t, e.temp); !reflect.DeepEqual(got, []string{hex("c") + ".png", "host-file.png"}) {
		t.Errorf("after clean %v", got)
	}

	// An upload request sweeps at most once an hour.
	write(hex("d")+".png", old)
	uploadPNG(t, e.a, "/admin/products/_brume/upload", "cover")
	if _, err := os.Stat(filepath.Join(e.temp, hex("d")+".png")); !errors.Is(err, os.ErrNotExist) {
		t.Error("first upload did not sweep")
	}
	write(hex("e")+".png", old)
	uploadPNG(t, e.a, "/admin/products/_brume/upload", "cover")
	if _, err := os.Stat(filepath.Join(e.temp, hex("e")+".png")); err != nil {
		t.Error("second upload swept again within the hour")
	}
}

func TestUploadConfigDefaults(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	if a.uploads.TTL != 24*time.Hour || !strings.HasPrefix(filepath.Base(a.uploads.Temp.Dir), "brume-uploads-") {
		t.Errorf("defaults %v %q", a.uploads.TTL, a.uploads.Temp.Dir)
	}
	cfg := testConfig(admin)
	cfg.UploadTTL = -time.Second
	if _, err := New(cfg); err == nil {
		t.Error("negative UploadTTL accepted")
	}
}
