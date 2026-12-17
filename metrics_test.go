package brume

import (
	"encoding/json"
	"errors"
	"github.com/brume-ui/brume-go/internal/contract"
	widgets "github.com/brume-ui/brume-go/page"
	"net/http"
	"strings"
	"testing"
)

func TestCardSwitch(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	calls := map[string]int{}
	card := func(key string) widgets.Node {
		return widgets.Ranged("stat", key, "Count", []widgets.Range{{Value: "7", Label: "Week"}, {Value: "30", Label: "Month"}}, "7", func(value string) (widgets.Node, error) {
			calls[key]++
			if key == "bad" {
				return nil, errors.New("internal detail")
			}
			return widgets.Stat(key, "Count", value), nil
		})
	}
	shared := CustomPage("Reports", widgets.Row(widgets.Column(6, widgets.Card("Summary", card("count"), card("bad")))), widgets.Stat("fixed", "Fixed", 1))
	a.Page("/report", "Report", func(*http.Request) (PageNode, error) { return shared, nil })
	for _, tc := range []struct {
		key, query string
		status     int
	}{{"count", "?metric[count]=30", 200}, {"count", "?metric[count]=90", 422}, {"missing", "", 404}, {"fixed", "", 404}, {"bad", "", 500}, {"", "?metric[count]=90", 200}} {
		w := do(a, "GET", "/admin/report"+tc.query, map[string]string{"X-Brume-Metric": tc.key})
		if w.Code != tc.status || strings.Contains(w.Body.String(), "internal detail") {
			t.Fatalf("%v: %d %.180s", tc, w.Code, w.Body.String())
		}
		if tc.key == "count" && tc.status == 200 {
			var data map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
			contract.Assert(t, data, "MetricResponse")
			if data["node"].(map[string]any)["range"] != "30" || calls["bad"] != 0 {
				t.Fatal(data, calls)
			}
		}
	}
	if calls["count"] != 2 || calls["bad"] != 2 {
		t.Fatal(calls)
	}
}
func TestWidgetContract(t *testing.T) {
	p := CustomPage("Details", widgets.Tabs("view", widgets.Tab{Key: "a", Label: "A", Children: []widgets.Node{widgets.Text("text"), widgets.Divider(), widgets.Modal("Open", "Info", widgets.Code("x", "go"))}}),
		widgets.Bar("bar", "Bar", "day", []widgets.Series{{Key: "n", Label: "N"}}, nil), widgets.Donut("donut", "Donut", nil), widgets.Radial("ring", "Ring", widgets.Ring{Label: "Total", Value: 20}), widgets.DialogForm("Edit", "/edit"), widgets.DialogTable("Open", "Rows", "/rows"))
	contract.Assert(t, map[string]any{"schemaVersion": SchemaVersion, "page": p}, "PageEnvelope")
}
func TestFragmentAndGridLayout(t *testing.T) {
	a := newTestAdmin(t, testConfig(admin))
	a.Fragment("/history", func(r *http.Request, p int) (Fragment, error) {
		return Fragment{Nodes: []widgets.Node{widgets.Text("entry")}, Page: p, HasMore: true}, nil
	})
	w := do(a, "GET", "/admin/history?page=2", map[string]string{"X-Brume-Fragment": "1"})
	data := jsonBody(t, w)
	contract.Assert(t, data, "FragmentResponse")
	if data["page"] != float64(2) || data["hasMore"] != true {
		t.Fatal(data)
	}
	if w := do(a, "GET", "/admin/history", nil); w.Code != 404 {
		t.Fatal(w.Code)
	}
	src := newFakeSource(3)
	ordersGrid(a, src, GridLayout(func(*http.Request) []widgets.Node { return []widgets.Node{widgets.Card("List", widgets.Grid())} }))
	w = do(a, "GET", "/admin/orders", inertiaHdr)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"grid":{`) {
		t.Fatalf("%d %.300s", w.Code, w.Body.String())
	}
	w = do(a, "GET", "/admin/orders", map[string]string{"X-Brume-Metric": "missing"})
	if w.Code != 404 || src.queries != 1 {
		t.Fatal(w.Code, src.queries)
	}
}
