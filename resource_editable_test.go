package brume

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// editableOrders is the 訂單 Resource whose EditableRows refuses Bob's order; allEditable makes
// EditableRows return nil (every row).
type editableOrders struct {
	*ordersResource
	allEditable bool
	asked       int // how many times a row was judged
}

func (e *editableOrders) EditableRows(*http.Request) func(rec source.Record) bool {
	if e.allEditable {
		return nil
	}
	return func(rec source.Record) bool {
		e.asked++
		return rec["customer"] != "Bob"
	}
}

func editableAdmin(t *testing.T, authz auth.Authorizer) (*Admin, *editableOrders) {
	t.Helper()
	src := newMemSource(source.Record{"customer": "Ann"}, source.Record{"customer": "Bob"})
	res := &editableOrders{ordersResource: remoteOrders(src)}
	return resourceAdmin(t, admin, authz, res), res
}

// Each edit form endpoint, in Laravel's order: the route permission, the record (404), then
// EditableRows (403). An editable row passes.
func TestEditableRowsGatesEditEndpoints(t *testing.T) {
	const forbidden = "你沒有權限使用這個功能"
	const notFound = "網址可能打錯了，或這個頁面已經移除。"
	uploadParts := []part{{name: "field", content: "customer"}, {name: "file", filename: "a.png", content: "x"}}
	endpoints := []struct {
		name string
		send func(a *Admin, id string) (code int, body map[string]any, vary bool)
		ok   int // an editable row's answer
	}{
		{"edit dialog", func(a *Admin, id string) (int, map[string]any, bool) {
			w := do(a, "GET", "/admin/orders/"+id+"/edit", formHdr)
			return w.Code, jsonBody(t, w), varies(w)
		}, 200},
		{"update", func(a *Admin, id string) (int, map[string]any, bool) {
			w := withTokenBody(a, "PUT", "/admin/orders/"+id, saveBody(map[string]any{"customer": "Zed"}), formHdr)
			return w.Code, jsonBody(t, w), varies(w)
		}, 200},
		{"record form-options", func(a *Admin, id string) (int, map[string]any, bool) {
			w := do(a, "GET", "/admin/orders/"+id+"/_brume/form-options?field=customer_id", jsonHdr)
			return w.Code, jsonBody(t, w), varies(w)
		}, 200},
		{"record upload", func(a *Admin, id string) (int, map[string]any, bool) {
			w := postUpload(a, "/admin/orders/"+id+"/_brume/upload", uploadParts...)
			return w.Code, jsonBody(t, w), varies(w)
		}, 422}, // past the gate: the form has no upload field
	}
	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			a, res := editableAdmin(t, everything)
			code, body, vary := ep.send(a, "2")
			if code != 403 || body["message"] != forbidden || !vary {
				t.Errorf("refused row: %d %v vary %v", code, body, vary)
			}
			contract.Assert(t, body, "ErrorResponse")
			asked := res.asked
			if code, body, _ := ep.send(a, "99"); code != 404 || body["message"] != notFound {
				t.Errorf("missing row: %d %v", code, body)
			}
			if res.asked != asked {
				t.Error("EditableRows asked about a missing row")
			}
			if code, body, _ := ep.send(a, "1"); code != ep.ok {
				t.Errorf("editable row: %d %v", code, body)
			}
			// The route permission comes first: without update, a missing row is a 403.
			if ep.name != "record form-options" { // view only, as in Laravel
				b, _ := editableAdmin(t, abilities{"orders.view": true})
				if code, _, _ := ep.send(b, "99"); code != 403 {
					t.Errorf("no update, missing row: %d", code)
				}
			}
		})
	}

	// The refused save wrote nothing.
	a, res := editableAdmin(t, everything)
	withTokenBody(a, "PUT", "/admin/orders/2", saveBody(map[string]any{"customer": "Zed"}), formHdr)
	if got := res.src.row(2)["customer"]; got != "Bob" {
		t.Errorf("refused save wrote %v", got)
	}

	// The edit page without the dialog header is the forbidden page, 403.
	w := do(a, "GET", "/admin/orders/2/edit", inertiaHdr)
	if w.Code != 403 || !varies(w) {
		t.Fatalf("edit page: %d %v", w.Code, w.Header().Values("Vary"))
	}
	p := pageOf(t, w)
	contract.Assert(t, p.Props["envelope"], "PageEnvelope")
	if envelopePage(t, p)["status"] != 403.0 {
		t.Errorf("edit page %v", envelopePage(t, p))
	}
}

func TestEditableRowsListLinks(t *testing.T) {
	a, _ := editableAdmin(t, everything)
	p := pageOf(t, do(a, "GET", "/admin/orders", inertiaHdr))
	contract.Assert(t, p.Props["envelope"], "PageEnvelope")
	pg := envelopePage(t, p)
	// A rule exists: no editUrl template, create is unaffected.
	want := map[string]any{"name": "訂單", "createUrl": "/admin/orders/create", "presentation": "modal"}
	if !reflect.DeepEqual(pg["resource"], want) {
		t.Errorf("resource %v", pg["resource"])
	}
	rows := pg["rows"].([]any)
	if meta, _ := rows[0].(map[string]any)["_meta"].(map[string]any); meta["editUrl"] != "/admin/orders/1/edit" {
		t.Errorf("Ann's _meta %v", meta)
	}
	if meta, ok := rows[1].(map[string]any)["_meta"].(map[string]any); ok && meta["editUrl"] != nil {
		t.Errorf("Bob's _meta %v", meta)
	}

	// A nil func means every row: the template is back and Bob opens.
	src := newMemSource(source.Record{"customer": "Ann"}, source.Record{"customer": "Bob"})
	b := resourceAdmin(t, admin, everything, &editableOrders{ordersResource: &ordersResource{src: src}, allEditable: true})
	pg = envelopePage(t, pageOf(t, do(b, "GET", "/admin/orders", inertiaHdr)))
	if pg["resource"].(map[string]any)["editUrl"] != "/admin/orders/{id}/edit" {
		t.Errorf("nil rule resource %v", pg["resource"])
	}
	if meta := pg["rows"].([]any)[1].(map[string]any)["_meta"].(map[string]any); meta["editUrl"] != "/admin/orders/2/edit" {
		t.Errorf("nil rule Bob's _meta %v", meta)
	}
	if w := do(b, "GET", "/admin/orders/2/edit", formHdr); w.Code != 200 {
		t.Errorf("nil rule edit: %d", w.Code)
	}
}

// Delete is a row action: EditableRows does not consult it (G4-R7).
func TestEditableRowsDoesNotGateDelete(t *testing.T) {
	a, res := editableAdmin(t, everything)
	w := withTokenBody(a, "POST", "/admin/orders/_brume/actions/delete", `{"target":"row","ids":[2]}`, formHdr)
	if w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	contract.Assert(t, jsonBody(t, w), "ActionResponse")
	if res.src.row(2) != nil {
		t.Error("Bob's order was not deleted")
	}
}
