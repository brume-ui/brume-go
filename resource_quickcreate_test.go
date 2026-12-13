package brume

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// quickOrders is ordersResource whose list declares brume-laravel's workbench quick create:
// 客戶 (required, at most 50) and 金額 (required, at least 0).
type quickOrders struct{ *ordersResource }

func (q quickOrders) Grid(r *http.Request, g *grid.Grid) error {
	g.QuickCreate(func(f *form.Form) {
		f.Text("customer", "客戶").Required().MaxLength(50)
		f.Currency("amount", "金額").Required().Min(0)
		f.Saving(func(ctx context.Context, rec source.Record, _ map[string]any) (*bpage.Feedback, error) {
			q.src.note(ctx, "quick saving")
			rec["status"] = "待付款"
			return nil, nil
		})
	})
	return q.ordersResource.Grid(r, g)
}

type quickNoCreate struct{ quickOrders }

func (quickNoCreate) Creatable(*http.Request) bool { return false }

func TestQuickCreateFlow(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"})
	res := quickOrders{&ordersResource{src: src}}
	a := resourceAdmin(t, admin, everything, res)

	// The list offers it, posting to the list's quick-create endpoint.
	p := pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr))
	contract.Assert(t, p.Props["envelope"], "PageEnvelope")
	qc, ok := envelopePage(t, p)["quickCreate"].(map[string]any)
	if !ok || qc["label"] != "快速新增" || qc["submitUrl"] != "/admin/orders/_brume/quick-create" || len(qc["fields"].([]any)) != 2 {
		t.Fatalf("quickCreate %v", envelopePage(t, p)["quickCreate"])
	}

	// values must be an object; the fields validate (unprefixed keys).
	w := withTokenBody(a, "POST", "/admin/orders/_brume/quick-create", `{}`, formHdr)
	body := jsonBody(t, w)
	contract.Assert(t, body, "ErrorResponse")
	if w.Code != 422 || !reflect.DeepEqual(body["errors"], map[string]any{"values": []any{"Values must be an object."}}) {
		t.Errorf("no values: %d %v", w.Code, body)
	}
	w = withTokenBody(a, "POST", "/admin/orders/_brume/quick-create", saveBody(map[string]any{"customer": "Bob", "amount": ""}), formHdr)
	body = jsonBody(t, w)
	contract.Assert(t, body, "ErrorResponse")
	if errs, _ := body["errors"].(map[string]any); w.Code != 422 || errs["amount"] == nil || len(errs) != 1 {
		t.Errorf("empty amount: %d %v", w.Code, body)
	}
	if len(src.rows) != 1 {
		t.Fatalf("rows after 422: %v", src.rows)
	}

	// A valid one is saved by the Resource's save in one transaction, with the quick form's own
	// hooks, and answered as a create is.
	src.log = nil
	w = withTokenBody(a, "POST", "/admin/orders/_brume/quick-create", saveBody(map[string]any{"customer": " Bob ", "amount": "80"}), formHdr)
	body = jsonBody(t, w)
	contract.Assert(t, body, "FormSubmitResponse")
	want := map[string]any{
		"id":       float64(2),
		"feedback": map[string]any{"toast": map[string]any{"type": "success", "message": "已新增訂單"}},
		"urls":     map[string]any{"list": "/admin/orders", "edit": "/admin/orders/2/edit", "create": "/admin/orders/create"},
	}
	if w.Code != 200 || !reflect.DeepEqual(body, want) {
		t.Errorf("save: %d %v", w.Code, body)
	}
	if rec := src.row(2); rec == nil || rec["customer"] != "Bob" || rec["status"] != "待付款" {
		t.Errorf("stored %v", rec)
	}
	if wantLog := []string{"begin", "quick saving(tx)", "create(tx)", "commit"}; !reflect.DeepEqual(src.log, wantLog) {
		t.Errorf("log %v, want %v", src.log, wantLog)
	}

	// Only POST.
	if w := withTokenBody(a, "GET", "/admin/orders/_brume/quick-create", "", formHdr); w.Code != 405 || w.Header().Get("Allow") != "POST" {
		t.Errorf("GET: %d %q", w.Code, w.Header().Get("Allow"))
	}

	// Without create: no quickCreate and a 403.
	a = resourceAdmin(t, admin, abilities{"orders.view": true, "orders.update": true}, res)
	if pg := envelopePage(t, pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr))); pg["quickCreate"] != nil {
		t.Errorf("without create: %v", pg["quickCreate"])
	}
	w = withTokenBody(a, "POST", "/admin/orders/_brume/quick-create", saveBody(map[string]any{"customer": "Cat", "amount": "1"}), formHdr)
	if body := jsonBody(t, w); w.Code != 403 || body["message"] != "你沒有權限使用這個功能" {
		t.Errorf("without create: %d %v", w.Code, body)
	}

	// A Resource that is not Creatable: no quickCreate and a 404.
	a = resourceAdmin(t, admin, everything, quickNoCreate{res})
	if pg := envelopePage(t, pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr))); pg["quickCreate"] != nil {
		t.Errorf("not creatable: %v", pg["quickCreate"])
	}
	w = withTokenBody(a, "POST", "/admin/orders/_brume/quick-create", saveBody(map[string]any{"customer": "Cat", "amount": "1"}), formHdr)
	if body := jsonBody(t, w); w.Code != 404 || body["message"] != "這個列表沒有提供這項功能。" {
		t.Errorf("not creatable: %d %v", w.Code, body)
	}

	// Under a record there is no quick create.
	a = resourceAdmin(t, admin, everything, res)
	if w := withTokenBody(a, "POST", "/admin/orders/1/_brume/quick-create", saveBody(map[string]any{"customer": "Cat", "amount": "1"}), formHdr); w.Code != 404 {
		t.Errorf("under a record: %d", w.Code)
	}
	if len(src.rows) != 2 {
		t.Errorf("rows %v", src.rows)
	}
}

// A plain Admin.Grid has no Resource save: QuickCreate there offers nothing and its endpoint is a 404.
func TestQuickCreatePlainGrid(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	a.Grid("orders", "Orders", func(_ *http.Request, g *grid.Grid) error {
		g.Source(newMemSource(source.Record{"customer": "Ann"}))
		g.Column("customer", "客戶")
		g.QuickCreate(func(f *form.Form) { f.Text("customer", "客戶") })
		return nil
	})
	if pg := envelopePage(t, pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr))); pg["quickCreate"] != nil {
		t.Errorf("plain grid: %v", pg["quickCreate"])
	}
	if w := withTokenBody(a, "POST", "/admin/orders/_brume/quick-create", saveBody(map[string]any{"customer": "Cat"}), formHdr); w.Code != 404 {
		t.Errorf("plain grid endpoint: %d", w.Code)
	}
}

// quickShift's quick create holds G4a types whose stored form differs from what is submitted.
type quickShift struct{ *ordersResource }

func (q quickShift) Grid(r *http.Request, g *grid.Grid) error {
	g.QuickCreate(func(f *form.Form) {
		f.Text("customer", "客戶").Required()
		f.Time("at", "時間")
		f.Color("tint", "顏色")
		f.Month("month", "月份")
		f.Range("band", "區間", "lo", "hi").Decimals(2)
	})
	return q.ordersResource.Grid(r, g)
}

// Quick create saves through the Resource's save, so its values are stored as a form's are
// (Field::fill, which applies canonicalInput).
func TestQuickCreateStoresCanonical(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"})
	a := resourceAdmin(t, admin, everything, quickShift{&ordersResource{src: src}})
	w := withTokenBody(a, "POST", "/admin/orders/_brume/quick-create", saveBody(map[string]any{
		"customer": "Bob", "at": "22:00", "tint": "#ABC", "month": "3", "band": map[string]any{"start": "1.5", "end": "2"}}), formHdr)
	if w.Code != 200 {
		t.Fatalf("%d %v", w.Code, jsonBody(t, w))
	}
	rec := src.row(2)
	for col, want := range map[string]any{"at": "22:00:00", "tint": "#aabbcc", "month": int64(3), "lo": "1.50", "hi": "2.00"} {
		if rec[col] != want {
			t.Errorf("%s = %#v, want %#v", col, rec[col], want)
		}
	}
}
