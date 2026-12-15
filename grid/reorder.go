package grid

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// reorderMaxItems is the most rows the 調整順序 dialog lists or one whole-order save takes; a
// move has no cap.
const reorderMaxItems = 1000

// errReorderConflict is the 409 of a request naming rows that are no longer what the Source
// holds (one was deleted, added or moved elsewhere), as Laravel's ReorderConflict: the page
// reloads instead of saving a partial order.
var errReorderConflict = errors.New("brume: the rows to reorder have changed")

// serveReorder answers <page>/_brume/reorder as brume-laravel's GridEndpointController::reorder
// and reorderItems with its Reorderer: GET (and HEAD) the rows of the 調整順序 dialog, POST a
// move of one row (ReorderMoveRequest) or, on a list, the whole order (ReorderListRequest). POST
// needs "update", refused with a 403 before anything else; a grid without ordering is a 404, and
// so is GET on a tree.
//
// The scope is the whole Source, never the list's search, filters or sort, read with
// Query.Lock inside the Source's transaction (when it is a source.Transactor). A list save
// renumbers the whole scope 1..N (N..1 with desc), a tree move the old and the new sibling
// groups; only rows whose value changes are written, each with one Update of the order field (and
// the parent field for the moved row). OrderSaved then runs, in the same transaction when the
// Source is a source.Transactor.
func (g *Grid) serveReorder(ctx context.Context, env Env, w http.ResponseWriter, r *http.Request) {
	post := r.Method == http.MethodPost
	if post && !env.can("update") {
		forbidden(env, w)
		return
	}
	o := g.ordering()
	if o == nil || !post && o.mode == "tree" {
		g.unavailable(env, w)
		return
	}
	if g.src == nil {
		serverError(env, w, r, "grid reorder", errors.New("brume: the grid has no Source"))
		return
	}
	if !post {
		g.reorderItems(ctx, env, w, r, o)
		return
	}

	body, tooLarge := readJSONBody(r)
	if tooLarge {
		bodyTooLarge(w)
		return
	}
	var answer any
	var err error
	if raw, ok := body["ids"]; ok {
		answer, err = g.saveList(ctx, env.Locale, o, raw)
	} else {
		answer, err = g.move(ctx, env.Locale, o, body)
	}
	var refusal *page.ValidationError
	var hook *orderSavedError
	switch {
	case errors.As(err, &refusal):
		refusal.Write(w)
	case errors.As(err, &hook):
		serverError(env, w, r, "grid reorder", hook.err)
	case errors.Is(err, errReorderConflict), errors.Is(err, source.ErrNotFound):
		WriteError(w, http.StatusConflict, i18n.T(env.Locale, "grid.reorder.conflict", nil), nil)
	case err != nil:
		serverError(env, w, r, "grid reorder", err)
	default:
		writeJSON(w, answer)
	}
}

// reorderItems is the ReorderItemsResponse: every row of the scope in order, as {id, label}, or
// a 422 past reorderMaxItems.
func (g *Grid) reorderItems(ctx context.Context, env Env, w http.ResponseWriter, r *http.Request, o *orderingSpec) {
	res, err := g.src.Query(ctx, source.Query{Sort: g.orderingSort(), NoCount: true, Limit: reorderMaxItems + 1})
	if err != nil {
		serverError(env, w, r, "grid reorder items", err)
		return
	}
	items := []map[string]any{}
	seen := map[string]bool{}
	k := g.src.Key()
	for _, row := range res.Rows {
		id, err := g.rowID(row)
		if err != nil {
			serverError(env, w, r, "grid reorder items", err)
			return
		}
		norm, _ := source.NormalizeKey(k, row[k.Field])
		if seen[norm] {
			continue
		}
		seen[norm] = true
		items = append(items, map[string]any{"id": id, "label": reorderLabel(row[o.label])})
	}
	if len(items) > reorderMaxItems {
		page.Invalid("ids", i18n.T(env.Locale, "grid.reorder.too_many", nil)).Write(w)
		return
	}
	writeJSON(w, map[string]any{"items": items})
}

// reorderLabel is a label value as PHP's string cast writes a scalar; "" for NULL or anything
// else.
func reorderLabel(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case float32:
		return phpval.Float(float64(x))
	case float64:
		return phpval.Float(x)
	case string, []byte, bool, json.Number:
		return scalarString(x)
	}
	switch reflect.ValueOf(v).Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return scalarString(v)
	}
	return ""
}

// invalid is the 422 of one field.
func invalid(locale, field, key string, args map[string]string) error {
	return page.Invalid(field, i18n.T(locale, key, args))
}

// saveList saves raw, which must be exactly the scope's ids, as the new order (Reorderer::
// saveList): {} answered. A tree takes moves only.
func (g *Grid) saveList(ctx context.Context, locale string, o *orderingSpec, raw any) (any, error) {
	if o.mode == "tree" {
		return nil, invalid(locale, "ids", "grid.reorder.tree_list", nil)
	}
	list, isList := raw.([]any)
	// PHP decodes {} as an empty array, which is a list.
	if obj, ok := raw.(map[string]any); ok && len(obj) == 0 {
		list, isList = []any{}, true
	}
	if !isList {
		return nil, invalid(locale, "ids", "grid.reorder.ids", nil)
	}
	if len(list) > reorderMaxItems {
		return nil, invalid(locale, "ids", "grid.reorder.too_many", nil)
	}
	k := g.src.Key()
	order := make([]string, len(list))
	for i, v := range list {
		id, ok := normalizeID(k, v)
		if !ok {
			return nil, invalid(locale, "ids", "grid.invalid_id", nil)
		}
		order[i] = id
	}
	err := g.inTx(ctx, func(ctx context.Context) error {
		cur, err := g.listScope(ctx)
		if err != nil {
			return err
		}
		if len(order) != len(cur.order) || hasDuplicate(order) || slices.ContainsFunc(order, func(id string) bool { return cur.rows[id] == nil }) {
			return errReorderConflict
		}
		return g.writeList(ctx, o, cur, order)
	})
	return map[string]any{}, err
}

func hasDuplicate(ids []string) bool {
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			return true
		}
		seen[id] = true
	}
	return false
}

// move moves the row id right after `after`, right before `before`, or to the end
// (Reorderer::move), checked in Laravel's order before anything is read. The answer's undo is the
// move that puts the row back; a list of one row has none. In a tree the move names the new
// parent (null for the top level) and the anchor is one of its children; the undo always names
// the old parent.
func (g *Grid) move(ctx context.Context, locale string, o *orderingSpec, body map[string]any) (any, error) {
	_, hasBefore := body["before"]
	_, hasAfter := body["after"]
	if hasBefore && hasAfter {
		return nil, invalid(locale, "before", "grid.reorder.both_anchors", nil)
	}
	tree := o.mode == "tree"
	rawParent, hasParent := body["parent"]
	if !tree && hasParent {
		return nil, invalid(locale, "parent", "grid.reorder.parent", nil)
	}
	if tree && !hasParent {
		return nil, invalid(locale, "parent", "grid.reorder.tree_parent", nil)
	}
	k := g.src.Key()
	id, ok := normalizeID(k, body["id"])
	if !ok {
		return nil, invalid(locale, "id", "grid.invalid_id", nil)
	}
	side := ""
	switch {
	case hasBefore:
		side = "before"
	case hasAfter:
		side = "after"
	}
	anchor := ""
	if side != "" {
		if anchor, ok = normalizeID(k, body[side]); !ok {
			return nil, invalid(locale, side, "grid.invalid_id", nil)
		}
		if anchor == id {
			return nil, invalid(locale, side, "grid.reorder.self", nil)
		}
	}

	var answer any
	if tree {
		parent := ""
		if rawParent != nil {
			if parent, ok = normalizeID(k, rawParent); !ok {
				return nil, invalid(locale, "parent", "grid.invalid_id", nil)
			}
			if parent == id {
				return nil, invalid(locale, "parent", "grid.reorder.descendant", nil)
			}
		}
		err := g.inTx(ctx, func(ctx context.Context) error {
			var err error
			answer, err = g.moveInTree(ctx, locale, o, id, parent, side, anchor)
			return err
		})
		return answer, err
	}

	err := g.inTx(ctx, func(ctx context.Context) error {
		cur, err := g.listScope(ctx)
		if err != nil {
			return err
		}
		from := slices.Index(cur.order, id)
		if from < 0 || anchor != "" && cur.rows[anchor] == nil {
			return errReorderConflict
		}
		order := slices.Clone(cur.order)
		undo := map[string]any{}
		switch {
		case from+1 < len(order):
			undo["before"] = cur.ids[order[from+1]]
		case from > 0:
			undo["after"] = cur.ids[order[from-1]]
		}
		order = slices.Delete(order, from, from+1)
		order = slices.Insert(order, insertAt(order, side, anchor), id)
		if err := g.writeList(ctx, o, cur, order); err != nil {
			return err
		}
		if len(undo) == 0 {
			answer = map[string]any{}
			return nil
		}
		undo["id"] = cur.ids[id]
		answer = map[string]any{"undo": undo}
		return nil
	})
	return answer, err
}

// insertAt is where a row goes in siblings (which no longer hold it): before or after anchor, or
// at the end.
func insertAt(siblings []string, side, anchor string) int {
	switch side {
	case "before":
		return slices.Index(siblings, anchor)
	case "after":
		return slices.Index(siblings, anchor) + 1
	}
	return len(siblings)
}

// listScope is the scope of a list in its current order, read with a lock: each row once.
type listScope struct {
	order []string                 // normalized keys, in order
	rows  map[string]source.Record // by normalized key
	ids   map[string]any           // the key as row.id writes it
}

func (g *Grid) listScope(ctx context.Context) (*listScope, error) {
	rows, err := g.scopeRows(ctx, true)
	if err != nil {
		return nil, err
	}
	k := g.src.Key()
	cur := &listScope{rows: map[string]source.Record{}, ids: map[string]any{}}
	for _, row := range rows {
		id, err := g.rowID(row)
		if err != nil {
			return nil, err
		}
		norm, _ := source.NormalizeKey(k, row[k.Field])
		if cur.rows[norm] != nil {
			continue
		}
		cur.order = append(cur.order, norm)
		cur.rows[norm] = row
		cur.ids[norm] = id
	}
	return cur, nil
}

// scopeRows reads every row of the Source in the ordering's order (the order field NULLs last,
// then the key), with no search, filter, paging or count. With lock the rows are read with
// Query.Lock; when the Source is a source.Transactor they are locked first, by a locking read in
// key order, and only then read in order. PostgreSQL sorts a SELECT ... FOR UPDATE before it takes
// the locks, so a reorder that waited on another's locks would otherwise get the committed values
// back in the old order and renumber them, undoing the other reorder. The second read sees the
// committed rows: on PostgreSQL each statement takes a new snapshot, and a MySQL locking read
// reads the latest rows. The cost is one more read of the whole scope per reorder.
func (g *Grid) scopeRows(ctx context.Context, lock bool) ([]source.Record, error) {
	if _, ok := g.src.(source.Transactor); ok && lock {
		first := source.Query{Sort: []source.Order{{Field: g.src.Key().Field}}, NoCount: true, Lock: true}
		if _, err := g.src.Query(ctx, first); err != nil {
			return nil, err
		}
	}
	res, err := g.src.Query(ctx, source.Query{Sort: g.orderingSort(), NoCount: true, Lock: lock})
	if err != nil {
		return nil, err
	}
	return res.Rows, nil
}

// writeList numbers order 1..N (N..1 with desc), updates the rows whose value changes and hands
// their keys to OrderSaved.
func (g *Grid) writeList(ctx context.Context, o *orderingSpec, cur *listScope, order []string) error {
	var changed []string
	for i, id := range order {
		value := i + 1
		if o.desc {
			value = len(order) - i
		}
		if sameOrderValue(cur.rows[id][o.column], value) {
			continue
		}
		if err := g.src.Update(ctx, id, source.Record{o.column: int64(value)}); err != nil {
			return err
		}
		changed = append(changed, id)
	}
	return g.saved(ctx, changed)
}

// moveInTree moves id under parent ("" for the top level), before or after its child anchor or
// last (Reorderer::moveInTree). Only the old and the new sibling groups are renumbered 1..N; when
// the parent the row is shown under changes, the row also gets its new parent, the tree's Root
// value for the top level, unless it already stores it.
func (g *Grid) moveInTree(ctx context.Context, locale string, o *orderingSpec, id, parent, side, anchor string) (any, error) {
	h, err := g.treeRows(ctx, true)
	if err != nil {
		return nil, err
	}
	if !h.has(id) || parent != "" && !h.has(parent) {
		return nil, errReorderConflict
	}
	if parent != "" && h.within(parent, id) {
		return nil, invalid(locale, "parent", "grid.reorder.descendant", nil)
	}
	if anchor != "" {
		if p, _ := h.parent(anchor); !h.has(anchor) || p != parent {
			return nil, errReorderConflict
		}
	}
	oldParent, _ := h.parent(id)
	reparent := oldParent != parent
	// Only a move to another parent checks the depth: rows already deeper (older data) still
	// reorder in place.
	if reparent && o.maxDepth > 0 && h.depth(parent)+h.height(id) > o.maxDepth {
		return nil, invalid(locale, "parent", "grid.reorder.max_depth", map[string]string{"max": strconv.Itoa(o.maxDepth)})
	}

	key := func(node string) (any, error) {
		if node == "" {
			return nil, nil
		}
		return g.rowID(h.row(node))
	}
	movedKey, err := key(id)
	if err != nil {
		return nil, err
	}
	oldParentKey, err := key(oldParent)
	if err != nil {
		return nil, err
	}
	undo := map[string]any{"id": movedKey, "parent": oldParentKey}
	old := h.children(oldParent)
	from := slices.Index(old, id)
	switch {
	case from+1 < len(old):
		undo["before"], err = key(old[from+1])
	case from > 0:
		undo["after"], err = key(old[from-1])
	}
	if err != nil {
		return nil, err
	}

	old = slices.Delete(old, from, from+1)
	siblings := old
	if reparent {
		siblings = h.children(parent)
	}
	siblings = slices.Insert(siblings, insertAt(siblings, side, anchor), id)

	storedParent := o.root
	if parent != "" {
		if storedParent, err = key(parent); err != nil {
			return nil, err
		}
	}
	groups := [][]string{siblings}
	if reparent {
		groups = [][]string{old, siblings}
	}
	var changed []string
	for _, group := range groups {
		for i, node := range group {
			values := source.Record{}
			if !sameOrderValue(h.value(node), i+1) {
				values[o.column] = int64(i + 1)
			}
			// Only when the shown parent changes: an orphan or a row on a cycle, shown as a root,
			// keeps its stored parent while it is reordered among the roots.
			if node == id && reparent && !sameParent(h.row(node)[o.parent], storedParent) {
				values[o.parent] = storedParent
			}
			if len(values) == 0 {
				continue
			}
			if err := g.src.Update(ctx, node, values); err != nil {
				return nil, err
			}
			changed = append(changed, node)
		}
	}
	if err := g.saved(ctx, changed); err != nil {
		return nil, err
	}
	return map[string]any{"undo": undo}, nil
}

// saved hands the keys of the rows that changed to OrderSaved, when any did. Its error comes
// back as an *orderSavedError.
func (g *Grid) saved(ctx context.Context, changed []string) error {
	if len(changed) == 0 || g.orderSaved == nil {
		return nil
	}
	if err := g.orderSaved(ctx, changed); err != nil {
		return &orderSavedError{err}
	}
	return nil
}

// orderSavedError is an OrderSaved error, kept apart so that only the scope reads and the
// Updates map source.ErrNotFound to the 409: the hook's own errors are a *page.ValidationError's
// answer or a logged 500 (ruling R5), whatever they wrap.
type orderSavedError struct{ err error }

func (e *orderSavedError) Error() string { return e.err.Error() }
func (e *orderSavedError) Unwrap() error { return e.err }

// sameOrderValue reports whether a stored order value equals value as PHP's is_numeric and
// float comparison see it: "3.00", 3.0 and int64(3) are all 3; NULL and a bool never are.
func sameOrderValue(stored any, value int) bool {
	var s string
	switch x := stored.(type) {
	case nil, bool:
		return false
	case string:
		s = x
	case []byte:
		s = string(x)
	case json.Number:
		s = string(x)
	default:
		switch rv := reflect.ValueOf(stored); rv.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return float64(rv.Int()) == float64(value)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return float64(rv.Uint()) == float64(value)
		case reflect.Float32, reflect.Float64:
			return rv.Float() == float64(value)
		}
		return false
	}
	if !phpval.Numeric(s) {
		return false
	}
	f, err := strconv.ParseFloat(strings.Trim(s, " \t\n\r\v\f"), 64)
	return err == nil && f == float64(value)
}

// sameParent reports whether a stored parent value is parent, compared as strings; NULL only
// equals NULL.
func sameParent(stored, parent any) bool {
	if stored == nil || parent == nil {
		return stored == nil && parent == nil
	}
	return scalarString(stored) == scalarString(parent)
}
