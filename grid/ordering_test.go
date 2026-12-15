package grid

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/source"
)

func bannerRows() *fakeSource {
	return newFake(
		source.Record{"id": int64(1), "title": "A", "sort": int64(1)},
		source.Record{"id": int64(2), "title": "B", "sort": int64(2)},
		source.Record{"id": int64(3), "title": "C", "sort": nil},
	)
}

func TestOrderableEnvelope(t *testing.T) {
	src := bannerRows()
	g := New("Banners").Source(src).Orderable("sort", false)
	g.Column("title", "Title").Sortable()

	page := envelopeWith(t, g, testEnv, "")
	if want := []source.Order{{Field: "sort", NullsLast: true}, {Field: "id"}}; !reflect.DeepEqual(src.last().Sort, want) {
		t.Errorf("sort %+v, want %+v", src.last().Sort, want)
	}
	if src.last().Limit != 20 || src.last().NoCount {
		t.Errorf("a list still pages: %+v", src.last())
	}
	if got, want := page["ordering"], map[string]any{"mode": "list", "column": "sort", "direction": "asc"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ordering %v", got)
	}
	if got := page["endpoints"].(map[string]any)["reorder"]; got != "/admin/orders/_brume/reorder" {
		t.Errorf("endpoints.reorder %v", got)
	}
	for _, r := range rowsOf(page) {
		if _, ok := r["_meta"]; ok {
			t.Errorf("a list row has _meta: %v", r)
		}
	}

	// A user sort on a sortable column wins.
	envelopeWith(t, g, testEnv, "sort=-title")
	if want := []source.Order{{Field: "title", Desc: true}, {Field: "id"}}; !reflect.DeepEqual(src.last().Sort, want) {
		t.Errorf("user sort %+v, want %+v", src.last().Sort, want)
	}

	// Without update: neither the reorder endpoint nor the ordering.
	page = envelopeWith(t, g, Env{Locale: "en", BaseURL: "/admin/orders", Can: canOnly("view")}, "")
	if _, ok := page["endpoints"].(map[string]any)["reorder"]; ok {
		t.Errorf("reorder without update")
	}
	if _, ok := page["ordering"]; ok {
		t.Errorf("list ordering without reorder: %v", page["ordering"])
	}

	// desc.
	src = bannerRows()
	g = New("Banners").Source(src).Orderable("sort", true)
	g.Column("title", "Title")
	page = envelopeWith(t, g, testEnv, "")
	if want := []source.Order{{Field: "sort", Desc: true, NullsLast: true}, {Field: "id"}}; !reflect.DeepEqual(src.last().Sort, want) {
		t.Errorf("desc sort %+v", src.last().Sort)
	}
	if got := page["ordering"].(map[string]any)["direction"]; got != "desc" {
		t.Errorf("direction %v", got)
	}

	// A grid without ordering has no reorder endpoint.
	page = envelopeWith(t, New("Plain").Source(bannerRows()), testEnv, "")
	if _, ok := page["endpoints"].(map[string]any)["reorder"]; ok {
		t.Error("reorder without ordering")
	}
	if _, ok := page["ordering"]; ok {
		t.Error("ordering without Orderable")
	}
}

func TestOrderingSpec(t *testing.T) {
	g := New("Banners").Source(bannerRows()).Orderable("sort", true)
	g.Column("image", "Image")
	if o := g.ordering(); o.mode != "list" || o.column != "sort" || !o.desc || o.label != "image" {
		t.Errorf("list spec %+v", o)
	}
	g.Column("title", "Title").Primary()
	if o := g.ordering(); o.label != "title" {
		t.Errorf("primary label %q", o.label)
	}
	g.ReorderLabel("caption")
	if o := g.ordering(); o.label != "caption" {
		t.Errorf("ReorderLabel %q", o.label)
	}
	if o := New("x").Source(bannerRows()).Orderable("sort", false).ordering(); o.label != "id" {
		t.Errorf("no columns: label %q", o.label)
	}
	if New("x").ordering() != nil {
		t.Error("no ordering")
	}

	rule := func(source.Record) bool { return true }
	tg := New("Tree").Source(bannerRows()).TreeView("parent_id", "position", TreeOptions{MaxDepth: 2, Root: 0, AddChild: rule})
	o := tg.ordering()
	if o.mode != "tree" || o.column != "position" || o.desc || o.parent != "parent_id" || o.maxDepth != 2 || o.root != 0 || o.addChild == nil || o.noAddChild {
		t.Errorf("tree spec %+v", o)
	}
	if New("x").TreeView("p", "o", TreeOptions{NoAddChild: true}).ordering().noAddChild != true {
		t.Error("NoAddChild")
	}
}

// mustPanic runs fn and checks it panics with a message containing want.
func mustPanic(t *testing.T, name, want string, fn func()) {
	t.Helper()
	defer func() {
		t.Helper()
		r := recover()
		if r == nil {
			t.Errorf("%s: no panic", name)
			return
		}
		if msg := fmt.Sprint(r); !strings.Contains(msg, want) {
			t.Errorf("%s: panic %q, want it to contain %q", name, msg, want)
		}
	}()
	fn()
}

func TestOrderingDeclarationPanics(t *testing.T) {
	tree := func() *Grid {
		g := New("Tree").Source(newFake())
		g.Column("name", "Name")
		return g.TreeView("parent_id", "order", TreeOptions{})
	}
	// Checked when the grid is built (Envelope), whatever the declaration order.
	build := func(g *Grid) func() {
		return func() { _, _, _ = g.Envelope(context.Background(), testEnv, State{}) }
	}
	const treePrefix = "brume: 樹狀列表（TreeView()）會一次顯示所有資料並依拖曳的順序排列，不能搭配"

	mustPanic(t, "Orderable then TreeView", "brume: TreeView() 和 Orderable() 不能同時使用：樹狀列表本身就能拖曳排序。請拿掉 Orderable()。", func() {
		New("x").Orderable("order", false).TreeView("parent_id", "order", TreeOptions{})
	})
	mustPanic(t, "TreeView then Orderable", "brume: Orderable() 和 TreeView() 不能同時使用：樹狀列表本身就能拖曳排序。請拿掉 Orderable()。", func() {
		New("x").TreeView("parent_id", "order", TreeOptions{}).Orderable("order", false)
	})
	mustPanic(t, "MaxDepth -1", "brume: TreeView() 的 MaxDepth 至少是 1（只有根節點），目前是 -1。", func() {
		New("x").TreeView("parent_id", "order", TreeOptions{MaxDepth: -1})
	})

	mustPanic(t, "QuickSearch", treePrefix+"QuickSearch()。請拿掉 QuickSearch()。", build(tree().QuickSearch("", "name")))
	mustPanic(t, "QuickSearch before TreeView", treePrefix+"QuickSearch()。請拿掉 QuickSearch()。",
		build(New("x").Source(newFake()).QuickSearch("", "name").TreeView("parent_id", "order", TreeOptions{})))
	mustPanic(t, "DefaultSort", treePrefix+"DefaultSort()。請拿掉 DefaultSort()。", build(tree().DefaultSort("name", false)))
	sortable := tree()
	sortable.Column("code", "Code").Sortable()
	mustPanic(t, "Sortable", treePrefix+"欄位排序（欄位「code」的 Sortable()）。請拿掉這個欄位的 Sortable()。", build(sortable))
	editable := tree()
	editable.Column("code", "Code").Editable(Editor{})
	mustPanic(t, "Editable", treePrefix+"行內編輯（欄位「code」）。請拿掉這個欄位的 Editable() 或 Switch()。", build(editable))
	switched := tree()
	switched.Column("on", "On").Switch("", "")
	mustPanic(t, "Switch", treePrefix+"行內編輯（欄位「on」）。請拿掉這個欄位的 Editable() 或 Switch()。", build(switched))
	filtered := tree().Filters(func(f *Filters) { f.Equal("name", "Name") })
	mustPanic(t, "Filters", treePrefix+"篩選。請拿掉 Filters() 裡的篩選、選擇器和範圍。", build(filtered))
	scoped := tree().Filters(func(f *Filters) { f.Scope("mine", "Mine") })
	mustPanic(t, "a scope", treePrefix+"篩選。請拿掉 Filters() 裡的篩選、選擇器和範圍。", build(scoped))
	batch := tree()
	batch.BatchAction("x", "X").Handle(noop)
	mustPanic(t, "BatchAction", treePrefix+"BatchAction()（樹狀列表不能多選）。請拿掉 BatchAction()；Deletable() 的刪除在樹狀列表只會出現在每個節點上。", build(batch))

	fixed := tree()
	fixed.Column("code", "Code").Fixed("right")
	mustPanic(t, "Fixed", "brume: 列表「Tree」用了 TreeView()，樹狀列表不支援固定欄位（Fixed()）。請拿掉 Fixed()，或拿掉 TreeView()。", build(fixed))
	fixedList := New("x").Source(bannerRows()).Orderable("sort", false)
	fixedList.Column("title", "Title").Fixed("left")
	envelopeWith(t, fixedList, testEnv, "")

	mustPanic(t, "Orderable + DefaultSort", "brume: Orderable() 和 DefaultSort() 不能同時使用：可拖曳排序的列表依排序欄位的順序顯示。請拿掉 DefaultSort()。",
		build(New("x").Source(newFake()).DefaultSort("name", false).Orderable("sort", false)))
	editedOrder := New("x").Source(newFake()).Orderable("sort", false)
	editedOrder.Column("sort", "Sort").Editable(Editor{})
	mustPanic(t, "Orderable + editable order column", "brume: 排序欄位「sort」由 Orderable() 管理，不能同時行內編輯（欄位「sort」）。請拿掉這個欄位的 Editable() 或 Switch()。", build(editedOrder))
	mustPanic(t, "Orderable after an editable order column", "brume: 排序欄位「sort」由 Orderable() 管理", func() {
		g := New("x").Source(newFake())
		g.Column("sort", "Sort").Editable(Editor{})
		g.Orderable("sort", false)
	})
	mustPanic(t, "OrderSaved alone", "brume: OrderSaved() 只能搭配 Orderable() 或 TreeView()：這個列表不能拖曳排序，順序不會被儲存。請加上 Orderable() 或 TreeView()，或拿掉 OrderSaved()。",
		build(New("x").Source(newFake()).OrderSaved(func(context.Context, []string) error { return nil })))

	// Deletable on a tree is allowed: its delete shows on each node only.
	del := tree().Deletable()
	page := envelopeWith(t, del, testEnv, "")
	acts := page["actions"].(map[string]any)
	if len(acts["batch"].([]any)) != 0 || len(acts["row"].([]any)) != 1 {
		t.Errorf("tree delete actions %v", acts)
	}
	// An editable column that is not the order column is fine on a list.
	ok := New("x").Source(bannerRows()).Orderable("sort", false)
	ok.Column("title", "Title").Editable(Editor{})
	envelopeWith(t, ok, testEnv, "")
}

func TestColumnTree(t *testing.T) {
	src := newFake(
		source.Record{"id": int64(1), "name": "A", "depth": int64(0)},
		source.Record{"id": int64(2), "name": "A1", "depth": "1"},
		source.Record{"id": int64(3), "name": "A1a", "depth": int64(2)},
		source.Record{"id": int64(4), "name": "B", "depth": nil},
	)
	g := New("Categories").Source(src)
	g.Column("name", "Name").Tree("depth")
	g.Column("code", "Code")
	page := envelopeWith(t, g, testEnv, "")
	cols := page["columns"].([]any)
	if got := cols[0].(map[string]any)["tree"]; got != true {
		t.Errorf("tree column schema %v", cols[0])
	}
	if _, ok := cols[1].(map[string]any)["tree"]; ok {
		t.Errorf("plain column has tree: %v", cols[1])
	}
	var depths []any
	for _, r := range rowsOf(page) {
		depths = append(depths, r["_meta"].(map[string]any)["depth"])
	}
	want := []any{
		map[string]any{"name": 0.0}, map[string]any{"name": 1.0},
		map[string]any{"name": 2.0}, map[string]any{"name": 0.0},
	}
	if !reflect.DeepEqual(depths, want) {
		t.Errorf("depths %v", depths)
	}

	for _, bad := range []struct {
		v    any
		want string
	}{{"x", "string"}, {int64(-1), "int64"}, {1.5, "float64"}, {"-1", "string"}, {"", "string"}} {
		src := newFake(source.Record{"id": int64(1), "name": "A", "depth": bad.v})
		g := New("Categories").Source(src)
		g.Column("name", "Name").Tree("depth")
		_, _, err := g.Envelope(context.Background(), testEnv, State{})
		msg := fmt.Sprintf("brume: 欄位「name」的 Tree() 層級必須是 0 以上的整數（0 = 頂層），目前是 %s。請確認層級欄位的值。", bad.want)
		if err == nil || err.Error() != msg {
			t.Errorf("depth %#v: err %v, want %q", bad.v, err, msg)
		}
	}
}
