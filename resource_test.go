package brume

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// memSource is a transactional in-memory DataSource (integer key "id") for the Resource tests
// (ruling P2): InTx works on a copy of the rows and keeps it only when fn succeeds. Every call is
// written to log, with "(tx)" when it ran inside InTx.
type memSource struct {
	rows map[int64]source.Record
	next int64
	log  []string
}

type memTxKey struct{}

func newMemSource(rows ...source.Record) *memSource {
	m := &memSource{rows: map[int64]source.Record{}}
	for _, r := range rows {
		m.next++
		rec := maps.Clone(r)
		rec["id"] = m.next
		m.rows[m.next] = rec
	}
	return m
}

func (m *memSource) note(ctx context.Context, what string) {
	if ctx.Value(memTxKey{}) != nil {
		what += "(tx)"
	}
	m.log = append(m.log, what)
}

func (m *memSource) Key() source.Key { return source.Key{Field: "id", Integer: true} }

func (m *memSource) Query(_ context.Context, q source.Query) (source.Result, error) {
	var ids []int64
	for id := range m.rows {
		if q.Keys == nil || slices.Contains(q.Keys, strconv.FormatInt(id, 10)) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	var rows []source.Record
	for _, id := range ids {
		rows = append(rows, maps.Clone(m.rows[id]))
	}
	start := min(q.Offset, len(rows))
	end := len(rows)
	if q.Limit > 0 {
		end = min(start+q.Limit, end)
	}
	return source.Result{Rows: rows[start:end], Total: len(rows)}, nil
}

func (m *memSource) Find(ctx context.Context, key string) (source.Record, error) {
	m.note(ctx, "find "+key)
	id, _ := strconv.ParseInt(key, 10, 64)
	rec, ok := m.rows[id]
	if !ok {
		return nil, source.ErrNotFound
	}
	return maps.Clone(rec), nil
}

func (m *memSource) Create(ctx context.Context, values source.Record) (string, error) {
	m.note(ctx, "create")
	m.next++
	rec := maps.Clone(values)
	rec["id"] = m.next
	m.rows[m.next] = rec
	return strconv.FormatInt(m.next, 10), nil
}

func (m *memSource) Update(ctx context.Context, key string, values source.Record) error {
	m.note(ctx, "update "+key)
	id, _ := strconv.ParseInt(key, 10, 64)
	rec, ok := m.rows[id]
	if !ok {
		return source.ErrNotFound
	}
	maps.Copy(rec, values)
	return nil
}

func (m *memSource) Delete(ctx context.Context, keys []string) (int, error) {
	m.note(ctx, "delete "+strings.Join(keys, ","))
	n := 0
	for _, k := range keys {
		id, _ := strconv.ParseInt(k, 10, 64)
		if _, ok := m.rows[id]; ok {
			delete(m.rows, id)
			n++
		}
	}
	return n, nil
}

func (m *memSource) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if ctx.Value(memTxKey{}) != nil {
		return fn(ctx)
	}
	m.log = append(m.log, "begin")
	saved := map[int64]source.Record{}
	for id, r := range m.rows {
		saved[id] = maps.Clone(r)
	}
	next := m.next
	if err := fn(context.WithValue(ctx, memTxKey{}, true)); err != nil {
		m.rows, m.next = saved, next
		m.log = append(m.log, "rollback")
		return err
	}
	m.log = append(m.log, "commit")
	return nil
}

// row is the stored row id, or nil.
func (m *memSource) row(id int64) source.Record { return m.rows[id] }

// ordersResource is a Resource over src with brume-laravel's workbench 訂單 fields; hooks adds
// the form hooks of a test.
type ordersResource struct {
	src   *memSource
	hooks func(f *form.Form)
	// refuse, when set, is Form's error for the record (nil to declare the form).
	refuse func(rec source.Record) error
}

func (o *ordersResource) Source(*http.Request) source.DataSource { return o.src }

func (o *ordersResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("customer", "客戶")
	g.Deletable()
	return nil
}

func (o *ordersResource) Form(_ *http.Request, f *form.Form) error {
	o.src.log = append(o.src.log, "form")
	if o.refuse != nil {
		if err := o.refuse(f.Record()); err != nil {
			return err
		}
	}
	f.Presentation("modal")
	f.Text("customer", "客戶").Required().MaxLength(50)
	f.Number("amount", "金額").Min(0)
	if o.hooks != nil {
		o.hooks(f)
	}
	return nil
}

// noCreate is a Resource whose records cannot be created.
type noCreate struct{ *ordersResource }

func (noCreate) Creatable(*http.Request) bool { return false }

// abilities allows exactly the listed "<key>.<ability>" permissions.
type abilities map[string]bool

func (a abilities) Can(_ context.Context, _ auth.User, key, ability string) bool {
	return a[key+"."+ability]
}

func resourceAdmin(t *testing.T, user auth.User, authz auth.Authorizer, res Resource) *Admin {
	t.Helper()
	cfg := testConfig(user)
	cfg.Authorizer = authz
	a := newTestAdmin(t, cfg)
	a.Resource("orders", "訂單", res, PermissionKey("orders"))
	return a
}

var everything = abilities{"orders.view": true, "orders.create": true, "orders.update": true, "orders.delete": true}

var formHdr = map[string]string{"X-Brume-Form": "1", "Accept": "application/json"}

func varies(w *httptest.ResponseRecorder) bool {
	for _, v := range w.Header().Values("Vary") {
		for _, part := range strings.Split(v, ",") {
			if strings.TrimSpace(part) == "X-Brume-Form" {
				return true
			}
		}
	}
	return false
}

func saveBody(values any) string {
	b, _ := json.Marshal(map[string]any{"values": values, "after": "list"})
	return string(b)
}

func TestResourceRoutesAndAbilities(t *testing.T) {
	routes := []struct {
		method, target, body string
		ability              string // besides view
		want                 int    // with the ability
	}{
		{"GET", "/admin/orders", "", "", 200},
		{"GET", "/admin/orders/create", "", "create", 200},
		{"POST", "/admin/orders", saveBody(map[string]any{"customer": "Ann"}), "create", 200},
		{"GET", "/admin/orders/1/edit", "", "update", 200},
		{"PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "Bob"}), "update", 200},
	}
	for _, rt := range routes {
		name := rt.method + " " + rt.target
		t.Run(name, func(t *testing.T) {
			// A guest is a 401 ErrorResponse before anything else.
			a := resourceAdmin(t, nil, everything, &ordersResource{src: newMemSource(source.Record{"customer": "Ann"})})
			w := withTokenBody(a, rt.method, rt.target, rt.body, formHdr)
			if w.Code != 401 {
				t.Fatalf("guest: %d %s", w.Code, w.Body)
			}
			contract.Assert(t, jsonBody(t, w), "ErrorResponse")
			if !varies(w) {
				t.Errorf("guest: no Vary: X-Brume-Form (%v)", w.Header().Values("Vary"))
			}

			// View only: the list opens, every form route is a 403 ErrorResponse.
			viewOnly := abilities{"orders.view": true}
			a = resourceAdmin(t, admin, viewOnly, &ordersResource{src: newMemSource(source.Record{"customer": "Ann"})})
			w = withTokenBody(a, rt.method, rt.target, rt.body, formHdr)
			if rt.ability == "" {
				if w.Code != 200 {
					t.Fatalf("view only, list: %d %s", w.Code, w.Body)
				}
			} else {
				if w.Code != 403 {
					t.Fatalf("view only: %d %s", w.Code, w.Body)
				}
				body := jsonBody(t, w)
				contract.Assert(t, body, "ErrorResponse")
				if body["message"] != "你沒有權限使用這個功能" {
					t.Errorf("403 message %v", body["message"])
				}
				if !varies(w) {
					t.Error("403: no Vary: X-Brume-Form")
				}
			}

			// Without view nothing opens.
			a = resourceAdmin(t, admin, abilities{"orders.create": true, "orders.update": true}, &ordersResource{src: newMemSource(source.Record{"customer": "Ann"})})
			if w := withTokenBody(a, rt.method, rt.target, rt.body, formHdr); w.Code != 403 {
				t.Errorf("no view: %d %s", w.Code, w.Body)
			}

			// The route's own ability (and view) is enough.
			allowed := abilities{"orders.view": true}
			if rt.ability != "" {
				allowed["orders."+rt.ability] = true
			}
			a = resourceAdmin(t, admin, allowed, &ordersResource{src: newMemSource(source.Record{"customer": "Ann"})})
			w = withTokenBody(a, rt.method, rt.target, rt.body, formHdr)
			if w.Code != rt.want {
				t.Fatalf("allowed: %d %s", w.Code, w.Body)
			}
			if rt.ability != "" && !varies(w) {
				t.Error("200: no Vary: X-Brume-Form")
			}
		})
	}

	// A wrong method answers 405 with Allow.
	a := resourceAdmin(t, admin, everything, &ordersResource{src: newMemSource(source.Record{"customer": "Ann"})})
	for _, c := range []struct{ method, target, allow string }{
		{"GET", "/admin/orders/1", "PUT"},
		{"POST", "/admin/orders/1/edit", "GET, HEAD"},
		{"POST", "/admin/orders/create", "GET, HEAD, PUT"},
		{"DELETE", "/admin/orders", "GET, HEAD, POST"},
		{"PATCH", "/admin/orders/1", "PUT"},
	} {
		w := withToken(a, c.method, c.target, formHdr)
		if w.Code != 405 || w.Header().Get("Allow") != c.allow {
			t.Errorf("%s %s: %d Allow %q, want 405 %q", c.method, c.target, w.Code, w.Header().Get("Allow"), c.allow)
		}
	}
	// A record path with more segments is no route.
	if w := do(a, "GET", "/admin/orders/1/edit/more", formHdr); w.Code != 404 {
		t.Errorf("deeper path: %d", w.Code)
	}
}

// Without a permission key the view check is skipped (G2's rule), but create and update are
// still asked of the Authorizer, with an empty key.
func TestResourceWithoutKeyAsksAbilities(t *testing.T) {
	cfg := testConfig(admin)
	cfg.Authorizer = abilities{".update": true}
	a := newTestAdmin(t, cfg)
	a.Resource("orders", "訂單", &ordersResource{src: newMemSource(source.Record{"customer": "Ann"})})
	if w := do(a, "GET", "/admin/orders", formHdr); w.Code != 200 {
		t.Errorf("list: %d %s", w.Code, w.Body)
	}
	if w := do(a, "GET", "/admin/orders/1/edit", formHdr); w.Code != 200 {
		t.Errorf("edit: %d %s", w.Code, w.Body)
	}
	if w := do(a, "GET", "/admin/orders/create", formHdr); w.Code != 403 {
		t.Errorf("create: %d %s", w.Code, w.Body)
	}
}

func TestFormDialogJSONvsPage(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann", "amount": int64(120)})
	a := resourceAdmin(t, admin, everything, &ordersResource{src: src})

	// The dialog: JSON {schemaVersion, page}.
	w := do(a, "GET", "/admin/orders/create", formHdr)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") || !varies(w) {
		t.Fatalf("dialog: %d %q %v %s", w.Code, w.Header().Get("Content-Type"), w.Header().Values("Vary"), w.Body)
	}
	body := jsonBody(t, w)
	contract.Assert(t, body, "PageEnvelope")
	if body["schemaVersion"] != SchemaVersion {
		t.Errorf("schemaVersion %v", body["schemaVersion"])
	}
	pg := body["page"].(map[string]any)
	for k, want := range map[string]any{
		"type": "form", "title": "新增訂單", "formId": "brume.orders", "mode": "create", "presentation": "modal",
		"listUrl": "/admin/orders", "uploadUrl": "/admin/orders/_brume/upload",
		"submit": map[string]any{"method": "post", "url": "/admin/orders", "label": "儲存"},
	} {
		if !reflect.DeepEqual(pg[k], want) {
			t.Errorf("create %s = %#v, want %#v", k, pg[k], want)
		}
	}

	// The page: the same FormPage as an Inertia page.
	w = do(a, "GET", "/admin/orders/1/edit", inertiaHdr)
	if w.Code != 200 || !varies(w) {
		t.Fatalf("page: %d %v", w.Code, w.Header().Values("Vary"))
	}
	p := pageOf(t, w)
	contract.Assert(t, p.Props["envelope"], "PageEnvelope")
	pg = envelopePage(t, p)
	for k, want := range map[string]any{
		"type": "form", "title": "編輯訂單", "formId": "brume.orders", "mode": "edit",
		"record": map[string]any{"id": 1.0}, "uploadUrl": "/admin/orders/1/_brume/upload",
		"submit": map[string]any{"method": "put", "url": "/admin/orders/1", "label": "儲存"},
		"values": map[string]any{"customer": "Ann", "amount": 120.0},
	} {
		if !reflect.DeepEqual(pg[k], want) {
			t.Errorf("edit %s = %#v, want %#v", k, pg[k], want)
		}
	}
	// A plain load renders the shell.
	if w := do(a, "GET", "/admin/orders/1/edit", nil); w.Code != 200 || envelopePage(t, pageOf(t, w))["type"] != "form" {
		t.Errorf("plain GET: %d", w.Code)
	}

	// formId does not depend on the prefix.
	cfg := testConfig(admin)
	cfg.Prefix = "/back"
	b := newTestAdmin(t, cfg)
	b.Resource("shop/orders", "訂單", &ordersResource{src: src})
	pg = jsonBody(t, do(b, "GET", "/back/shop/orders/create", formHdr))["page"].(map[string]any)
	if pg["formId"] != "brume.shop.orders" || pg["submit"].(map[string]any)["url"] != "/back/shop/orders" {
		t.Errorf("prefixed: formId %v submit %v", pg["formId"], pg["submit"])
	}
}

func TestCreatableFalse(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"})
	a := resourceAdmin(t, admin, everything, noCreate{&ordersResource{src: src}})
	for _, c := range []struct{ method, target string }{{"GET", "/admin/orders/create"}, {"POST", "/admin/orders"}} {
		w := withTokenBody(a, c.method, c.target, saveBody(map[string]any{"customer": "x"}), formHdr)
		if w.Code != 404 || jsonBody(t, w)["message"] != "網址可能打錯了，或這個頁面已經移除。" {
			t.Errorf("%s %s: %d %s", c.method, c.target, w.Code, w.Body)
		}
	}
	pg := envelopePage(t, pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr)))
	if _, ok := pg["resource"].(map[string]any)["createUrl"]; ok {
		t.Errorf("createUrl without Creatable: %v", pg["resource"])
	}
	// A save offers no create.
	w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "Bob"}), formHdr)
	if urls := jsonBody(t, w)["urls"].(map[string]any); urls["create"] != nil {
		t.Errorf("urls %v", urls)
	}
}

func TestEditMissingRecord404JSON(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"})
	a := resourceAdmin(t, admin, everything, &ordersResource{src: src})
	for _, c := range []struct{ method, target string }{
		{"GET", "/admin/orders/99/edit"},
		{"GET", "/admin/orders/abc/edit"},
		{"PUT", "/admin/orders/99"},
		{"PUT", "/admin/orders/-1"},
	} {
		w := withTokenBody(a, c.method, c.target, saveBody(map[string]any{"customer": "x"}), formHdr)
		if w.Code != 404 || !varies(w) {
			t.Fatalf("%s %s: %d %v %s", c.method, c.target, w.Code, w.Header().Values("Vary"), w.Body)
		}
		body := jsonBody(t, w)
		contract.Assert(t, body, "ErrorResponse")
		if body["message"] != "網址可能打錯了，或這個頁面已經移除。" {
			t.Errorf("%s %s: message %v", c.method, c.target, body["message"])
		}
	}
	// Without the header a page load gets the 404 page.
	if w := do(a, "GET", "/admin/orders/99/edit", inertiaHdr); w.Code != 404 || envelopePage(t, pageOf(t, w))["status"] != 404.0 {
		t.Errorf("page 404: %d", w.Code)
	}
}

func TestValuesMustBeObject(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"})
	a := resourceAdmin(t, admin, everything, &ordersResource{src: src})
	for _, body := range []string{`{"values":[]}`, `{"values":"x"}`, `{}`, `[]`, `{"values":null}`} {
		for _, c := range []struct{ method, target string }{{"POST", "/admin/orders"}, {"PUT", "/admin/orders/1"}} {
			w := withTokenBody(a, c.method, c.target, body, formHdr)
			if w.Code != 422 {
				t.Fatalf("%s %s: %d %s", c.method, body, w.Code, w.Body)
			}
			got := jsonBody(t, w)
			contract.Assert(t, got, "ErrorResponse")
			want := map[string]any{"message": "Values must be an object.", "errors": map[string]any{"values": []any{"Values must be an object."}}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s %s: %v", c.method, body, got)
			}
		}
	}
	if len(src.rows) != 1 || src.row(1)["customer"] != "Ann" {
		t.Errorf("rows changed: %v", src.rows)
	}
}

func TestStoreAndUpdateFlow(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann", "amount": int64(10)})
	res := &ordersResource{src: src}
	var savedRec source.Record
	var submittedRaw map[string]any
	res.hooks = func(f *form.Form) {
		f.Submitted(func(ctx context.Context, raw map[string]any) (*bpage.Feedback, error) {
			submittedRaw = raw
			src.note(ctx, "submitted")
			return nil, nil
		})
		f.Saving(func(ctx context.Context, rec source.Record, values map[string]any) (*bpage.Feedback, error) {
			src.note(ctx, "saving")
			if f.Record() == nil {
				rec["created_at"] = "2026-12-12 10:00:00"
			}
			values["customer"] = strings.ToUpper(values["customer"].(string))
			return nil, nil
		})
		f.Saved(func(ctx context.Context, rec source.Record) (*bpage.Feedback, error) {
			src.note(ctx, "saved")
			savedRec = rec
			return nil, nil
		})
	}
	a := resourceAdmin(t, admin, everything, res)

	// Store.
	src.log = nil
	w := withTokenBody(a, "POST", "/admin/orders", saveBody(map[string]any{"customer": "  zoe ", "amount": 5, "junk": "x"}), formHdr)
	if w.Code != 200 {
		t.Fatalf("store: %d %s", w.Code, w.Body)
	}
	body := jsonBody(t, w)
	contract.Assert(t, body, "FormSubmitResponse")
	want := map[string]any{
		"id":       2.0,
		"feedback": map[string]any{"toast": map[string]any{"type": "success", "message": "已新增訂單"}},
		"urls":     map[string]any{"list": "/admin/orders", "edit": "/admin/orders/2/edit", "create": "/admin/orders/create"},
	}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("store body %v", body)
	}
	if got, want := src.log, []string{"form", "begin", "form", "submitted(tx)", "saving(tx)", "create(tx)", "saved(tx)", "commit"}; !reflect.DeepEqual(got, want) {
		t.Errorf("store order %v, want %v", got, want)
	}
	// Submitted sees the normalized raw values (trimmed, undeclared keys kept).
	if submittedRaw["customer"] != "zoe" || submittedRaw["junk"] != "x" {
		t.Errorf("submitted raw %v", submittedRaw)
	}
	// Only declared fields plus what Saving set on the record are written.
	if got := src.row(2); !reflect.DeepEqual(got, source.Record{"id": int64(2), "customer": "ZOE", "amount": int64(5), "created_at": "2026-12-12 10:00:00"}) {
		t.Errorf("stored %v", got)
	}
	if savedRec["id"] != int64(2) || savedRec["customer"] != "ZOE" {
		t.Errorf("saved hook record %v", savedRec)
	}

	// Update: the record is re-read inside the transaction.
	src.log = nil
	w = withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "bob"}), formHdr)
	if w.Code != 200 {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	body = jsonBody(t, w)
	contract.Assert(t, body, "FormSubmitResponse")
	if body["id"] != 1.0 || body["feedback"].(map[string]any)["toast"].(map[string]any)["message"] != "已儲存變更" {
		t.Errorf("update body %v", body)
	}
	if got, want := src.log, []string{"find 1", "form", "begin", "find 1(tx)", "form", "submitted(tx)", "saving(tx)", "update 1(tx)", "saved(tx)", "commit"}; !reflect.DeepEqual(got, want) {
		t.Errorf("update order %v, want %v", got, want)
	}
	// amount was not submitted, so it is not written.
	if got := src.row(1); got["customer"] != "BOB" || got["amount"] != int64(10) || got["created_at"] != nil {
		t.Errorf("updated %v", got)
	}

	// The request's after is ignored: the answer is the same.
	w = withTokenBody(a, "PUT", "/admin/orders/1", `{"values":{"customer":"bob"},"after":"bogus"}`, formHdr)
	if w.Code != 200 {
		t.Errorf("after ignored: %d %s", w.Code, w.Body)
	}
}

// Saving's changes are validated again: an invalid value is a 422 and nothing is written.
func TestSavingMutationRevalidated(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"})
	res := &ordersResource{src: src}
	res.hooks = func(f *form.Form) {
		f.Saving(func(_ context.Context, rec source.Record, values map[string]any) (*bpage.Feedback, error) {
			rec["touched"] = true
			values["customer"] = strings.Repeat("x", 51)
			values["amount"] = -1
			return nil, nil
		})
	}
	a := resourceAdmin(t, admin, everything, res)
	for _, c := range []struct{ method, target string }{{"POST", "/admin/orders"}, {"PUT", "/admin/orders/1"}} {
		src.log = nil
		w := withTokenBody(a, c.method, c.target, saveBody(map[string]any{"customer": "ok"}), formHdr)
		if w.Code != 422 {
			t.Fatalf("%s: %d %s", c.method, w.Code, w.Body)
		}
		body := jsonBody(t, w)
		contract.Assert(t, body, "ErrorResponse")
		errs := body["errors"].(map[string]any)
		if errs["customer"] == nil || errs["amount"] == nil {
			t.Errorf("%s: errors %v", c.method, errs)
		}
		if !strings.HasSuffix(body["message"].(string), " (and 1 more error)") {
			t.Errorf("%s: message %v", c.method, body["message"])
		}
		if src.log[len(src.log)-1] != "rollback" {
			t.Errorf("%s: not rolled back: %v", c.method, src.log)
		}
	}
	if len(src.rows) != 1 || src.row(1)["customer"] != "Ann" || src.row(1)["touched"] != nil {
		t.Errorf("rows %v", src.rows)
	}
}

// A first validation failure is the real 422 body, keyed by field path.
func TestStoreValidationError(t *testing.T) {
	src := newMemSource()
	a := resourceAdmin(t, admin, everything, &ordersResource{src: src})
	w := withTokenBody(a, "POST", "/admin/orders", saveBody(map[string]any{"customer": "   "}), formHdr)
	if w.Code != 422 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	body := jsonBody(t, w)
	contract.Assert(t, body, "ErrorResponse")
	if want := map[string]any{"message": "客戶 為必填。", "errors": map[string]any{"customer": []any{"客戶 為必填。"}}}; !reflect.DeepEqual(body, want) {
		t.Errorf("body %v", body)
	}
	if len(src.rows) != 0 {
		t.Errorf("rows %v", src.rows)
	}
}

// A hook refusing with a ValidationError is a 422 with exactly its keys; anything else is a 500.
// Either way the save is rolled back.
func TestHookErrors(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"})
	var savedErr error
	res := &ordersResource{src: src}
	res.hooks = func(f *form.Form) {
		f.Saved(func(context.Context, source.Record) (*bpage.Feedback, error) { return nil, savedErr })
	}
	a := resourceAdmin(t, admin, everything, res)

	savedErr = fmt.Errorf("wrapped: %w", bpage.Invalid("stock", "庫存不足"))
	w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "Bob"}), formHdr)
	body := jsonBody(t, w)
	contract.Assert(t, body, "ErrorResponse")
	if w.Code != 422 || !reflect.DeepEqual(body, map[string]any{"message": "庫存不足", "errors": map[string]any{"stock": []any{"庫存不足"}}}) {
		t.Errorf("422: %d %v", w.Code, body)
	}

	savedErr = errors.New("boom")
	w = withTokenBody(a, "POST", "/admin/orders", saveBody(map[string]any{"customer": "Cat"}), formHdr)
	if w.Code != 500 {
		t.Errorf("500: %d %s", w.Code, w.Body)
	}
	contract.Assert(t, jsonBody(t, w), "ErrorResponse")
	if len(src.rows) != 1 || src.row(1)["customer"] != "Ann" {
		t.Errorf("rows %v", src.rows)
	}
}

func TestCancelledFeedback(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"})
	var submitted, saving *bpage.Feedback
	res := &ordersResource{src: src}
	res.hooks = func(f *form.Form) {
		f.Submitted(func(context.Context, map[string]any) (*bpage.Feedback, error) { return submitted, nil })
		f.Saving(func(_ context.Context, rec source.Record, _ map[string]any) (*bpage.Feedback, error) {
			rec["customer"] = "changed"
			return saving, nil
		})
	}
	a := resourceAdmin(t, admin, everything, res)

	submitted = bpage.Toast("info", "先不要")
	w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "Bob"}), formHdr)
	body := jsonBody(t, w)
	contract.Assert(t, body, "FormSubmitResponse")
	if w.Code != 200 || !reflect.DeepEqual(body, map[string]any{"cancelled": true, "feedback": map[string]any{"toast": map[string]any{"type": "info", "message": "先不要"}}}) {
		t.Errorf("submitted cancel: %d %v", w.Code, body)
	}

	submitted, saving = nil, &bpage.Feedback{}
	w = withTokenBody(a, "POST", "/admin/orders", saveBody(map[string]any{"customer": "Cat"}), formHdr)
	if w.Body.String() != `{"cancelled":true,"feedback":{}}`+"\n" {
		t.Errorf("saving cancel: %d %s", w.Code, w.Body)
	}
	contract.Assert(t, jsonBody(t, w), "FormSubmitResponse")
	if len(src.rows) != 1 || src.row(1)["customer"] != "Ann" {
		t.Errorf("rows %v", src.rows)
	}
}

// A Saved feedback is the base of the answer: its toast wins over the default one.
func TestSavedFeedbackMerged(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"})
	var fb *bpage.Feedback
	res := &ordersResource{src: src}
	res.hooks = func(f *form.Form) {
		f.Saved(func(context.Context, source.Record) (*bpage.Feedback, error) { return fb, nil })
	}
	a := resourceAdmin(t, admin, everything, res)
	fb = (&bpage.Feedback{}).Redirect("/admin/elsewhere")
	body := jsonBody(t, withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "Bob"}), formHdr))
	contract.Assert(t, body, "FormSubmitResponse")
	if want := map[string]any{"redirect": "/admin/elsewhere", "toast": map[string]any{"type": "success", "message": "已儲存變更"}}; !reflect.DeepEqual(body["feedback"], want) {
		t.Errorf("feedback %v", body["feedback"])
	}
	fb = bpage.Toast("warning", "已儲存，但庫存偏低")
	body = jsonBody(t, withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "Bob"}), formHdr))
	if want := map[string]any{"toast": map[string]any{"type": "warning", "message": "已儲存，但庫存偏低"}}; !reflect.DeepEqual(body["feedback"], want) {
		t.Errorf("feedback %v", body["feedback"])
	}
}

func TestSaveResponseURLsPerPermission(t *testing.T) {
	for _, c := range []struct {
		name        string
		allowed     abilities
		method, url string
		urls        map[string]any
	}{
		{"update only", abilities{"orders.view": true, "orders.update": true}, "PUT", "/admin/orders/1",
			map[string]any{"list": "/admin/orders", "edit": "/admin/orders/1/edit"}},
		{"create only", abilities{"orders.view": true, "orders.create": true}, "POST", "/admin/orders",
			map[string]any{"list": "/admin/orders", "edit": "/admin/orders/2/edit", "create": "/admin/orders/create"}},
		{"both", everything, "PUT", "/admin/orders/1",
			map[string]any{"list": "/admin/orders", "edit": "/admin/orders/1/edit", "create": "/admin/orders/create"}},
	} {
		a := resourceAdmin(t, admin, c.allowed, &ordersResource{src: newMemSource(source.Record{"customer": "Ann"})})
		w := withTokenBody(a, c.method, c.url, saveBody(map[string]any{"customer": "Bob"}), formHdr)
		body := jsonBody(t, w)
		contract.Assert(t, body, "FormSubmitResponse")
		if w.Code != 200 || !reflect.DeepEqual(body["urls"], c.urls) {
			t.Errorf("%s: %d urls %v", c.name, w.Code, body["urls"])
		}
	}
}

func TestListResourceWiring(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"}, source.Record{"customer": "Bob"})
	a := resourceAdmin(t, admin, everything, &ordersResource{src: src})
	p := pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr))
	contract.Assert(t, p.Props["envelope"], "PageEnvelope")
	pg := envelopePage(t, p)
	if pg["title"] != "訂單" {
		t.Errorf("title %v", pg["title"])
	}
	want := map[string]any{"name": "訂單", "createUrl": "/admin/orders/create", "editUrl": "/admin/orders/{id}/edit", "presentation": "modal"}
	if !reflect.DeepEqual(pg["resource"], want) {
		t.Errorf("resource %v", pg["resource"])
	}
	rows := pg["rows"].([]any)
	if meta := rows[1].(map[string]any)["_meta"].(map[string]any); meta["editUrl"] != "/admin/orders/2/edit" {
		t.Errorf("row _meta %v", meta)
	}

	// Without create there is no createUrl; without update no editUrl anywhere.
	a = resourceAdmin(t, admin, abilities{"orders.view": true}, &ordersResource{src: src})
	p = pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr))
	contract.Assert(t, p.Props["envelope"], "PageEnvelope")
	pg = envelopePage(t, p)
	if !reflect.DeepEqual(pg["resource"], map[string]any{"name": "訂單", "presentation": "modal"}) {
		t.Errorf("view-only resource %v", pg["resource"])
	}
	for _, row := range pg["rows"].([]any) {
		if meta, ok := row.(map[string]any)["_meta"].(map[string]any); ok && meta["editUrl"] != nil {
			t.Errorf("view-only row _meta %v", meta)
		}
	}

	// A plain Admin.Grid page has neither.
	b := newTestAdmin(t, testConfig(admin))
	ordersGrid(b, newFakeSource(2))
	pg = envelopePage(t, pageOf(t, do(b, "GET", "/admin/orders", inertiaHdr)))
	if _, ok := pg["resource"]; ok {
		t.Errorf("plain grid resource %v", pg["resource"])
	}
	for _, row := range pg["rows"].([]any) {
		if _, ok := row.(map[string]any)["_meta"]; ok {
			t.Errorf("plain grid row %v", row)
		}
	}
}

// A Form that refuses a row (ErrForbidden, ErrNotFound) is that answer, 403 or 404 as every
// other Resource route's, and rolls the earlier rows back; any other error stays a 500.
func TestDeleteFormRefusalRollsBack(t *testing.T) {
	for _, c := range []struct {
		name    string
		err     error
		code    int
		message string
	}{
		{"forbidden", ErrForbidden, 403, "你沒有權限使用這個功能"},
		{"not found", fmt.Errorf("order 2: %w", ErrNotFound), 404, "網址可能打錯了，或這個頁面已經移除。"},
		{"other", errors.New("boom"), 500, "系統發生錯誤"},
	} {
		src := newMemSource(source.Record{"customer": "Ann"}, source.Record{"customer": "Bob"})
		res := &ordersResource{src: src}
		res.refuse = func(rec source.Record) error {
			if rec != nil && rec["customer"] == "Bob" {
				return c.err
			}
			return nil
		}
		a := resourceAdmin(t, admin, everything, res)
		src.log = nil
		w := withTokenBody(a, "POST", "/admin/orders/_brume/actions/delete", `{"target":"batch","ids":[1,2]}`, formHdr)
		body := jsonBody(t, w)
		contract.Assert(t, body, "ErrorResponse")
		if w.Code != c.code || body["message"] != c.message || body["errors"] != nil {
			t.Errorf("%s: %d %v", c.name, w.Code, body)
		}
		if len(src.rows) != 2 || src.log[len(src.log)-1] != "rollback" {
			t.Errorf("%s: not rolled back: rows %v log %v", c.name, src.rows, src.log)
		}
	}
}

func TestDeleteRunsFormHooksInTx(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"}, source.Record{"customer": "Bob"}, source.Record{"customer": "Cat"})
	res := &ordersResource{src: src}
	res.hooks = func(f *form.Form) {
		f.Deleting(func(ctx context.Context, rec source.Record) (*bpage.Feedback, error) {
			src.note(ctx, fmt.Sprintf("deleting %v", rec["id"]))
			if rec["customer"] == "Bob" {
				return bpage.Toast("error", "Bob 不能刪"), nil
			}
			return nil, nil
		})
		f.Deleted(func(ctx context.Context, rec source.Record) error {
			src.note(ctx, fmt.Sprintf("deleted %v", rec["id"]))
			return nil
		})
	}
	a := resourceAdmin(t, admin, everything, res)

	// Bob refuses: Ann's earlier delete is rolled back and the refusal is the answer.
	src.log = nil
	w := withTokenBody(a, "POST", "/admin/orders/_brume/actions/delete", `{"target":"batch","ids":[1,2,3]}`, formHdr)
	body := jsonBody(t, w)
	contract.Assert(t, body, "ActionResponse")
	if w.Code != 200 || !reflect.DeepEqual(body["feedback"], map[string]any{"toast": map[string]any{"type": "error", "message": "Bob 不能刪"}}) {
		t.Errorf("refused: %d %v", w.Code, body)
	}
	if len(src.rows) != 3 {
		t.Errorf("rows after refusal %v", src.rows)
	}
	want := []string{"begin", "form", "deleting 1(tx)", "delete 1(tx)", "deleted 1(tx)", "form", "deleting 2(tx)", "rollback"}
	if got := src.log[len(src.log)-len(want):]; !reflect.DeepEqual(got, want) {
		t.Errorf("refused order %v, want suffix %v", src.log, want)
	}

	// Without a refusal every row goes, with the G2 count toast.
	src.log = nil
	w = withTokenBody(a, "POST", "/admin/orders/_brume/actions/delete", `{"target":"batch","ids":[1,3]}`, formHdr)
	body = jsonBody(t, w)
	contract.Assert(t, body, "ActionResponse")
	if w.Code != 200 || !reflect.DeepEqual(body["feedback"], map[string]any{"toast": map[string]any{"type": "success", "message": "已刪除 2 筆"}, "refresh": true}) {
		t.Errorf("deleted: %d %v", w.Code, body)
	}
	if len(src.rows) != 1 || src.row(2) == nil {
		t.Errorf("rows %v", src.rows)
	}
	if src.log[len(src.log)-1] != "commit" {
		t.Errorf("not committed: %v", src.log)
	}

	// A Deleting ValidationError is a 422 and rolls back.
	res.hooks = func(f *form.Form) {
		f.Deleting(func(context.Context, source.Record) (*bpage.Feedback, error) {
			return nil, bpage.Invalid("customer", "還有未出貨的商品")
		})
	}
	w = withTokenBody(a, "POST", "/admin/orders/_brume/actions/delete", `{"target":"row","ids":[2]}`, formHdr)
	body = jsonBody(t, w)
	contract.Assert(t, body, "ErrorResponse")
	if w.Code != 422 || body["message"] != "還有未出貨的商品" || src.row(2) == nil {
		t.Errorf("422: %d %v", w.Code, body)
	}
}

// logChildren is a ChildStore that notes its Save in the source's log.
type logChildren struct{ src *memSource }

func (logChildren) Children(context.Context, string, string) ([]source.Child, error) {
	return nil, nil
}

func (l logChildren) Save(ctx context.Context, _ string, _ source.ChildDiff) error {
	l.src.note(ctx, "relations")
	return nil
}

// SaveRelations runs before Saved: a Saved hook sees the relation stores already written, all in
// the form's transaction.
func TestSavedSeesRelationsWritten(t *testing.T) {
	src := newMemSource()
	res := &ordersResource{src: src}
	res.hooks = func(f *form.Form) {
		f.Repeater("lines", "明細", func(r *form.Form) { r.Text("sku", "貨號") }).HasMany(logChildren{src})
		f.Saved(func(ctx context.Context, _ source.Record) (*bpage.Feedback, error) {
			src.note(ctx, "saved")
			return nil, nil
		})
	}
	a := resourceAdmin(t, admin, everything, res)
	src.log = nil
	w := withTokenBody(a, "POST", "/admin/orders", saveBody(map[string]any{"customer": "zoe", "lines": []any{map[string]any{"_brume": map[string]any{"key": "n"}, "sku": "A"}}}), formHdr)
	if w.Code != 200 {
		t.Fatalf("store: %d %s", w.Code, w.Body)
	}
	if got, want := src.log, []string{"form", "begin", "form", "create(tx)", "relations(tx)", "saved(tx)", "commit"}; !reflect.DeepEqual(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

type detailOrders struct{ *ordersResource }

func (o detailOrders) Show(_ *http.Request, row source.Record) (PageNode, error) {
	return CustomPage("訂單", bpage.Card("Customer", bpage.Text(row["customer"].(string)))), nil
}
func TestResourceDetail(t *testing.T) {
	res := detailOrders{&ordersResource{src: newMemSource(source.Record{"customer": "Ann", "secret": "private"})}}
	a := resourceAdmin(t, admin, everything, res)
	for path, want := range map[string]int{"/admin/orders": 200, "/admin/orders/show/1": 200, "/admin/orders/show/999": 404} {
		w := do(a, "GET", path, inertiaHdr)
		if w.Code != want || strings.Contains(w.Body.String(), "private") || want == 200 && !strings.Contains(w.Body.String(), "Ann") {
			t.Fatalf("%s %d %.150s", path, w.Code, w.Body.String())
		}
	}
	a = resourceAdmin(t, admin, abilities{}, res)
	if w := do(a, "GET", "/admin/orders/show/1", inertiaHdr); w.Code != 403 {
		t.Fatal(w.Code)
	}
}
