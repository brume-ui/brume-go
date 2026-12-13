package brume

import (
	"bytes"
	"image"
	"image/gif"
	"image/png"
	"log/slog"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/upload"
)

// urlStorage is a Local storage whose URLs are url.
type urlStorage struct {
	upload.Local
	url string
}

func (s urlStorage) URL(string) string { return s.url }

// newEditorEnv is a products Resource whose form is fields, over a Local storage served at
// /uploads; edit changes the Config first.
func newEditorEnv(t *testing.T, fields func(f *form.Form), edit func(*Config)) uploadEnv {
	t.Helper()
	e := uploadEnv{src: newMemSource(source.Record{"name": "A"}), store: t.TempDir(), temp: t.TempDir()}
	e.res = &productsResource{src: e.src, fields: fields}
	cfg := testConfig(admin)
	cfg.Authorizer = productAbilities
	cfg.Storage = upload.Local{Dir: e.store, BaseURL: "/uploads"}
	cfg.UploadTemp = e.temp
	cfg.RichText.Sanitize = richSanitize
	if edit != nil {
		edit(&cfg)
	}
	e.a = newTestAdmin(t, cfg)
	e.a.Resource("products", "商品", e.res, PermissionKey("products"))
	return e
}

// pngSized is a PNG of w×h.
func pngSized(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gifFile(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, image.NewGray(image.Rect(0, 0, 3, 2)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const uuidRe = `[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`

func TestEditorImageUpload(t *testing.T) {
	e := newEditorEnv(t, func(f *form.Form) {
		f.Text("name", "名稱")
		f.RichText("body", "內容")
		f.Markdown("notes", "備註").Images()
		f.RichText("own", "自訂").ImageDirectory("posts/images")
	}, nil)
	png := string(pngFile(t, 0))
	for _, c := range []struct{ target, field, dir string }{
		{"/admin/products/_brume/upload", "body", "brume/brume.products/editor"},
		{"/admin/products/1/_brume/upload", "body", "brume/brume.products/editor"},
		{"/admin/products/_brume/upload", "notes", "brume/brume.products/markdown"},
		{"/admin/products/1/_brume/upload", "own", "posts/images"},
	} {
		t.Run(c.field+" "+c.target, func(t *testing.T) {
			w := postUpload(e.a, c.target, part{name: "field", content: c.field}, part{name: "file", filename: "photo.png", content: png})
			if w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			body := jsonBody(t, w)
			contract.Assert(t, body, "RichTextImageResponse")
			url, _ := body["url"].(string)
			if !regexp.MustCompile(`^/uploads/` + regexp.QuoteMeta(c.dir) + `/` + uuidRe + `\.png$`).MatchString(url) {
				t.Errorf("url %q", url)
			}
			if body["name"] != "photo.png" || len(body) != 2 {
				t.Errorf("body %v", body)
			}
			if !e.stored(strings.TrimPrefix(url, "/uploads/")) {
				t.Errorf("%s not stored", url)
			}
		})
	}
	// No temp file, no token: the received part is gone.
	if files := e.storedFiles(t); len(files) != 4 {
		t.Errorf("stored %v", files)
	}
	if entries, _ := os.ReadDir(e.temp); len(entries) != 0 {
		t.Errorf("editor uploads left %d temp files", len(entries))
	}
}

func TestEditorImageRefusals(t *testing.T) {
	fields := func(f *form.Form) {
		f.Text("name", "名稱")
		f.RichText("body", "內容")
		f.RichText("pngOnly", "PNG").Accept("image/png")
		f.RichText("small", "小圖").MaxSize(2048)
		f.RichText("off", "關閉").WithoutImages()
		f.RichText("locked", "鎖定").ReadOnly()
		f.Markdown("md", "備註")
	}
	e := newEditorEnv(t, fields, nil)
	png := string(pngFile(t, 0))
	allTypes := "不支援這種檔案格式，請上傳 JPEG, PNG, GIF, WEBP。"
	field := func(name string) part { return part{name: "field", content: name} }
	file := func(name, content string) part { return part{name: "file", filename: name, content: content} }
	for _, c := range []struct {
		name  string
		parts []part
		key   string
		msg   string
	}{
		{"svg as png", []part{field("body"), file("x.png", `<svg xmlns="http://www.w3.org/2000/svg"/>`)}, "file", allTypes},
		{"html as jpg", []part{field("body"), file("x.jpg", "<!DOCTYPE html><script>alert(1)</script>")}, "file", allTypes},
		{"pdf as png", []part{field("body"), file("x.png", "%PDF-1.4\n")}, "file", allTypes},
		{"gif on png only", []part{field("pngOnly"), file("x.gif", string(gifFile(t)))}, "file", "不支援這種檔案格式，請上傳 PNG。"},
		{"truncated png", []part{field("body"), file("x.png", png[:20])}, "file", allTypes},
		{"images off", []part{field("off"), file("x.png", png)}, "file", "這個欄位未開放上傳圖片。"},
		{"markdown images off", []part{field("md"), file("x.png", png)}, "file", "這個欄位未開放上傳圖片。"},
		{"too large", []part{field("small"), file("x.png", string(pngFile(t, 2048*1024)))}, "file", "檔案超過 2 MB，請換一個較小的檔案。"},
		{"dimensions", []part{field("body"), file("x.png", string(pngSized(t, 12001, 1)))}, "file", "圖片任一邊超過 12000 像素。"},
		{"locked", []part{field("locked"), file("x.png", png)}, "field", "Invalid upload field."},
		{"no file", []part{field("body")}, "file", "file 為必填。"},
		{"rowContext", []part{field("body"), {name: "rowContext", content: `[{"path":"x","key":"1"}]`}, file("x.png", png)}, "rowContext", "Invalid options context."},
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
	if files := e.storedFiles(t); len(files) != 0 {
		t.Errorf("refused images stored: %v", files)
	}
	if entries, _ := os.ReadDir(e.temp); len(entries) != 0 {
		t.Errorf("refused uploads left %d temp files", len(entries))
	}

	// The client's name is display only: a PNG named ../../x.svg is stored as <uuid>.png.
	w := postUpload(e.a, "/admin/products/_brume/upload", field("body"), file("../../x.svg", png))
	body := jsonBody(t, w)
	url, _ := body["url"].(string)
	if w.Code != 200 || body["name"] != "x.svg" || !regexp.MustCompile(`^/uploads/brume/brume\.products/editor/`+uuidRe+`\.png$`).MatchString(url) {
		t.Errorf("renamed png: %d %v", w.Code, body)
	}
	// A blank, "." or ".." name answers "image"; spaces around a name are trimmed.
	for name, want := range map[string]string{" ": "image", "a/..": "image", `dir\.`: "image", "  cat.png ": "cat.png"} {
		w := postUpload(e.a, "/admin/products/_brume/upload", field("body"), file(name, png))
		if body := jsonBody(t, w); w.Code != 200 || body["name"] != want {
			t.Errorf("name %q: %d %v", name, w.Code, body)
		}
	}

	// The directory is checked at declaration.
	func() {
		defer func() {
			if r := recover(); r == nil || !strings.Contains(r.(string), "Editor image directory must be a relative path") {
				t.Errorf("ImageDirectory(../x) recovered %v", r)
			}
		}()
		form.New("x").RichText("x", "x").ImageDirectory("../x")
	}()
}

func TestEditorImageConfig(t *testing.T) {
	fields := func(f *form.Form) { f.RichText("body", "內容") }
	png := string(pngFile(t, 0))

	// A storage URL the page may not follow: the stored file is deleted again.
	e := newEditorEnv(t, fields, nil)
	e.a.uploads.Storage = urlStorage{Local: upload.Local{Dir: e.store}, url: "javascript:x"}
	w := postUpload(e.a, "/admin/products/_brume/upload", part{name: "field", content: "body"}, part{name: "file", filename: "x.png", content: png})
	if errs := errorsOf(t, w); w.Code != 422 || !reflect.DeepEqual(errs, map[string]any{"file": []any{"編輯器的上傳磁碟沒有公開網址，請聯絡管理員設定公開磁碟。"}}) {
		t.Errorf("no public url: %d %v", w.Code, errs)
	}
	if files := e.storedFiles(t); len(files) != 0 {
		t.Errorf("kept %v", files)
	}

	// MaxImageDimension lowers the limit.
	e = newEditorEnv(t, fields, func(c *Config) { c.MaxImageDimension = 100 })
	for size, code := range map[int]int{100: 200, 101: 422} {
		w := postUpload(e.a, "/admin/products/_brume/upload", part{name: "field", content: "body"}, part{name: "file", filename: "x.png", content: string(pngSized(t, 1, size))})
		if w.Code != code {
			t.Errorf("%d px: %d %s", size, w.Code, w.Body)
		}
		if code == 422 && !reflect.DeepEqual(errorsOf(t, w), map[string]any{"file": []any{"圖片任一邊超過 100 像素。"}}) {
			t.Errorf("%d px: %s", size, w.Body)
		}
	}
}

func TestEditorImageNeedsSanitizer(t *testing.T) {
	var logs bytes.Buffer
	e := newEditorEnv(t, func(f *form.Form) {
		f.Text("name", "名稱")
		f.RichText("body", "內容")
		f.Markdown("notes", "備註").Images()
	}, func(cfg *Config) {
		cfg.RichText.Sanitize = nil
		cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	})
	png := string(pngFile(t, 0))
	w := postUpload(e.a, "/admin/products/_brume/upload", part{name: "field", content: "body"}, part{name: "file", filename: "a.png", content: png})
	if w.Code != 500 || !strings.Contains(logs.String(), "brume: RichText fields need Config.RichText.Sanitize") {
		t.Fatalf("%d %s | %s", w.Code, w.Body, logs.String())
	}
	contract.Assert(t, jsonBody(t, w), "ErrorResponse")
	if files := e.storedFiles(t); len(files) != 0 {
		t.Errorf("stored %v", files)
	}
	// Markdown needs no sanitiser.
	w = postUpload(e.a, "/admin/products/_brume/upload", part{name: "field", content: "notes"}, part{name: "file", filename: "a.png", content: png})
	if w.Code != 200 {
		t.Errorf("markdown: %d %s", w.Code, w.Body)
	}
}
