package brume

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// navResource is brume-laravel's 網站選單 over src: a tree on parent_id (MaxDepth 2) whose form
// has a parent_id field. flat makes the list a plain one; noParent leaves parent_id out of the form.
type navResource struct {
	src            *memSource
	flat, noParent bool
}

func (n *navResource) Source(*http.Request) source.DataSource { return n.src }

func (n *navResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("name", "名稱").Primary()
	if !n.flat {
		g.TreeView("parent_id", "order", grid.TreeOptions{MaxDepth: 2})
	}
	return nil
}

func (n *navResource) Form(_ *http.Request, f *form.Form) error {
	f.Presentation("modal")
	f.Text("name", "名稱").Required()
	if !n.noParent {
		f.Number("parent_id", "上層")
	}
	return nil
}

// navMenus are 首頁(1), 關於(2) under it, and 聯絡(3).
func navMenus() *memSource {
	return newMemSource(
		source.Record{"name": "首頁", "parent_id": nil, "order": int64(1)},
		source.Record{"name": "關於", "parent_id": int64(1), "order": int64(1)},
		source.Record{"name": "聯絡", "parent_id": nil, "order": int64(2)},
	)
}

var navEverything = abilities{"nav-menus.view": true, "nav-menus.create": true, "nav-menus.update": true}

func navAdmin(t *testing.T, authz abilities, res Resource) *Admin {
	t.Helper()
	cfg := testConfig(admin)
	cfg.Authorizer = authz
	a := newTestAdmin(t, cfg)
	a.Resource("nav-menus", "選單", res, PermissionKey("nav-menus"))
	return a
}

// parentDefault is the create form's parent_id field's defaultValue (nil when absent) and
// values.parent_id, from the X-Brume-Form dialog (dialog) or the Inertia page.
func parentDefault(t *testing.T, a *Admin, query string, dialog bool) (def, value any) {
	t.Helper()
	var pg map[string]any
	if dialog {
		w := do(a, "GET", "/admin/nav-menus/create"+query, formHdr)
		if w.Code != 200 {
			t.Fatalf("dialog %s: %d %s", query, w.Code, w.Body)
		}
		body := jsonBody(t, w)
		contract.Assert(t, body, "PageEnvelope")
		pg = body["page"].(map[string]any)
	} else {
		w := do(a, "GET", "/admin/nav-menus/create"+query, inertiaHdr)
		if w.Code != 200 {
			t.Fatalf("page %s: %d %s", query, w.Code, w.Body)
		}
		p := pageOf(t, w)
		contract.Assert(t, p.Props["envelope"], "PageEnvelope")
		pg = envelopePage(t, p)
	}
	for _, n := range pg["form"].(map[string]any)["nodes"].([]any) {
		if fld, _ := n.(map[string]any)["field"].(map[string]any); fld["name"] == "parent_id" {
			def = fld["defaultValue"]
		}
	}
	return def, pg["values"].(map[string]any)["parent_id"]
}

func TestPrefillParent(t *testing.T) {
	a := navAdmin(t, navEverything, &navResource{src: navMenus()})
	for _, dialog := range []bool{true, false} {
		def, value := parentDefault(t, a, "?_brume_parent=2", dialog)
		if def != 2.0 || value != 2.0 {
			t.Errorf("dialog %v: defaultValue %v, values.parent_id %v", dialog, def, value)
		}
		// Every failure renders the plain create form.
		for _, q := range []string{"", "?_brume_parent=999", "?_brume_parent=abc", "?_brume_parent=", "?_brume_parent=2.5"} {
			if def, value := parentDefault(t, a, q, dialog); def != nil || value != nil {
				t.Errorf("dialog %v %q: defaultValue %v, values.parent_id %v", dialog, q, def, value)
			}
		}
	}
	// A normalized id: "02" finds row 2.
	if def, _ := parentDefault(t, a, "?_brume_parent=02", true); def != 2.0 {
		t.Errorf("02: %v", def)
	}
	// A form without parent_id, and a list that is not a tree.
	for name, res := range map[string]*navResource{
		"no parent field": {src: navMenus(), noParent: true},
		"flat list":       {src: navMenus(), flat: true},
	} {
		a := navAdmin(t, navEverything, res)
		if def, value := parentDefault(t, a, "?_brume_parent=2", true); def != nil || value != nil {
			t.Errorf("%s: defaultValue %v, values.parent_id %v", name, def, value)
		}
	}
	// The edit form ignores it.
	w := do(a, "GET", "/admin/nav-menus/3/edit?_brume_parent=1", formHdr)
	if v := jsonBody(t, w)["page"].(map[string]any)["values"].(map[string]any)["parent_id"]; w.Code != 200 || v != nil {
		t.Errorf("edit: %d parent_id %v", w.Code, v)
	}

	// The list's 新增子項 runs through the Resource's action endpoint and opens this form.
	w = withTokenBody(a, "POST", "/admin/nav-menus/_brume/actions/add-child", `{"target":"row","ids":[1]}`, jsonHdr)
	body := jsonBody(t, w)
	if w.Code != 200 {
		t.Fatalf("add-child: %d %v", w.Code, body)
	}
	contract.Assert(t, body, "ActionResponse")
	if !reflect.DeepEqual(body["feedback"], map[string]any{"redirect": "/admin/nav-menus/create?_brume_parent=1"}) {
		t.Errorf("feedback %v", body["feedback"])
	}
	// 關於 is at MaxDepth 2.
	if w := withTokenBody(a, "POST", "/admin/nav-menus/_brume/actions/add-child", `{"target":"row","ids":[2]}`, jsonHdr); w.Code != 403 {
		t.Errorf("add-child at maxDepth: %d", w.Code)
	}
}

// listPage is the list page at path, checked against the schema.
func listPage(t *testing.T, a *Admin, path string) map[string]any {
	t.Helper()
	w := do(a, "GET", path, inertiaHdr)
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	p := pageOf(t, w)
	contract.Assert(t, p.Props["envelope"], "PageEnvelope")
	return envelopePage(t, p)
}

func rowActionKeys(pg map[string]any) []any {
	keys := []any{}
	for _, a := range pg["actions"].(map[string]any)["row"].([]any) {
		keys = append(keys, a.(map[string]any)["key"])
	}
	return keys
}

// Review Focus 5 (TestReorderRoute covers POST 403 before the build and GET with view only).
func TestReorderPermissions(t *testing.T) {
	viewOnly := abilities{"nav-menus.view": true, "banners.view": true}

	// A view-only user's tree still has ordering, but no reorder endpoint and no 新增子項.
	a := navAdmin(t, viewOnly, &navResource{src: navMenus()})
	pg := listPage(t, a, "/admin/nav-menus")
	if !reflect.DeepEqual(pg["ordering"], map[string]any{"mode": "tree", "column": "order", "direction": "asc", "maxDepth": 2.0}) {
		t.Errorf("view-only tree ordering %v", pg["ordering"])
	}
	if _, ok := pg["endpoints"].(map[string]any)["reorder"]; ok {
		t.Error("view-only tree has endpoints.reorder")
	}
	if keys := rowActionKeys(pg); len(keys) != 0 {
		t.Errorf("view-only tree row actions %v", keys)
	}
	if w := withTokenBody(a, "POST", "/admin/nav-menus/_brume/reorder", `{"id":1,"parent":null}`, jsonHdr); w.Code != 403 {
		t.Errorf("view-only tree POST reorder: %d", w.Code)
	}
	// GET reorder on a tree: 404, whatever the user may do.
	if w := withToken(a, "GET", "/admin/nav-menus/_brume/reorder", jsonHdr); w.Code != 404 {
		t.Errorf("GET reorder on a tree: %d", w.Code)
	} else {
		contract.Assert(t, jsonBody(t, w), "ErrorResponse")
	}

	// A view-only user's list has neither ordering nor the reorder endpoint; GET still answers.
	cfg := testConfig(admin)
	cfg.Authorizer = viewOnly
	b := newTestAdmin(t, cfg)
	b.Grid("banners", "Banners", func(r *http.Request, g *grid.Grid) error {
		g.Source(newFakeSource(3)).Orderable("number", false)
		g.Column("number", "Number")
		return nil
	}, PermissionKey("banners"))
	pg = listPage(t, b, "/admin/banners")
	if _, ok := pg["ordering"]; ok {
		t.Errorf("view-only list ordering %v", pg["ordering"])
	}
	if _, ok := pg["endpoints"].(map[string]any)["reorder"]; ok {
		t.Error("view-only list has endpoints.reorder")
	}
	if w := withToken(b, "GET", "/admin/banners/_brume/reorder", jsonHdr); w.Code != 200 {
		t.Errorf("GET reorder on a list: %d", w.Code)
	} else {
		contract.Assert(t, jsonBody(t, w), "ReorderItemsResponse")
	}

	// With update and create: the reorder endpoint and 新增子項.
	a = navAdmin(t, navEverything, &navResource{src: navMenus()})
	pg = listPage(t, a, "/admin/nav-menus")
	if pg["endpoints"].(map[string]any)["reorder"] != "/admin/nav-menus/_brume/reorder" {
		t.Errorf("endpoints %v", pg["endpoints"])
	}
	if keys := rowActionKeys(pg); !reflect.DeepEqual(keys, []any{"add-child"}) {
		t.Errorf("row actions %v", keys)
	}
	// 新增子項 is absent without create (there is no createUrl to open), and refused when run.
	a = navAdmin(t, abilities{"nav-menus.view": true, "nav-menus.update": true}, &navResource{src: navMenus()})
	pg = listPage(t, a, "/admin/nav-menus")
	if keys := rowActionKeys(pg); len(keys) != 0 {
		t.Errorf("without create: row actions %v", keys)
	}
	if _, ok := pg["endpoints"].(map[string]any)["reorder"]; !ok {
		t.Error("update without create still reorders")
	}
	if w := withTokenBody(a, "POST", "/admin/nav-menus/_brume/actions/add-child", `{"target":"row","ids":[1]}`, jsonHdr); w.Code != 404 {
		t.Errorf("add-child without create: %d", w.Code)
	}
	// Without update (create only) it is absent too: it is a row action, which needs update.
	a = navAdmin(t, abilities{"nav-menus.view": true, "nav-menus.create": true}, &navResource{src: navMenus()})
	if keys := rowActionKeys(listPage(t, a, "/admin/nav-menus")); len(keys) != 0 {
		t.Errorf("without update: row actions %v", keys)
	}
}
