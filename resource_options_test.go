package brume

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/internal/memsource"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// customerChoices is an option source over three customers; region "n" keeps 1 and 3.
func customerChoices() *source.OptionSource {
	rows := memsource.New(
		source.Record{"id": int64(1), "name": "Bob", "region": "n"},
		source.Record{"id": int64(2), "name": "Ann", "region": "s"},
		source.Record{"id": int64(3), "name": "Cid", "region": "n"},
	)
	return source.Options(func(_ context.Context, oc source.OptionContext) (source.DataSource, error) {
		if r, _ := oc.Depends["region"].(string); r != "" {
			var kept []source.Record
			for _, row := range rows.Rows {
				if row["region"] == r {
					kept = append(kept, row)
				}
			}
			return &memsource.Source{Rows: kept}, nil
		}
		return rows, nil
	}, "name")
}

// remoteOrders is the 訂單 Resource with a region and a remote customer select.
func remoteOrders(src *memSource) *ordersResource {
	return &ordersResource{src: src, hooks: func(f *form.Form) {
		f.Select("region", "地區").Options(form.Option{Value: "n", Label: "北"}, form.Option{Value: "s", Label: "南"})
		f.Select("customer_id", "客戶ID").Remote(customerChoices(), map[string]string{"region": "region"})
	}}
}

func TestResourceFormOptions(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann", "region": "s"})
	a := resourceAdmin(t, admin, abilities{"orders.view": true}, remoteOrders(src))
	jsonHdr := map[string]string{"Accept": "application/json"}

	// View is enough, on create and on a record.
	w := do(a, "GET", "/admin/orders/_brume/form-options?field=customer_id", jsonHdr)
	if w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	body := jsonBody(t, w)
	contract.Assert(t, body, "OptionsResponse")
	if len(body["data"].([]any)) != 3 {
		t.Errorf("create data %v", body["data"])
	}
	// The edit page's form reads the stored region of a dependency it does not take... here the
	// region is editable, so the submitted one counts.
	w = do(a, "GET", "/admin/orders/1/_brume/form-options?field=customer_id&depends="+url.QueryEscape(`{"region":"n"}`), jsonHdr)
	if w.Code != 200 {
		t.Fatalf("record: %d %s", w.Code, w.Body)
	}
	if got := jsonBody(t, w)["data"]; !reflect.DeepEqual(got, []any{
		map[string]any{"value": "1", "label": "Bob"}, map[string]any{"value": "3", "label": "Cid"},
	}) {
		t.Errorf("record data %v", got)
	}

	for _, c := range []struct {
		method, target string
		status         int
		message        string
	}{
		{"GET", "/admin/orders/_brume/form-options?field=nope", 404, "Unknown option source."},
		{"GET", "/admin/orders/_brume/form-options?field=region", 404, "Unknown option source."},
		{"GET", "/admin/orders/99/_brume/form-options?field=customer_id", 404, "網址可能打錯了，或這個頁面已經移除。"},
		{"GET", "/admin/orders/x/_brume/form-options?field=customer_id", 404, "網址可能打錯了，或這個頁面已經移除。"},
		{"GET", "/admin/orders/_brume/form-options?field=customer_id&page=0", 422, "Invalid options parameter."},
		{"GET", "/admin/orders/_brume/form-options?field=customer_id&depends=x", 422, "Invalid options context."},
		{"POST", "/admin/orders/_brume/form-options?field=customer_id", 405, "Method Not Allowed"},
	} {
		w := withToken(a, c.method, c.target, jsonHdr)
		body := jsonBody(t, w)
		contract.Assert(t, body, "ErrorResponse")
		if w.Code != c.status || body["message"] != c.message {
			t.Errorf("%s %s: %d %v", c.method, c.target, w.Code, body)
		}
		if c.status == 405 && w.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("Allow %q", w.Header().Get("Allow"))
		}
	}

	// Without view: 403.
	a = resourceAdmin(t, admin, abilities{"orders.create": true}, remoteOrders(src))
	if w := do(a, "GET", "/admin/orders/_brume/form-options?field=customer_id", jsonHdr); w.Code != 403 {
		t.Errorf("no view: %d %s", w.Code, w.Body)
	}
	// A Resource that is not Creatable has no create options.
	a = resourceAdmin(t, admin, everything, noCreate{remoteOrders(src)})
	if w := do(a, "GET", "/admin/orders/_brume/form-options?field=customer_id", jsonHdr); w.Code != 404 || jsonBody(t, w)["message"] != "網址可能打錯了，或這個頁面已經移除。" {
		t.Errorf("not creatable: %d %s", w.Code, w.Body)
	}
	if w := do(a, "GET", "/admin/orders/1/_brume/form-options?field=customer_id", jsonHdr); w.Code != 200 {
		t.Errorf("not creatable, record: %d %s", w.Code, w.Body)
	}

	// The form page carries the endpoints.
	w = do(a, "GET", "/admin/orders/1/edit", formHdr)
	if !strings.Contains(w.Body.String(), `"url":"/admin/orders/1/_brume/form-options?field=customer_id"`) {
		t.Errorf("edit page: %s", w.Body)
	}
}

func TestRemoteSelectEligibleAtSave(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann"})
	a := resourceAdmin(t, admin, everything, remoteOrders(src))
	for _, c := range []struct {
		values map[string]any
		status int
		errors map[string]any
	}{
		{map[string]any{"customer": "Ann", "region": "s", "customer_id": "1"}, 422,
			map[string]any{"customer_id": []any{"Selection is not currently eligible."}}},
		{map[string]any{"customer": "Ann", "customer_id": "01"}, 422,
			map[string]any{"customer_id": []any{"Invalid relation graph."}}},
		{map[string]any{"customer": "Ann", "region": "n", "customer_id": "3"}, 200, nil},
	} {
		src.log = nil
		w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(c.values), formHdr)
		if w.Code != c.status {
			t.Fatalf("%v: %d %s", c.values, w.Code, w.Body)
		}
		body := jsonBody(t, w)
		if c.status == 422 {
			contract.Assert(t, body, "ErrorResponse")
			if !reflect.DeepEqual(body["errors"], c.errors) {
				t.Errorf("%v: errors %v", c.values, body["errors"])
			}
			if src.log[len(src.log)-1] != "rollback" || logHas(src.log, "update") {
				t.Errorf("%v: log %v", c.values, src.log)
			}
		}
	}
	if got := src.row(1)["customer_id"]; got != "3" {
		t.Errorf("stored customer_id %v", got)
	}
}

// logHas reports whether some log entry starts with prefix.
func logHas(log []string, prefix string) bool {
	for _, l := range log {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}
	return false
}

func TestGridRemoteOptionsEndpoint(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	a.Grid("orders", "訂單", func(_ *http.Request, g *grid.Grid) error {
		g.Source(newMemSource(source.Record{"customer": "Ann"}))
		g.Column("customer", "客戶")
		g.Filters(func(f *grid.Filters) { f.Equal("customer", "客戶").RemoteSelect(customerChoices(), "", "") })
		return nil
	})
	jsonHdr := map[string]string{"Accept": "application/json"}
	w := do(a, "GET", "/admin/orders/_brume/options/customer?per_page=999&value=2", jsonHdr)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	body := jsonBody(t, w)
	contract.Assert(t, body, "OptionsResponse")
	if !reflect.DeepEqual(body["data"], []any{map[string]any{"value": "2", "label": "Ann"}}) {
		t.Errorf("data %v", body["data"])
	}
	if w := do(a, "GET", "/admin/orders/_brume/options/other", jsonHdr); w.Code != 404 || jsonBody(t, w)["message"] != "這個列表沒有提供這項功能。" {
		t.Errorf("unknown: %d %s", w.Code, w.Body)
	}
	if w := withToken(a, "POST", "/admin/orders/_brume/options/customer", jsonHdr); w.Code != 405 || w.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST: %d %v", w.Code, w.Header())
	}
}

// TestChainedControllerEligibility: a Resource save judges conditions on RelationPlanner's view
// (FormSaver: the submitted value of an editable, active, submitted field, else the stored one),
// the view eligibility reads too. With x false the stored c "b" decides, so customer_id is
// hidden: a forged id is neither checked nor written, and the Saving hook never sees it. With x
// true and c cleared, customer_id is shown and its id is checked.
func TestChainedControllerEligibility(t *testing.T) {
	src := newMemSource(source.Record{"customer": "Ann", "x": false, "c": "b", "customer_id": "1"})
	var saving []map[string]any
	res := &ordersResource{src: src, hooks: func(f *form.Form) {
		f.Switch("x", "X")
		f.Select("c", "C").Options(form.Option{Value: "a", Label: "A"}, form.Option{Value: "b", Label: "B"}).
			ShowWhen(form.Eq(form.Root("x"), true))
		f.Select("customer_id", "客戶ID").Remote(customerChoices(), nil).ShowWhen(form.Empty(form.Root("c")))
		f.Saving(func(_ context.Context, _ source.Record, values map[string]any) (*bpage.Feedback, error) {
			saving = append(saving, maps.Clone(values))
			return nil, nil
		})
	}}
	a := resourceAdmin(t, admin, everything, res)

	w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "Ann", "x": false, "customer_id": "99"}), formHdr)
	if w.Code != 200 {
		t.Fatalf("hidden: %d %s", w.Code, w.Body)
	}
	if got := src.row(1)["customer_id"]; got != "1" {
		t.Errorf("forged customer_id written: %v", got)
	}
	if len(saving) != 1 {
		t.Fatalf("saving calls %v", saving)
	}
	if _, ok := saving[0]["customer_id"]; ok {
		t.Errorf("Saving saw an unchecked value: %v", saving[0])
	}

	saving = nil
	w = withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "Ann", "x": true, "c": nil, "customer_id": "99"}), formHdr)
	if w.Code != 422 {
		t.Fatalf("shown: %d %s", w.Code, w.Body)
	}
	body := jsonBody(t, w)
	contract.Assert(t, body, "ErrorResponse")
	if want := map[string]any{"customer_id": []any{"Selection is not currently eligible."}}; !reflect.DeepEqual(body["errors"], want) {
		t.Errorf("errors %v", body["errors"])
	}
	if len(saving) != 0 {
		t.Errorf("Saving ran before eligibility: %v", saving)
	}
	if got := src.row(1)["customer_id"]; got != "1" {
		t.Errorf("customer_id %v", got)
	}
}
