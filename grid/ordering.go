package grid

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/source"
)

// TreeOptions configures TreeView.
type TreeOptions struct {
	// MaxDepth limits the levels (a root is level 1); 0 is no limit, and below 0 panics.
	MaxDepth int
	// Root is the stored parent value meaning "top level", e.g. 0 for Dcat's tables; nil is NULL.
	// It matches as a string, so 0 and "0" are the same.
	Root any
	// NoAddChild leaves out the 新增子項 row action a Resource's tree offers.
	NoAddChild bool
	// AddChild picks the nodes that offer 新增子項; nil offers it on every node. A node at
	// MaxDepth never does.
	AddChild func(row source.Record) bool
}

// orderDecl is what Orderable or TreeView declared: the order field and its direction.
type orderDecl struct {
	column string
	desc   bool
}

// treeDecl is TreeView's parent field and options.
type treeDecl struct {
	parent string
	opts   TreeOptions
}

// orderingSpec is the grid's ordering as the envelope and the reorder endpoint use it (Laravel's
// Grid::ordering()): the mode, the order field and direction, the 調整順序 label field and, for a
// tree, its parent field and options.
type orderingSpec struct {
	mode       string // "list" or "tree"
	column     string
	desc       bool
	label      string
	parent     string
	maxDepth   int // 0 = no limit
	root       any
	noAddChild bool
	addChild   func(row source.Record) bool
}

// Orderable lets the rows be put in order by dragging, or in the 調整順序 dialog, saved in
// column (1, 2, 3, ... from the first row; with desc, the first row gets the highest number).
// The order covers the whole Source, never the list's search, filters or sort. Rows whose value
// is NULL come last, and get a number on the first save. Without a sort from the URL the list is
// shown in this order; DefaultSort cannot be used with it. Dragging needs the "update" ability.
func (g *Grid) Orderable(column string, desc bool) *Grid {
	if g.tree != nil {
		panic("brume: Orderable() 和 TreeView() 不能同時使用：樹狀列表本身就能拖曳排序。請拿掉 Orderable()。")
	}
	g.orderDecl = &orderDecl{column: column, desc: desc}
	g.checkOrderNotEdited()
	return g
}

// ReorderLabel sets the field each item of the 調整順序 dialog shows; by default the Primary
// column's key, else the first column's, else the Source's key.
func (g *Grid) ReorderLabel(field string) *Grid { g.reorderLabel = field; return g }

// TreeView shows the rows as a tree, put in order and moved between parents by dragging. parent
// holds the parent's key (opts.Root, NULL by default, for a root), order the position among
// siblings (1, 2, 3, ... from the first; NULLs come last and get a number on the first save).
// The tree covers the whole Source and shows every row at once, without paging; a row whose
// parent is outside it is shown as a root.
//
// A tree has no search, filters, sortable columns, batch actions or inline editing: the grid
// panics when it is built with any of them.
func (g *Grid) TreeView(parent, order string, opts TreeOptions) *Grid {
	if opts.MaxDepth < 0 {
		panic(fmt.Sprintf("brume: TreeView() 的 MaxDepth 至少是 1（只有根節點），目前是 %d。", opts.MaxDepth))
	}
	if g.orderDecl != nil && g.tree == nil {
		panic("brume: TreeView() 和 Orderable() 不能同時使用：樹狀列表本身就能拖曳排序。請拿掉 Orderable()。")
	}
	g.orderDecl = &orderDecl{column: order}
	g.tree = &treeDecl{parent: parent, opts: opts}
	g.builtTree = nil
	return g
}

// OrderSaved is called after a new order is saved, inside its transaction, with the normalized
// keys of the rows whose value changed. An error rolls the order back. Without Orderable or
// TreeView the grid panics when it is built.
func (g *Grid) OrderSaved(fn func(ctx context.Context, changed []string) error) *Grid {
	g.orderSaved = fn
	return g
}

// ordering is the grid's ordering, nil without Orderable or TreeView. It panics on a declaration
// that cannot go with it, as Laravel's Grid::ordering(): Envelope and the reorder endpoint call it.
func (g *Grid) ordering() *orderingSpec {
	if g.orderDecl == nil {
		if g.orderSaved != nil {
			panic("brume: OrderSaved() 只能搭配 Orderable() 或 TreeView()：這個列表不能拖曳排序，順序不會被儲存。請加上 Orderable() 或 TreeView()，或拿掉 OrderSaved()。")
		}
		return nil
	}
	if g.tree != nil {
		g.checkTreeCompatible()
		o := g.tree.opts
		return &orderingSpec{
			mode: "tree", column: g.orderDecl.column, label: g.orderingLabel(), parent: g.tree.parent,
			maxDepth: o.MaxDepth, root: o.Root, noAddChild: o.NoAddChild, addChild: o.AddChild,
		}
	}
	g.checkOrderNotEdited()
	if g.defaultSort != nil {
		panic("brume: Orderable() 和 DefaultSort() 不能同時使用：可拖曳排序的列表依排序欄位的順序顯示。請拿掉 DefaultSort()。")
	}
	return &orderingSpec{mode: "list", column: g.orderDecl.column, desc: g.orderDecl.desc, label: g.orderingLabel()}
}

// checkTreeCompatible panics on what narrows, sorts or pages a list, or edits inline: a tree
// shows every row at once, in its own order.
func (g *Grid) checkTreeCompatible() {
	refuse := func(what, fix string) {
		panic("brume: 樹狀列表（TreeView()）會一次顯示所有資料並依拖曳的順序排列，不能搭配" + what + "。" + fix)
	}
	if g.searchable() {
		refuse("QuickSearch()", "請拿掉 QuickSearch()。")
	}
	if g.defaultSort != nil {
		refuse("DefaultSort()", "請拿掉 DefaultSort()。")
	}
	for _, c := range g.columns {
		if c.sortable {
			refuse("欄位排序（欄位「"+c.key+"」的 Sortable()）", "請拿掉這個欄位的 Sortable()。")
		}
		if c.editor != nil {
			refuse("行內編輯（欄位「"+c.key+"」）", "請拿掉這個欄位的 Editable() 或 Switch()。")
		}
	}
	if len(g.filters.all) > 0 || len(g.filters.scopes) > 0 {
		refuse("篩選", "請拿掉 Filters() 裡的篩選、選擇器和範圍。")
	}
	for _, a := range g.actions {
		if a.target == targetBatch {
			refuse("BatchAction()（樹狀列表不能多選）", "請拿掉 BatchAction()；Deletable() 的刪除在樹狀列表只會出現在每個節點上。")
		}
	}
}

// checkTreeLayout panics on a fixed column in a tree, as Laravel's columnLayout() (Grid.php:444):
// a tree lays its first column out with indents and elbows. Go has no combined headers.
func (g *Grid) checkTreeLayout() {
	if g.tree == nil {
		return
	}
	for _, c := range g.columns {
		if c.fixed != "" {
			panic("brume: 列表「" + g.title + "」用了 TreeView()，樹狀列表不支援固定欄位（Fixed()）。請拿掉 Fixed()，或拿掉 TreeView()。")
		}
	}
}

// checkOrderNotEdited panics on an inline editor of the order field, which would fight with the
// order saves.
func (g *Grid) checkOrderNotEdited() {
	column := g.orderDecl.column
	for _, c := range g.columns {
		if c.editor != nil && c.key == column {
			panic("brume: 排序欄位「" + column + "」由 Orderable() 管理，不能同時行內編輯（欄位「" + c.key + "」）。請拿掉這個欄位的 Editable() 或 Switch()。")
		}
	}
}

// orderingLabel is the 調整順序 label field: ReorderLabel's, else the Primary column's key, else
// the first column's, else the Source's key.
func (g *Grid) orderingLabel() string {
	if g.reorderLabel != "" {
		return g.reorderLabel
	}
	for _, c := range g.columns {
		if c.primary {
			return c.key
		}
	}
	if len(g.columns) > 0 {
		return g.columns[0].key
	}
	if g.src != nil {
		return g.src.Key().Field
	}
	return ""
}

// orderingSort is the declared order: the order field in its direction, NULLs last, then the key
// ascending.
func (g *Grid) orderingSort() []source.Order {
	sort := []source.Order{{Field: g.orderDecl.column, Desc: g.orderDecl.desc, NullsLast: true}}
	if key := g.src.Key().Field; key != g.orderDecl.column {
		sort = append(sort, source.Order{Field: key})
	}
	return sort
}

// orderingSchema is ListPage.ordering: {mode, column, direction} and maxDepth when set.
func (o *orderingSpec) schema() map[string]any {
	dir := "asc"
	if o.desc {
		dir = "desc"
	}
	out := map[string]any{"mode": o.mode, "column": o.column, "direction": dir}
	if o.maxDepth > 0 {
		out["maxDepth"] = o.maxDepth
	}
	return out
}

// TreeParent is the tree's parent field, "" without TreeView.
//
// Plumbing used by brume.Admin.Resource (the create form's ?_brume_parent prefill); hosts declare
// grids through the builder methods only. These may change before v0.2.
func (g *Grid) TreeParent() string {
	if g.tree == nil {
		return ""
	}
	return g.tree.parent
}

// addChildKey is the key of a Resource tree's 新增子項 row action; addChildParam the create
// form's query parameter it opens the form with (package brume reads it).
const (
	addChildKey   = "add-child"
	addChildParam = "_brume_parent"
)

// addChildAction is 新增子項 on a TreeView grid of a Resource whose create form the user may
// open (env.Resource.CreateURL), unless NoAddChild; nil otherwise (Laravel's addChildAction). It
// needs "update", as every row action, and redirects to the create form with
// ?_brume_parent=<id>. With MaxDepth or AddChild it is visible only on a node AddChild allows
// that is above the last level, which the tree read with ctx tells. A declared row action keyed
// add-child panics.
func (g *Grid) addChildAction(ctx context.Context, env Env) *Action {
	if g.tree == nil || g.tree.opts.NoAddChild || env.Resource == nil || env.Resource.CreateURL == "" {
		return nil
	}
	if g.findDeclared(targetRow, addChildKey) != nil {
		panic("brume: 樹狀列表的「新增子項」操作使用 key「" + addChildKey + "」，請把同 key 的列操作換一個 key，或用 TreeOptions{NoAddChild: true} 關掉新增子項。")
	}
	createURL := env.Resource.CreateURL
	a := &Action{key: addChildKey, label: i18n.T(env.Locale, "grid.tree.add_child", nil), target: targetRow, icon: "plus"}
	a.handler = func(_ context.Context, c *ActionCall) (*Feedback, error) {
		sep := "?"
		if strings.Contains(createURL, "?") {
			sep = "&"
		}
		return (&Feedback{}).Redirect(createURL + sep + addChildParam + "=" + url.QueryEscape(c.Keys[0])), nil
	}
	maxDepth, rule := g.tree.opts.MaxDepth, g.tree.opts.AddChild
	if maxDepth > 0 || rule != nil {
		a.visible = func(row source.Record) bool {
			if rule != nil && !rule(row) {
				return false
			}
			if maxDepth == 0 {
				return true
			}
			id, ok := source.NormalizeKey(g.src.Key(), row[g.src.Key().Field])
			if !ok {
				return false
			}
			h, err := g.treeRows(ctx, false)
			if err != nil {
				// A fallback: the envelope and serveAction read the tree first, and a read
				// error is their logged 500.
				env.logger().Error("brume: grid tree for add-child", "err", err)
				return false
			}
			return h.has(id) && h.depth(id) < maxDepth
		}
	}
	return a
}
