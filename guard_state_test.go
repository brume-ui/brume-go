package brume

import (
	"net/http"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/upload"
)

type guardStateUser struct {
	testUser
	realm string
}

func (u guardStateUser) BrumeGuard() string { return u.realm }

func TestGuardPrivateState(t *testing.T) {
	user := guardStateUser{admin, "staff"}
	cfg := testConfig(nil)
	cfg.CurrentUser = func(*http.Request) (auth.User, bool) { return user, true }
	cfg.DraftDir = t.TempDir()
	cfg.UploadTemp = t.TempDir()
	cfg.Storage = upload.Local{Dir: t.TempDir(), BaseURL: "/storage"}
	a := newTestAdmin(t, cfg)
	a.Resource("orders", "Orders", steppedResource{&ordersResource{src: newMemSource()}})
	a.Resource("products", "Products", &productsResource{src: newMemSource()})
	const draft = "/admin/orders/_brume/draft"
	if w := withTokenBody(a, "PUT", draft, `{"step":"section-1","values":{"customer":"Ada"}}`, jsonHdr); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	up := uploadPNG(t, a, "/admin/products/_brume/upload", "cover")
	preview := up["previewUrl"].(string)
	save := saveBody(map[string]any{"name": "A", "cover": map[string]any{"token": up["token"]}})
	user.realm = "partner"
	if w := do(a, "GET", "/admin/orders/create", formHdr); w.Code != 200 || strings.Contains(w.Body.String(), "Ada") {
		t.Fatal("leaked draft", w.Code)
	}
	if w := withToken(a, "DELETE", draft, jsonHdr); w.Code != 204 {
		t.Fatal(w.Code, w.Body)
	}
	if w := do(a, "GET", preview, nil); w.Code != 404 {
		t.Fatal("preview", w.Code)
	}
	if w := withTokenBody(a, "POST", "/admin/products", save, formHdr); w.Code != 422 {
		t.Fatal("token reuse", w.Code, w.Body)
	}
	user.realm = "staff"
	if w := do(a, "GET", "/admin/orders/create", formHdr); w.Code != 200 || !strings.Contains(w.Body.String(), "Ada") {
		t.Fatal("missing draft", w.Code)
	}
	if w := do(a, "GET", preview, nil); w.Code != 200 {
		t.Fatal("preview", w.Code)
	}
	if w := withTokenBody(a, "POST", "/admin/products", save, formHdr); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
}
