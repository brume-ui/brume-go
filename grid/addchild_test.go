package grid

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/source"
)

// addChildRows is A(1) with A1(2) under it, and B(3): a two-level tree.
func addChildRows() *fakeSource {
	return newFake(node(1, nil, 1), node(2, int64(1), 1), node(3, nil, 2))
}

// navEnv is a Resource's list at /admin/nav-menus whose create form the user may open.
func navEnv(createURL string) Env {
	return Env{Locale: "zh_TW", BaseURL: "/admin/nav-menus", Resource: &ResourceLinks{Name: "選單", CreateURL: createURL, Presentation: "modal"}}
}

// rowActionsOf is page.actions.row as {key: label}, and each row's _meta.actions (nil when left out).
func rowActionsOf(page map[string]any) (map[string]any, []any) {
	labels := map[string]any{}
	for _, a := range page["actions"].(map[string]any)["row"].([]any) {
		labels[a.(map[string]any)["key"].(string)] = a.(map[string]any)["label"]
	}
	var metas []any
	for _, r := range rowsOf(page) {
		meta, _ := r["_meta"].(map[string]any)
		metas = append(metas, meta["actions"])
	}
	return labels, metas
}

func TestAddChildAction(t *testing.T) {
	// The schema: key add-child, 新增子項, icon plus; without a visibility rule, no _meta.actions.
	g := treeGrid(addChildRows(), TreeOptions{})
	page := envelopeWith(t, g, navEnv("/admin/nav-menus/create"), "")
	row := page["actions"].(map[string]any)["row"].([]any)
	if want := []any{map[string]any{"key": "add-child", "label": "新增子項", "icon": "plus"}}; !reflect.DeepEqual(row, want) {
		t.Errorf("row actions %v", row)
	}
	if _, metas := rowActionsOf(page); !reflect.DeepEqual(metas, []any{nil, nil, nil}) {
		t.Errorf("_meta.actions without a rule %v", metas)
	}
	// After the declared row actions, before Deletable's delete.
	g = treeGrid(addChildRows(), TreeOptions{})
	g.RowAction("archive", "Archive").Handle(noop)
	g.Deletable()
	page = envelopeWith(t, g, navEnv("/admin/nav-menus/create"), "")
	var keys []any
	for _, a := range page["actions"].(map[string]any)["row"].([]any) {
		keys = append(keys, a.(map[string]any)["key"])
	}
	if want := []any{"archive", "add-child", "delete"}; !reflect.DeepEqual(keys, want) {
		t.Errorf("order %v", keys)
	}

	// Only on a Resource's tree with a create URL, and not with NoAddChild.
	absent := map[string]struct {
		g   *Grid
		env Env
	}{
		"no resource":   {treeGrid(addChildRows(), TreeOptions{}), Env{Locale: "zh_TW", BaseURL: "/admin/nav-menus"}},
		"no create url": {treeGrid(addChildRows(), TreeOptions{}), navEnv("")},
		"NoAddChild":    {treeGrid(addChildRows(), TreeOptions{NoAddChild: true}), navEnv("/admin/nav-menus/create")},
		"a flat list":   {New("List").Source(addChildRows()), navEnv("/admin/nav-menus/create")},
		"without update": {treeGrid(addChildRows(), TreeOptions{}), func() Env {
			env := navEnv("/admin/nav-menus/create")
			env.Can = canOnly("view", "create")
			return env
		}()},
	}
	for name, c := range absent {
		if c.g.columns == nil {
			c.g.Column("name", "Name")
		}
		if labels, _ := rowActionsOf(envelopeWith(t, c.g, c.env, "")); len(labels) != 0 {
			t.Errorf("%s: row actions %v", name, labels)
		}
	}

	// MaxDepth: not on a row at the last level.
	g = treeGrid(addChildRows(), TreeOptions{MaxDepth: 2})
	g.Deletable()
	if _, metas := rowActionsOf(envelopeWith(t, g, navEnv("/admin/nav-menus/create"), "")); !reflect.DeepEqual(metas, []any{
		[]any{"add-child", "delete"}, []any{"delete"}, []any{"add-child", "delete"},
	}) {
		t.Errorf("MaxDepth _meta.actions %v", metas)
	}
	// AddChild, anded with MaxDepth.
	notB := func(r source.Record) bool { return r["name"] != "N3" }
	g = treeGrid(addChildRows(), TreeOptions{MaxDepth: 2, AddChild: notB})
	if _, metas := rowActionsOf(envelopeWith(t, g, navEnv("/admin/nav-menus/create"), "")); !reflect.DeepEqual(metas, []any{
		[]any{"add-child"}, []any{}, []any{},
	}) {
		t.Errorf("AddChild+MaxDepth _meta.actions %v", metas)
	}
	// AddChild alone: depth does not matter.
	g = treeGrid(addChildRows(), TreeOptions{AddChild: notB})
	if _, metas := rowActionsOf(envelopeWith(t, g, navEnv("/admin/nav-menus/create"), "")); !reflect.DeepEqual(metas, []any{
		[]any{"add-child"}, []any{"add-child"}, []any{},
	}) {
		t.Errorf("AddChild _meta.actions %v", metas)
	}

	// Running it redirects to the create form with _brume_parent.
	g = treeGrid(addChildRows(), TreeOptions{MaxDepth: 2})
	code, body := post(t, g, navEnv("/admin/nav-menus/create"), "add-child", map[string]any{"target": "row", "ids": []any{2}})
	if code != 403 {
		t.Errorf("row at maxDepth: %d %v", code, body)
	}
	code, body = post(t, g, navEnv("/admin/nav-menus/create"), "add-child", map[string]any{"target": "row", "ids": []any{1}})
	if code != 200 {
		t.Fatalf("run: %d %v", code, body)
	}
	if fb := feedbackOf(t, body); !reflect.DeepEqual(fb, map[string]any{"redirect": "/admin/nav-menus/create?_brume_parent=1"}) {
		t.Errorf("feedback %v", fb)
	}
	g = treeGrid(addChildRows(), TreeOptions{})
	_, body = post(t, g, navEnv("/admin/nav-menus/create?shop=2"), "add-child", map[string]any{"target": "row", "ids": []any{2}})
	if fb := feedbackOf(t, body); fb["redirect"] != "/admin/nav-menus/create?shop=2&_brume_parent=2" {
		t.Errorf("feedback with a query %v", fb)
	}
	// A string key is escaped.
	src := newFake(source.Record{"id": "a b&c", "parent_id": nil, "position": int64(1), "name": "S"})
	src.key = source.Key{Field: "id"}
	g = treeGrid(src, TreeOptions{})
	_, body = post(t, g, navEnv("/admin/nav-menus/create"), "add-child", map[string]any{"target": "row", "ids": []any{"a b&c"}})
	if fb := feedbackOf(t, body); fb["redirect"] != "/admin/nav-menus/create?_brume_parent=a+b%26c" {
		t.Errorf("escaped %v", fb)
	}
	// AddChild refuses the row: 403.
	g = treeGrid(addChildRows(), TreeOptions{AddChild: notB})
	if code, _ := post(t, g, navEnv("/admin/nav-menus/create"), "add-child", map[string]any{"target": "row", "ids": []any{3}}); code != 403 {
		t.Errorf("AddChild refuses: %d", code)
	}
	// A tree that cannot be read while the action checks the row's depth: a logged 500, not
	// a 403.
	src = addChildRows()
	src.queryErr = func(q source.Query) error {
		if q.Keys == nil {
			return errors.New("tree down")
		}
		return nil
	}
	var logs bytes.Buffer
	env := navEnv("/admin/nav-menus/create")
	env.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	if code, _ := post(t, treeGrid(src, TreeOptions{MaxDepth: 2}), env, "add-child", map[string]any{"target": "row", "ids": []any{1}}); code != 500 || !strings.Contains(logs.String(), "tree down") {
		t.Errorf("tree read error: %d %s", code, logs.String())
	}

	// Without a create URL there is no such action; without update it is refused.
	if code, _ := post(t, treeGrid(addChildRows(), TreeOptions{}), navEnv(""), "add-child", map[string]any{"target": "row", "ids": []any{1}}); code != 404 {
		t.Errorf("no create url: %d", code)
	}
	env = navEnv("/admin/nav-menus/create")
	env.Can = canOnly("view", "create")
	if code, _ := post(t, treeGrid(addChildRows(), TreeOptions{}), env, "add-child", map[string]any{"target": "row", "ids": []any{1}}); code != 403 {
		t.Errorf("without update: %d", code)
	}

	// A declared add-child row action panics.
	g = treeGrid(addChildRows(), TreeOptions{})
	g.RowAction("add-child", "Mine").Handle(noop)
	mustPanic(t, "declared add-child", "TreeOptions{NoAddChild: true}", func() {
		_, _, _ = g.Envelope(context.Background(), navEnv("/admin/nav-menus/create"), State{})
	})
	// With NoAddChild the key is free.
	g = treeGrid(addChildRows(), TreeOptions{NoAddChild: true})
	g.RowAction("add-child", "Mine").Handle(noop)
	if labels, _ := rowActionsOf(envelopeWith(t, g, navEnv("/admin/nav-menus/create"), "")); labels["add-child"] != "Mine" {
		t.Errorf("NoAddChild with own add-child %v", labels)
	}
}

func TestTreeParent(t *testing.T) {
	if got := treeGrid(addChildRows(), TreeOptions{}).TreeParent(); got != "parent_id" {
		t.Errorf("TreeParent %q", got)
	}
	if got := New("List").Orderable("sort", false).TreeParent(); got != "" {
		t.Errorf("a list's TreeParent %q", got)
	}
}
