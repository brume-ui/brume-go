package brume

import (
	"context"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/internal/contract"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type steppedResource struct{ *ordersResource }

func (s steppedResource) Form(_ *http.Request, f *form.Form) error {
	f.Steps()
	f.Section("Details", func(f *form.Form) { f.Text("customer", "Customer").Required() })
	f.Section("Company", func(f *form.Form) { f.Text("tax", "Tax").Required() }, form.SectionShowWhen(form.Eq(form.Root("customer"), "corp")))
	f.Section("Account", func(f *form.Form) {
		f.Password("secret", "Secret").Required().Hash(func(string) (string, error) { return "test-digest", nil })
	})
	return nil
}
func TestStepLifecycle(t *testing.T) {
	cfg := testConfig(admin)

	cfg.DraftDir = t.TempDir()
	a := newTestAdmin(t, cfg)
	a.Resource("orders", "Orders", steppedResource{&ordersResource{src: newMemSource()}})
	const first = `{"step":"section-1","values":{"customer":"Ada","secret":"never-save","extra":"never-save"}}`
	for _, tc := range []struct {
		body   string
		status int
	}{{first, 204}, {`{"step":"section-1","values":{}}`, 422}, {`{"step":"section-2","values":{"customer":"Ada"}}`, 422}, {`{"step":"section-3","values":{}}`, 422}} {
		w := withTokenBody(a, "POST", "/admin/orders/_brume/step", tc.body, jsonHdr)
		if w.Code != tc.status {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	w := withTokenBody(a, "PUT", "/admin/orders/_brume/draft", first, jsonHdr)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	contract.Assert(t, jsonBody(t, w), "DraftSaveResponse")
	other := testConfig(testUser{id: "2", name: "Other", login: "other"})
	other.DraftDir = cfg.DraftDir
	b := newTestAdmin(t, other)
	b.Resource("orders", "Orders", steppedResource{&ordersResource{src: newMemSource()}})
	if out := do(b, "GET", "/admin/orders/create", formHdr); out.Code != 200 || strings.Contains(out.Body.String(), "Ada") {
		t.Fatal("draft isolation failed")
	}
	w = do(a, "GET", "/admin/orders/create", formHdr)
	if w.Code != 200 || strings.Contains(w.Body.String(), "never-save") || !strings.Contains(w.Body.String(), "Ada") {
		t.Fatal(w.Code, w.Body.String())
	}
	contract.Assert(t, jsonBody(t, w), "PageEnvelope")
	w = withToken(a, "DELETE", "/admin/orders/_brume/draft", jsonHdr)
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = do(a, "GET", "/admin/orders/create", formHdr)
	if !strings.Contains(w.Body.String(), `"draft":null`) {
		t.Fatal(w.Body.String())
	}
}

func TestDraftPrune(t *testing.T) {
	cfg := testConfig(admin)
	cfg.DraftDir = t.TempDir()
	a := newTestAdmin(t, cfg)
	now := time.Now()
	for _, key := range []string{strings.Repeat("a", 64), strings.Repeat("b", 64), "unrelated"} {
		path := filepath.Join(cfg.DraftDir, key+draftSuffix)
		if err := saveDraft(path, savedDraft{SavedAt: now}); err != nil {
			t.Fatal(err)
		}
		if key[0] != 'b' {
			past := now.Add(-draftLifetime - time.Hour)
			if err := os.Chtimes(path, past, past); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := a.CleanDrafts(context.Background()); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(cfg.DraftDir)
	if err != nil || len(files) != 2 || files[0].Name()[0] != 'b' || files[1].Name() != "unrelated"+draftSuffix {
		t.Fatal(files, err)
	}
}

// Without a DraftDir or DraftStore a stepped form is served, validated and saved as
// f.Steps(false) declares it: no draft in the page, and no draft endpoint.
func TestStepsWithoutDraftStorage(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	a.Resource("orders", "Orders", steppedResource{&ordersResource{src: newMemSource()}})
	page := func(path string) {
		t.Helper()
		w := do(a, "GET", path, formHdr)
		if w.Code != 200 {
			t.Fatal(path, w.Code, w.Body.String())
		}
		body := w.Body.String()
		if !strings.Contains(body, `"sections":"steps"`) || strings.Contains(body, `"drafts"`) || strings.Contains(body, `"draft`) {
			t.Fatal(path, body)
		}
		contract.Assert(t, jsonBody(t, w), "PageEnvelope")
	}
	page("/admin/orders/create")
	const values = `"values":{"customer":"Ada","secret":"s3cret-pass"}`
	if w := withTokenBody(a, "POST", "/admin/orders/_brume/step", `{"step":"section-1",`+values+`}`, jsonHdr); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := withTokenBody(a, "PUT", "/admin/orders/_brume/draft", `{"step":"section-1",`+values+`}`, jsonHdr); w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := withToken(a, "DELETE", "/admin/orders/_brume/draft", jsonHdr); w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := withTokenBody(a, "POST", "/admin/orders", `{`+values+`}`, jsonHdr)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	page(jsonBody(t, w)["urls"].(map[string]any)["edit"].(string))
}
