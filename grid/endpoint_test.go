package grid

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

func TestWriteError(t *testing.T) {
	w := httptest.NewRecorder()
	WriteError(w, 422, "bad", map[string][]string{"ids": {"too many"}})
	if w.Code != 422 || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	contract.Assert(t, body, "ErrorResponse")
	if !reflect.DeepEqual(body, map[string]any{"message": "bad", "errors": map[string]any{"ids": []any{"too many"}}}) {
		t.Errorf("body %v", body)
	}
	w = httptest.NewRecorder()
	WriteError(w, 404, "gone", nil)
	if w.Body.String() != "{\"message\":\"gone\"}\n" {
		t.Errorf("no errors: %q", w.Body)
	}
}

func TestServeEndpointUnavailable(t *testing.T) {
	g := New("Orders").Source(newFake(source.Record{"id": int64(1)}))
	for _, ep := range []Endpoint{EndpointAction, EndpointCell, EndpointExport, "options"} {
		w := httptest.NewRecorder()
		g.ServeEndpoint(context.Background(), testEnv, w, httptest.NewRequest("POST", "/admin/orders/_brume/x", nil), ep, "x")
		if w.Code != 404 || w.Body.String() != "{\"message\":\"This list does not offer that.\"}\n" {
			t.Errorf("%s: %d %s", ep, w.Code, w.Body)
		}
	}
}

func TestEndpointsKey(t *testing.T) {
	// As brume-laravel (Grid.php:1183-1193): every grid served at a page URL offers the action,
	// cell and options templates, whether or not it declares actions or editors.
	all := map[string]any{
		"action":  "/admin/orders/_brume/actions/{action}",
		"cell":    "/admin/orders/_brume/cells/{id}",
		"options": "/admin/orders/_brume/options/{source}",
	}
	g := New("Orders").Source(newFake(source.Record{"id": int64(1)}))
	page, _ := envelope(t, g, "")
	if !reflect.DeepEqual(page["endpoints"], all) {
		t.Errorf("endpoints %v", page["endpoints"])
	}
	if got := endpoints("/admin/orders", false); !reflect.DeepEqual(got, all) {
		t.Errorf("endpoints() %v", got)
	}
	// Without a page URL (a grid not served by Admin.Grid) there are no endpoints.
	if got := endpoints("", true); got != nil {
		t.Errorf("no base: %v", got)
	}
	page, _, err := g.Envelope(context.Background(), Env{Locale: "en"}, State{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := page["endpoints"]; ok {
		t.Errorf("no base, envelope: %v", page["endpoints"])
	}
}
