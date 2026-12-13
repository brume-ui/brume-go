package brume

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// postsResource is a Resource whose form holds one rich text field.
type postsResource struct{ src *memSource }

func (p *postsResource) Source(*http.Request) source.DataSource { return p.src }

func (p *postsResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("title", "標題")
	return nil
}

func (p *postsResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("title", "標題")
	f.RichText("body", "內容")
	return nil
}

var (
	richScript  = regexp.MustCompile(`(?is)<script\b.*?</script>`)
	richOnerror = regexp.MustCompile(`(?i)\s+onerror=("[^"]*"|'[^']*'|[^\s>]*)`)
)

// richSanitize drops scripts and onerror attributes.
func richSanitize(html string) string {
	return richOnerror.ReplaceAllString(richScript.ReplaceAllString(html, ""), "")
}

const hostileHTML = `<img src=x onerror=alert(1)>`

func postsAdmin(t *testing.T, sanitize func(string) string, logs *bytes.Buffer) (*Admin, *memSource) {
	t.Helper()
	src := newMemSource(
		source.Record{"title": "a", "body": hostileHTML},
		source.Record{"title": "b", "body": strings.Repeat("<div>", 300) + "deep" + strings.Repeat("</div>", 300)},
	)
	cfg := testConfig(admin)
	cfg.Authorizer = abilities{"posts.view": true, "posts.create": true, "posts.update": true}
	cfg.Logger = slog.New(slog.NewTextHandler(logs, nil))
	cfg.RichText.Sanitize = sanitize
	a := newTestAdmin(t, cfg)
	a.Resource("posts", "文章", &postsResource{src: src}, PermissionKey("posts"))
	return a, src
}

func formValues(t *testing.T, w interface{ Bytes() []byte }) map[string]any {
	t.Helper()
	var env struct {
		Page map[string]any `json:"page"`
	}
	if err := json.Unmarshal(w.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	return env.Page["values"].(map[string]any)
}

func TestRichTextAlwaysSanitised(t *testing.T) {
	var logs bytes.Buffer
	a, src := postsAdmin(t, richSanitize, &logs)

	w := withToken(a, "GET", "/admin/posts/1/edit", formHdr)
	if w.Code != 200 {
		t.Fatalf("edit: %d %s", w.Code, w.Body)
	}
	contract.Assert(t, jsonBody(t, w), "PageEnvelope")
	if v := formValues(t, w.Body)["body"]; v != "<img src=x>" {
		t.Errorf("hydrated %q", v)
	}
	if strings.Contains(w.Body.String(), "onerror") {
		t.Errorf("unsanitised HTML in the page: %s", w.Body)
	}

	// Over the limits: null, and a warning.
	w = withToken(a, "GET", "/admin/posts/2/edit", formHdr)
	if w.Code != 200 {
		t.Fatalf("edit 2: %d %s", w.Code, w.Body)
	}
	if v, ok := formValues(t, w.Body)["body"]; !ok || v != nil {
		t.Errorf("over-limit value hydrated %#v", v)
	}
	if !strings.Contains(logs.String(), `msg="Brume rich text value over the brume.html limits was not sent to the editor." field=body reason=depth`) {
		t.Errorf("no warning: %s", logs.String())
	}

	// A save stores the sanitised HTML.
	w = withTokenBody(a, "PUT", "/admin/posts/1", saveBody(map[string]any{"title": "a", "body": `<p onerror="x">hi</p><script>alert(1)</script>`}), formHdr)
	if w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if got := src.row(1)["body"]; got != "<p>hi</p>" {
		t.Errorf("stored %q", got)
	}
	// An empty document over a stored over-limit value writes nothing.
	w = withTokenBody(a, "PUT", "/admin/posts/2", saveBody(map[string]any{"title": "b2", "body": "<p>&nbsp;</p>"}), formHdr)
	if w.Code != 200 {
		t.Fatalf("save 2: %d %s", w.Code, w.Body)
	}
	if got := src.row(2)["body"]; !strings.HasPrefix(got.(string), "<div><div>") || src.row(2)["title"] != "b2" {
		t.Errorf("row 2 %v", src.row(2)["title"])
	}

	// A sanitiser that panics is a 500 without the raw value.
	logs.Reset()
	a, _ = postsAdmin(t, func(html string) string { panic("sanitiser broke") }, &logs)
	for _, target := range []string{"/admin/posts/1/edit", "/admin/posts/create"} {
		w = withToken(a, "GET", target, nil)
		if target == "/admin/posts/create" {
			// No value to clean on create: the page renders.
			if w.Code != 200 {
				t.Errorf("create: %d", w.Code)
			}
			continue
		}
		if w.Code != 500 {
			t.Fatalf("panicking sanitiser: %d", w.Code)
		}
		if strings.Contains(w.Body.String(), "onerror") || strings.Contains(w.Body.String(), "img src") {
			t.Errorf("raw value in the 500: %s", w.Body)
		}
	}
	w = withTokenBody(a, "POST", "/admin/posts", saveBody(map[string]any{"title": "c", "body": hostileHTML}), formHdr)
	if w.Code != 500 || strings.Contains(w.Body.String(), "onerror") {
		t.Errorf("save with a panicking sanitiser: %d %s", w.Code, w.Body)
	}
}

func TestRichTextNeedsSanitizer(t *testing.T) {
	var logs bytes.Buffer
	a, src := postsAdmin(t, nil, &logs)
	const line = "brume: RichText fields need Config.RichText.Sanitize"

	for _, target := range []string{"/admin/posts/1/edit", "/admin/posts/create"} {
		logs.Reset()
		w := withToken(a, "GET", target, formHdr)
		if w.Code != 500 {
			t.Fatalf("%s: %d %s", target, w.Code, w.Body)
		}
		contract.Assert(t, jsonBody(t, w), "ErrorResponse")
		if strings.Contains(w.Body.String(), "onerror") || strings.Contains(w.Body.String(), "img src") {
			t.Errorf("stored HTML in the 500: %s", w.Body)
		}
		if !strings.Contains(logs.String(), line) {
			t.Errorf("%s: no log line: %s", target, logs.String())
		}
		// The full page too.
		if w = withToken(a, "GET", target, nil); w.Code != 500 || strings.Contains(w.Body.String(), "onerror") {
			t.Errorf("%s page: %d", target, w.Code)
		}
	}

	logs.Reset()
	w := withTokenBody(a, "PUT", "/admin/posts/1", saveBody(map[string]any{"title": "z", "body": "<p>x</p>"}), formHdr)
	if w.Code != 500 || !strings.Contains(logs.String(), line) {
		t.Errorf("save: %d %s", w.Code, logs.String())
	}
	if src.row(1)["title"] != "a" || src.row(1)["body"] != hostileHTML {
		t.Errorf("written without a sanitiser: %v", src.row(1))
	}
}

func TestRichTextOverLimitSave(t *testing.T) {
	var logs bytes.Buffer
	a, src := postsAdmin(t, richSanitize, &logs)
	over := "<p>" + strings.Repeat("a", 300001-len("<p>")) + ""
	if len(over) != 300001 {
		t.Fatalf("len %d", len(over))
	}
	w := withTokenBody(a, "PUT", "/admin/posts/1", saveBody(map[string]any{"title": "z", "body": over}), formHdr)
	if w.Code != 422 {
		t.Fatalf("%d %.200s", w.Code, w.Body)
	}
	body := jsonBody(t, w)
	contract.Assert(t, body, "ErrorResponse")
	want := map[string]any{"body": []any{"內容 的內容過大，無法儲存。"}}
	if !reflect.DeepEqual(body["errors"], want) {
		t.Errorf("errors %v, want %v", body["errors"], want)
	}
	if src.row(1)["title"] != "a" || src.row(1)["body"] != hostileHTML {
		t.Errorf("written: %.100v", src.row(1))
	}
}
