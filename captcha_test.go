package brume

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// captchaPNG is the start of a PNG: enough for http.DetectContentType.
var captchaPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

// fakeCaptcha answers 7777 to every challenge, consumes ids on Verify and records the calls.
type fakeCaptcha struct {
	configs     []string
	contentType string
	genErr      error
	noImage     bool
	seq         int
	live        map[string]string // id → answer, until verified
	generated   []string          // configs
	verifies    []string          // "config|id|answer"
}

func newFakeCaptcha() *fakeCaptcha {
	return &fakeCaptcha{configs: []string{"default", "math"}, contentType: "image/png", live: map[string]string{}}
}

func (p *fakeCaptcha) Generate(_ context.Context, config string) (CaptchaChallenge, error) {
	p.generated = append(p.generated, config)
	if p.genErr != nil {
		return CaptchaChallenge{}, p.genErr
	}
	if !slices.Contains(p.configs, config) {
		return CaptchaChallenge{}, fmt.Errorf("fake: %q: %w", config, ErrUnknownCaptchaConfig)
	}
	p.seq++
	id := fmt.Sprintf("c%d", p.seq)
	p.live[id] = "7777"
	if p.noImage {
		return CaptchaChallenge{ID: id}, nil
	}
	return CaptchaChallenge{ID: id, Image: captchaPNG, ContentType: p.contentType}, nil
}

func (p *fakeCaptcha) Verify(_ context.Context, config, id, answer string) bool {
	p.verifies = append(p.verifies, config+"|"+id+"|"+answer)
	want, ok := p.live[id]
	delete(p.live, id)
	return ok && answer == want
}

// notesResource is a Resource whose form holds a required title and a captcha.
type notesResource struct {
	src    *memSource
	config string // the captcha's config; "" for default
}

func (n *notesResource) Source(*http.Request) source.DataSource { return n.src }

func (n *notesResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("title", "標題")
	return nil
}

func (n *notesResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("title", "標題").Required()
	c := f.Captcha("")
	if n.config != "" {
		c.CaptchaConfig(n.config)
	}
	return nil
}

func captchaAdmin(t *testing.T, p CaptchaProvider, logs *bytes.Buffer) (*Admin, *memSource) {
	t.Helper()
	cfg := testConfig(admin)
	cfg.Authorizer = abilities{"notes.view": true, "notes.create": true, "notes.update": true, "math.view": true, "math.create": true}
	if logs != nil {
		cfg.Logger = slog.New(slog.NewTextHandler(logs, nil))
	}
	if p != nil {
		cfg.Captcha = p
	}
	a := newTestAdmin(t, cfg)
	src := newMemSource(source.Record{"title": "first"})
	a.Resource("notes", "留言", &notesResource{src: src}, PermissionKey("notes"))
	a.Resource("math", "算術", &notesResource{src: src, config: "math"}, PermissionKey("math"))
	return a, src
}

// issued is the session's brume.captcha entry, nil when there is none.
func issued(c *client, a *Admin) any {
	v, _ := c.session(a).Get(captchaSessionKey)
	return v
}

func TestCaptchaImageRoute(t *testing.T) {
	p := newFakeCaptcha()
	a, _ := captchaAdmin(t, p, nil)
	c := newClient(t, a)

	w := c.get("/admin/_brume/captcha?r=12345", nil)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), captchaPNG) {
		t.Fatalf("image: %d %q", w.Code, w.Body)
	}
	if ct, cc := w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"); ct != "image/png" || cc != "no-store, private" {
		t.Errorf("headers %q %q", ct, cc)
	}
	if got := issued(c, a); !reflect.DeepEqual(got, map[string]any{"config": "default", "id": "c1"}) {
		t.Errorf("session %#v", got)
	}
	if strings.Contains(fmt.Sprint(c.session(a)), "7777") {
		t.Error("the answer is in the session")
	}

	// A named config; the entry is replaced.
	if w = c.get("/admin/_brume/captcha/math", nil); w.Code != 200 {
		t.Fatalf("math: %d", w.Code)
	}
	if got := issued(c, a); !reflect.DeepEqual(got, map[string]any{"config": "math", "id": "c2"}) {
		t.Errorf("session %#v", got)
	}

	// HEAD answers the headers only.
	if w = c.do("HEAD", "/admin/_brume/captcha", "", nil); w.Code != 200 || w.Body.Len() != 0 {
		t.Errorf("HEAD: %d %d", w.Code, w.Body.Len())
	}

	// 404: unknown, invalid or nested config names. Invalid names never reach the provider.
	before := len(p.generated)
	for _, target := range []string{"/admin/_brume/captcha/flat", "/admin/_brume/captcha/a-b", "/admin/_brume/captcha/math/x",
		"/admin/_brume/captcha/" + strings.Repeat("a", 33), "/admin/_brume/captcha/%E9%A9%97"} {
		if w = c.get(target, jsonHdr); w.Code != 404 {
			t.Errorf("%s: %d", target, w.Code)
		}
	}
	if got := p.generated[before:]; !reflect.DeepEqual(got, []string{"flat"}) {
		t.Errorf("generated %v", got)
	}
	if got := issued(c, a); !reflect.DeepEqual(got, map[string]any{"config": "default", "id": "c3"}) {
		t.Errorf("a 404 changed the session: %#v", got)
	}

	// Only GET and HEAD.
	if w = c.do("POST", "/admin/_brume/captcha", "", jsonHdr); w.Code != 405 || w.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST: %d %q", w.Code, w.Header().Get("Allow"))
	}

	// A guest never gets an image.
	guest := newTestAdmin(t, func() Config { cfg := testConfig(nil); cfg.Captcha = p; return cfg }())
	before = len(p.generated)
	if w = do(guest, "GET", "/admin/_brume/captcha", jsonHdr); w.Code != 401 || len(p.generated) != before {
		t.Errorf("guest: %d", w.Code)
	}

	// No provider: 404 (ruling G4b-R5).
	none, _ := captchaAdmin(t, nil, nil)
	if w = do(none, "GET", "/admin/_brume/captcha", jsonHdr); w.Code != 404 {
		t.Errorf("no provider: %d", w.Code)
	}

	// An empty content type is sniffed.
	p.contentType = ""
	if w = c.get("/admin/_brume/captcha", nil); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" {
		t.Errorf("sniffed: %d %q", w.Code, w.Header().Get("Content-Type"))
	}

	// Any other Generate error is logged and answered 500.
	var logs bytes.Buffer
	broken := newFakeCaptcha()
	broken.genErr = errors.New("font missing")
	b, _ := captchaAdmin(t, broken, &logs)
	if w = do(b, "GET", "/admin/_brume/captcha", jsonHdr); w.Code != 500 || !strings.Contains(logs.String(), "font missing") {
		t.Errorf("generate error: %d %s", w.Code, logs.String())
	}

	// A challenge without an image is a 500 too, not an empty 200.
	logs.Reset()
	blank := newFakeCaptcha()
	blank.noImage = true
	bl, _ := captchaAdmin(t, blank, &logs)
	if w = do(bl, "GET", "/admin/_brume/captcha", jsonHdr); w.Code != 500 || !strings.Contains(logs.String(), "without an image") {
		t.Errorf("empty image: %d %s", w.Code, logs.String())
	}
}

func TestCaptchaOneShot(t *testing.T) {
	p := newFakeCaptcha()
	a, src := captchaAdmin(t, p, nil)
	c := newClient(t, a)
	c.get("/admin/notes", nil) // the XSRF cookie
	rows := func() int { return len(src.rows) }

	post := func(values map[string]any) (int, map[string]any) {
		t.Helper()
		w := c.do("POST", "/admin/notes", saveBody(values), formHdr)
		body := jsonBody(t, w)
		if w.Code == 422 {
			contract.Assert(t, body, "ErrorResponse")
		}
		return w.Code, body
	}
	onlyCaptcha := func(body map[string]any, msg string) {
		t.Helper()
		want := map[string]any{"__captcha__": []any{msg}}
		if !reflect.DeepEqual(body["errors"], want) {
			t.Errorf("errors %v, want %v", body["errors"], want)
		}
	}

	// No image ever fetched: refused, and the provider was not asked.
	code, body := post(map[string]any{"title": "a", "__captcha__": "7777"})
	if code != 422 {
		t.Fatalf("no image: %d %v", code, body)
	}
	onlyCaptcha(body, "驗證碼 不正確。")
	if len(p.verifies) != 0 || rows() != 1 {
		t.Errorf("verifies %v rows %d", p.verifies, rows())
	}

	// A wrong answer beside an invalid field: only the captcha's error, and the id is consumed.
	c.get("/admin/_brume/captcha", nil)
	code, body = post(map[string]any{"title": "", "__captcha__": " 1234 "})
	if code != 422 {
		t.Fatalf("wrong: %d", code)
	}
	onlyCaptcha(body, "驗證碼 不正確。")
	if got := issued(c, a); got != nil {
		t.Errorf("entry kept after a failure: %v", got)
	}
	if !reflect.DeepEqual(p.verifies, []string{"default|c1|1234"}) || len(p.live) != 0 {
		t.Errorf("verifies %v live %v", p.verifies, p.live)
	}

	// A missing answer is required; the issued id is consumed all the same.
	c.get("/admin/_brume/captcha", nil)
	code, body = post(map[string]any{"title": "a"})
	onlyCaptcha(body, "驗證碼 為必填。")
	if code != 422 || p.verifies[1] != "default|c2|" || len(p.live) != 0 || issued(c, a) != nil {
		t.Errorf("missing: %d %v %v", code, p.verifies, p.live)
	}

	// A right answer beside an invalid field: that field's errors, and still consumed.
	c.get("/admin/_brume/captcha", nil)
	code, body = post(map[string]any{"title": "", "__captcha__": "7777"})
	if code != 422 {
		t.Fatalf("invalid title: %d", code)
	}
	if errs := body["errors"].(map[string]any); errs["__captcha__"] != nil || errs["title"] == nil {
		t.Errorf("errors %v", errs)
	}
	if rows() != 1 || len(p.live) != 0 {
		t.Errorf("rows %d live %v", rows(), p.live)
	}

	// A right answer saves, and the answer is not a column.
	c.get("/admin/_brume/captcha", nil)
	replay := maps.Clone(c.jar) // the session cookie holding the issued image
	code, body = post(map[string]any{"title": "saved", "__captcha__": "7777"})
	if code != 200 {
		t.Fatalf("right: %d %v", code, body)
	}
	if rows() != 2 {
		t.Fatalf("rows %d", rows())
	}
	for _, rec := range src.rows {
		if _, ok := rec["__captcha__"]; ok {
			t.Errorf("answer stored: %v", rec)
		}
	}

	// Replaying the session cookie and the answer fails: Verify consumed the id.
	c.jar = replay
	code, body = post(map[string]any{"title": "again", "__captcha__": "7777"})
	if code != 422 {
		t.Fatalf("replay: %d", code)
	}
	onlyCaptcha(body, "驗證碼 不正確。")
	if rows() != 2 {
		t.Errorf("replay wrote: rows %d", rows())
	}

	// An image of another config does not answer this form's captcha (and is consumed).
	c.get("/admin/_brume/captcha", nil)
	w := c.do("POST", "/admin/math", saveBody(map[string]any{"title": "m", "__captcha__": "7777"}), formHdr)
	if w.Code != 422 {
		t.Fatalf("other config: %d %s", w.Code, w.Body)
	}
	onlyCaptcha(jsonBody(t, w), "驗證碼 不正確。")
	if len(p.live) != 0 || rows() != 2 {
		t.Errorf("live %v rows %d", p.live, rows())
	}
	// Its own config's image does.
	c.get("/admin/_brume/captcha/math", nil)
	if w = c.do("POST", "/admin/math", saveBody(map[string]any{"title": "m", "__captcha__": "7777"}), formHdr); w.Code != 200 || rows() != 3 {
		t.Errorf("math: %d rows %d", w.Code, rows())
	}

	// The form page: the captcha's FieldDef and no value.
	w = c.get("/admin/notes/create", formHdr)
	if w.Code != 200 {
		t.Fatalf("create page: %d", w.Code)
	}
	env := jsonBody(t, w)
	contract.Assert(t, env, "PageEnvelope")
	b, _ := json.Marshal(env)
	if !strings.Contains(string(b), `"src":"/admin/_brume/captcha"`) {
		t.Errorf("no captcha src: %s", b)
	}
	if _, ok := formValues(t, w.Body)["__captcha__"]; ok {
		t.Error("captcha in values")
	}
}

func TestCaptchaNeedsProvider(t *testing.T) {
	var logs bytes.Buffer
	a, src := captchaAdmin(t, nil, &logs)
	const line = "brume: Captcha fields need Config.Captcha"
	for _, hdr := range []map[string]string{formHdr, nil} {
		logs.Reset()
		w := withToken(a, "GET", "/admin/notes/create", hdr)
		if w.Code != 500 || !strings.Contains(logs.String(), line) {
			t.Errorf("create %v: %d %s", hdr, w.Code, logs.String())
		}
	}
	logs.Reset()
	w := withTokenBody(a, "POST", "/admin/notes", saveBody(map[string]any{"title": "x", "__captcha__": "7777"}), formHdr)
	if w.Code != 500 || !strings.Contains(logs.String(), line) {
		t.Errorf("save: %d %s", w.Code, logs.String())
	}
	contract.Assert(t, jsonBody(t, w), "ErrorResponse")
	if len(src.rows) != 1 {
		t.Errorf("written without a provider: %v", src.rows)
	}
}

func TestCaptchaOneShotOnUpdate(t *testing.T) {
	p := newFakeCaptcha()
	a, src := captchaAdmin(t, p, nil)
	c := newClient(t, a)
	c.get("/admin/notes", nil)
	put := func(values map[string]any) *httptest.ResponseRecorder {
		return c.do("PUT", "/admin/notes/1", saveBody(values), formHdr)
	}

	c.get("/admin/_brume/captcha", nil)
	replay := maps.Clone(c.jar)
	w := put(map[string]any{"title": "changed", "__captcha__": "1234"})
	body := jsonBody(t, w)
	if w.Code != 422 {
		t.Fatalf("wrong answer: %d %s", w.Code, w.Body)
	}
	contract.Assert(t, body, "ErrorResponse")
	if want := map[string]any{"__captcha__": []any{"驗證碼 不正確。"}}; !reflect.DeepEqual(body["errors"], want) {
		t.Errorf("errors %v", body["errors"])
	}
	if src.row(1)["title"] != "first" {
		t.Errorf("row written: %v", src.row(1))
	}

	// The id is consumed: the same cookie with the right answer fails too.
	c.jar = replay
	if w = put(map[string]any{"title": "changed", "__captcha__": "7777"}); w.Code != 422 {
		t.Fatalf("replay: %d %s", w.Code, w.Body)
	}
	if src.row(1)["title"] != "first" || len(p.live) != 0 {
		t.Errorf("replay wrote %v live %v", src.row(1), p.live)
	}
}
