package form

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/internal/txhook"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/upload"
)

type archiveUser string

func (u archiveUser) ID() string        { return string(u) }
func (u archiveUser) Name() string      { return string(u) }
func (u archiveUser) Login() string     { return string(u) }
func (u archiveUser) AvatarURL() string { return "" }

var archiveNow = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

// uploadKit is an Uploads over two temp directories, with a fixed clock.
type uploadKit struct {
	*upload.Uploads
	store string // the Local storage directory
}

func newUploadKit(t *testing.T) uploadKit {
	t.Helper()
	tokens, err := upload.NewTokens([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	store := t.TempDir()
	return uploadKit{
		Uploads: &upload.Uploads{
			Storage: upload.Local{Dir: store, BaseURL: "/storage"},
			Temp:    upload.Temp{Dir: t.TempDir()},
			Tokens:  tokens, TTL: time.Hour, Now: func() time.Time { return archiveNow },
		},
		store: store,
	}
}

// stage puts content in the temp directory as an upload with ext and returns its token for c
// (Temp, Expires and Mime are filled in) and its temp name.
func (k uploadKit) stage(t *testing.T, content, ext string, c upload.Claims) (token, name string) {
	t.Helper()
	part, size, err := k.Temp.Receive(strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	if name, err = k.Temp.Commit(part, ext); err != nil {
		t.Fatal(err)
	}
	c.Temp, c.Size = name, size
	if c.Expires.IsZero() {
		c.Expires = archiveNow.Add(time.Hour)
	}
	if token, err = k.Tokens.Seal(c); err != nil {
		t.Fatal(err)
	}
	return token, name
}

func (k uploadKit) stored(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(k.store, filepath.FromSlash(path)))
	return err == nil
}

func (k uploadKit) put(t *testing.T, path string) {
	t.Helper()
	if err := k.Storage.Put(context.Background(), path, strings.NewReader("old")); err != nil {
		t.Fatal(err)
	}
}

func ptrTo(s string) *string { return &s }

// productForm is a form with a single image and a multiple file, for rec (nil on create).
func productForm(rec source.Record) *Form {
	f := New("商品").ForRecord(rec)
	f.Image("cover", "封面")
	f.MultipleFile("files", "附件").MaxFiles(3)
	return f
}

func archiveEnv(k uploadKit, recordKey string) Env {
	return Env{Locale: "en", User: archiveUser("1"), FormID: "brume.products", Uploads: k.Uploads, RecordKey: recordKey, SubmitURL: "/admin/products"}
}

// archive runs Archive and Fill in one txhook transaction that fails with fail (nil commits).
func archive(f *Form, env Env, clean map[string]any, fail error) (source.Record, error) {
	var cols source.Record
	err := txhook.InTx(context.Background(), nil, func(ctx context.Context) error {
		if err := f.Archive(ctx, env, clean); err != nil {
			return err
		}
		var err error
		if cols, err = f.Fill(clean); err != nil {
			return err
		}
		return fail
	})
	return cols, err
}

var finalPath = regexp.MustCompile(`^brume/brume\.products/[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\.(png|pdf)$`)

func foreign(t *testing.T, err error, key string) {
	t.Helper()
	var v *page.ValidationError
	want := "This file does not belong to this record. Please upload it again."
	if !errors.As(err, &v) || !reflect.DeepEqual(v.Errors, map[string][]string{key: {want}}) {
		t.Errorf("want foreign_upload at %s, got %v", key, err)
	}
}

func TestArchiveCreateStoresFiles(t *testing.T) {
	k := newUploadKit(t)
	c := upload.Claims{User: "1", Form: "brume.products", Field: "cover", Mime: "image/png", Name: "a.png"}
	cover, coverTemp := k.stage(t, "png", "png", c)
	c.Field = "files"
	doc, docTemp := k.stage(t, "pdf", "pdf", c)
	clean := map[string]any{"cover": map[string]any{"token": cover}, "files": []any{map[string]any{"token": doc}}}
	cols, err := archive(productForm(nil), archiveEnv(k, ""), clean, nil)
	if err != nil {
		t.Fatal(err)
	}
	path, _ := cols["cover"].(string)
	if !finalPath.MatchString(path) || !k.stored(t, path) {
		t.Errorf("cover %#v", cols["cover"])
	}
	var files []string
	if s, ok := cols["files"].(string); !ok || json.Unmarshal([]byte(s), &files) != nil || len(files) != 1 || !finalPath.MatchString(files[0]) || !k.stored(t, files[0]) {
		t.Errorf("files %#v", cols["files"])
	}
	// The temp files are gone after the commit, and the tokens with them.
	for _, name := range []string{coverTemp, docTemp} {
		if k.Temp.Exists(name) || k.Temp.Claim(name) == nil {
			t.Errorf("temp %s left", name)
		}
	}
	_, err = archive(productForm(nil), archiveEnv(k, ""), map[string]any{"cover": map[string]any{"token": cover}}, nil)
	foreign(t, err, "cover")
}

func TestTokenBindsUserFormFieldRecord(t *testing.T) {
	k := newUploadKit(t)
	rec := source.Record{"id": int64(5), "cover": nil}
	good := upload.Claims{User: "1", Form: "brume.products", Field: "cover", Record: ptrTo("5"), Mime: "image/png"}
	for name, mutate := range map[string]func(c *upload.Claims){
		"other user":    func(c *upload.Claims) { c.User = "2" },
		"other form":    func(c *upload.Claims) { c.Form = "brume.orders" },
		"other field":   func(c *upload.Claims) { c.Field = "files" },
		"other record":  func(c *upload.Claims) { c.Record = ptrTo("6") },
		"create token":  func(c *upload.Claims) { c.Record = nil },
		"expired":       func(c *upload.Claims) { c.Expires = archiveNow },
		"record \"5 \"": func(c *upload.Claims) { c.Record = ptrTo("5 ") },
		"bad temp name": func(c *upload.Claims) { c.Temp = "../../etc/passwd" },
	} {
		c := good
		mutate(&c)
		tok, tempName := k.stage(t, "x", "png", c)
		if name == "bad temp name" {
			c.Temp, c.Expires = "../../etc/passwd", archiveNow.Add(time.Hour)
			tok, _ = k.Tokens.Seal(c)
		}
		_, err := archive(productForm(rec), archiveEnv(k, "5"), map[string]any{"cover": map[string]any{"token": tok}}, nil)
		foreign(t, err, "cover")
		if !k.Temp.Exists(tempName) {
			t.Errorf("%s: the temp file moved", name)
		}
	}
	// An edit token is refused on the create form.
	tok, _ := k.stage(t, "x", "png", good)
	_, err := archive(productForm(nil), archiveEnv(k, ""), map[string]any{"cover": map[string]any{"token": tok}}, nil)
	foreign(t, err, "cover")
	// The same token on its own record is accepted.
	if _, err := archive(productForm(rec), archiveEnv(k, "5"), map[string]any{"cover": map[string]any{"token": tok}}, nil); err != nil {
		t.Errorf("own record: %v", err)
	}
	// Without a signed-in user no token is accepted.
	tok, _ = k.stage(t, "x", "png", good)
	env := archiveEnv(k, "5")
	env.User = nil
	_, err = archive(productForm(rec), env, map[string]any{"cover": map[string]any{"token": tok}}, nil)
	foreign(t, err, "cover")
}

func TestTamperedTokenRejected(t *testing.T) {
	k := newUploadKit(t)
	tok, name := k.stage(t, "x", "png", upload.Claims{User: "1", Form: "brume.products", Field: "cover"})
	b := []byte(tok)
	b[len(b)/2] ^= 1
	for _, bad := range []any{string(b), tok + "x", "", 42, nil} {
		_, err := archive(productForm(nil), archiveEnv(k, ""), map[string]any{"cover": map[string]any{"token": bad}}, nil)
		foreign(t, err, "cover")
	}
	if !k.Temp.Exists(name) {
		t.Error("temp file moved")
	}
}

func TestArchiveItemShapes(t *testing.T) {
	k := newUploadKit(t)
	rec := source.Record{"id": int64(5), "cover": "brume/brume.products/old.png", "files": `["brume/brume.products/a.pdf","brume/brume.products/b.pdf"]`}
	k.put(t, "brume/brume.products/old.png")
	k.put(t, "brume/brume.products/a.pdf")
	k.put(t, "brume/brume.products/b.pdf")
	c := upload.Claims{User: "1", Form: "brume.products", Field: "files", Record: ptrTo("5")}
	tok, _ := k.stage(t, "x", "pdf", c)
	missing, missingName := k.stage(t, "x", "pdf", c)
	if err := os.Remove(filepath.Join(k.Temp.Dir, missingName)); err != nil {
		t.Fatal(err)
	}
	for key, clean := range map[string]map[string]any{
		"cover":   {"cover": map[string]any{"token": tok, "path": "brume/brume.products/old.png"}},
		"cover#":  {"cover": map[string]any{}},
		"cover##": {"cover": []any{}},
		"cover%":  {"cover": map[string]any{"path": "brume/brume.products/other.png", "url": "/x"}},
		"cover%%": {"cover": map[string]any{"path": "../brume/brume.products/old.png"}},
		"files":   {"files": map[string]any{"0": map[string]any{"path": "brume/brume.products/a.pdf"}}},
		"files#":  {"files": []any{map[string]any{"token": tok}, map[string]any{"token": tok}, map[string]any{"token": tok}, map[string]any{"token": tok}}},
		"files.1": {"files": []any{map[string]any{"token": tok}, map[string]any{"token": tok}}},
		"files.0": {"files": []any{"brume/brume.products/a.pdf"}},
		"files.2": {"files": []any{map[string]any{"path": "brume/brume.products/a.pdf"}, map[string]any{"path": "brume/brume.products/b.pdf"}, map[string]any{"token": missing}}},
	} {
		_, err := archive(productForm(rec), archiveEnv(k, "5"), clean, nil)
		foreign(t, err, strings.TrimRight(key, "#%"))
	}
	for _, p := range []string{"brume/brume.products/old.png", "brume/brume.products/a.pdf", "brume/brume.products/b.pdf"} {
		if !k.stored(t, p) {
			t.Errorf("%s deleted by a refused save", p)
		}
	}

	// Kept paths stay; a replaced or removed file is deleted after the commit.
	cols, err := archive(productForm(rec), archiveEnv(k, "5"), map[string]any{
		"cover": nil,
		"files": []any{map[string]any{"path": "brume/brume.products/b.pdf", "url": "ignored", "name": "b.pdf", "size": 3}, map[string]any{"token": tok}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	_ = json.Unmarshal([]byte(cols["files"].(string)), &files)
	if cols["cover"] != nil || len(files) != 2 || files[0] != "brume/brume.products/b.pdf" || !finalPath.MatchString(files[1]) {
		t.Errorf("cols %#v", cols)
	}
	if k.stored(t, "brume/brume.products/old.png") || k.stored(t, "brume/brume.products/a.pdf") || !k.stored(t, "brume/brume.products/b.pdf") || !k.stored(t, files[1]) {
		t.Error("wrong files deleted after commit")
	}
}

func TestArchiveRollbackKeepsOldFile(t *testing.T) {
	k := newUploadKit(t)
	rec := source.Record{"id": int64(5), "cover": "brume/brume.products/old.png"}
	k.put(t, "brume/brume.products/old.png")
	tok, name := k.stage(t, "new", "png", upload.Claims{User: "1", Form: "brume.products", Field: "cover", Record: ptrTo("5")})
	boom := errors.New("write failed")
	cols, err := archive(productForm(rec), archiveEnv(k, "5"), map[string]any{"cover": map[string]any{"token": tok}}, boom)
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	newPath := cols["cover"].(string)
	if !k.stored(t, "brume/brume.products/old.png") || k.stored(t, newPath) || !k.Temp.Exists(name) {
		t.Errorf("after rollback: old %v, new %v, temp %v", k.stored(t, "brume/brume.products/old.png"), k.stored(t, newPath), k.Temp.Exists(name))
	}
	// The same token works again.
	cols, err = archive(productForm(rec), archiveEnv(k, "5"), map[string]any{"cover": map[string]any{"token": tok}}, nil)
	if err != nil || !k.stored(t, cols["cover"].(string)) || k.stored(t, "brume/brume.products/old.png") {
		t.Errorf("retry: %v %#v", err, cols)
	}
}

func TestTokenSingleUseConcurrent(t *testing.T) {
	k := newUploadKit(t)
	tok, _ := k.stage(t, "x", "png", upload.Claims{User: "1", Form: "brume.products", Field: "cover"})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	paths := make([]any, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cols, err := archive(productForm(nil), archiveEnv(k, ""), map[string]any{"cover": map[string]any{"token": tok}}, nil)
			errs[i] = err
			if err == nil {
				paths[i] = cols["cover"]
			}
		}()
	}
	wg.Wait()
	ok := 0
	for i, err := range errs {
		if err == nil {
			ok++
			if !k.stored(t, paths[i].(string)) {
				t.Error("winner's file missing")
			}
		} else {
			foreign(t, err, "cover")
		}
	}
	if ok != 1 {
		t.Errorf("%d archives succeeded: %v", ok, errs)
	}
	entries, _ := os.ReadDir(filepath.Join(k.store, "brume", "brume.products"))
	if len(entries) != 1 {
		t.Errorf("%d stored files", len(entries))
	}
}

func TestArchiveDirectoryAndNoStorage(t *testing.T) {
	k := newUploadKit(t)
	tok, _ := k.stage(t, "x", "png", upload.Claims{User: "1", Form: "brume.products", Field: "cover"})
	f := New("商品")
	f.Image("cover", "").Directory("covers/2026")
	cols, err := archive(f, archiveEnv(k, ""), map[string]any{"cover": map[string]any{"token": tok}}, nil)
	if p, _ := cols["cover"].(string); err != nil || !strings.HasPrefix(p, "covers/2026/") || !k.stored(t, p) {
		t.Errorf("directory: %v %#v", err, cols)
	}
	f = New("商品")
	f.Image("cover", "").Directory("../escape")
	tok, _ = k.stage(t, "x", "png", upload.Claims{User: "1", Form: "brume.products", Field: "cover"})
	if _, err := archive(f, archiveEnv(k, ""), map[string]any{"cover": map[string]any{"token": tok}}, nil); err == nil || errors.As(err, new(*page.ValidationError)) {
		t.Errorf("unsafe directory: %v", err)
	}
	env := archiveEnv(k, "")
	env.Uploads = nil
	if _, err := archive(productForm(nil), env, map[string]any{"cover": map[string]any{"token": tok}}, nil); err == nil || errors.As(err, new(*page.ValidationError)) {
		t.Errorf("no uploads: %v", err)
	}
	// No upload value in clean: nothing to archive, nothing written.
	if cols, err := archive(productForm(nil), env, map[string]any{}, nil); err != nil || len(cols) != 0 {
		t.Errorf("empty: %v %v", err, cols)
	}
}

func TestUploadValuesHydrate(t *testing.T) {
	k := newUploadKit(t)
	rec := source.Record{
		"id":    int64(5),
		"cover": "brume/brume.products/a b.png",
		"files": `["brume/brume.products/x.pdf","../etc/passwd",{"path":"brume/brume.products/y.pdf"}]`,
	}
	got, err := productForm(rec).values(rec, archiveEnv(k, "5"))
	if err != nil {
		t.Fatal(err)
	}
	cover := map[string]any{"path": "brume/brume.products/a b.png", "url": "/storage/brume/brume.products/a%20b.png"}
	files := []any{
		map[string]any{"path": "brume/brume.products/x.pdf", "url": "/storage/brume/brume.products/x.pdf"},
		map[string]any{"path": "brume/brume.products/y.pdf", "url": "/storage/brume/brume.products/y.pdf"},
	}
	if !reflect.DeepEqual(got["cover"], cover) || !reflect.DeepEqual(got["files"], files) {
		t.Errorf("values %#v", got)
	}
	contract.Assert(t, got["cover"], "UploadValue")
	for _, item := range files {
		contract.Assert(t, item, "UploadValue")
	}
	// A list stored as []any, a URL with a script scheme dropped, empty stays empty.
	// So is one that leaves the site: protocol-relative, or a backslash a browser reads as a
	// slash (page.SafeHref).
	for _, prefix := range []string{"javascript:alert('", "//evil.example/", `\\evil.example/`, `/\evil.example/`, " //evil.example/"} {
		k.Storage = schemeStorage{prefix: prefix}
		rec = source.Record{"id": int64(5), "cover": "brume/x.png", "files": []any{"brume/y.pdf"}}
		got, _ = productForm(rec).values(rec, archiveEnv(k, "5"))
		if got["cover"] != nil || !reflect.DeepEqual(got["files"], []any{}) {
			t.Errorf("%q urls kept: %#v", prefix, got)
		}
	}
	got, _ = productForm(nil).values(nil, archiveEnv(k, ""))
	if got["cover"] != nil || !reflect.DeepEqual(got["files"], []any{}) {
		t.Errorf("create %#v", got)
	}
}

// schemeStorage's URLs are prefix and the path.
type schemeStorage struct {
	upload.Storage
	prefix string
}

func (s schemeStorage) URL(p string) string { return s.prefix + p }

func TestStoredFilesAndUploadSlot(t *testing.T) {
	f := New("商品").ForRecord(nil)
	f.Image("cover", "").MaxSize(100)
	f.MultipleFile("files", "").Accept("application/pdf").MaxSize(2048)
	f.Image("locked", "").ReadOnly().MaxSize(1)
	f.Text("name", "")
	rec := source.Record{"cover": "a/b.png", "files": `["a/c.pdf","/abs.pdf"]`, "locked": "a/d.png", "name": "x/y.png"}
	if got := f.StoredFiles(rec); !reflect.DeepEqual(got, []string{"a/b.png", "a/c.pdf", "a/d.png"}) {
		t.Errorf("stored %v", got)
	}
	if got := f.MaxUploadSize(); got != 2048*1024 {
		t.Errorf("max %d", got)
	}
	s, err := f.UploadSlot(Env{}, "files", nil)
	if err != nil || s.MaxSize != 2048*1024 || !reflect.DeepEqual(s.Accept, []string{"application/pdf"}) {
		t.Errorf("slot %+v %v", s, err)
	}
	if s, err := f.UploadSlot(Env{}, "locked", nil); err != nil || s.Editable {
		t.Errorf("locked %+v %v", s, err)
	}
	if s, err := f.UploadSlot(Env{}, "cover", nil); err != nil || !s.Editable {
		t.Errorf("cover %+v %v", s, err)
	}
	for _, p := range []string{"name", "nope", "files.0", ""} {
		if _, err := f.UploadSlot(Env{}, p, nil); err != ErrUnknownUploadField {
			t.Errorf("%q is a slot", p)
		}
	}
}
