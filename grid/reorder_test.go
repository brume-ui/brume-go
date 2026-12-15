package grid

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// orderSource is a source.DataSource that answers a Query as a database would: its Sort applied
// (NULLs first ascending, unless NullsLast), then Offset and Limit. Update records its key and
// values and writes them into the row; updateErr, when set, answers instead.
type orderSource struct {
	key       source.Key
	rows      []source.Record
	queries   []source.Query
	updates   []update
	updateErr func(key string) error
	log       []string
}

func newOrderSource(rows ...source.Record) *orderSource {
	return &orderSource{key: source.Key{Field: "id", Integer: true}, rows: rows}
}

func (s *orderSource) Key() source.Key { return s.key }

func (s *orderSource) Query(ctx context.Context, q source.Query) (source.Result, error) {
	s.queries = append(s.queries, q)
	s.log = append(s.log, fmt.Sprintf("query lock=%v tx=%v", q.Lock, ctx.Value(txKey{}) != nil))
	rows := slices.Clone(s.rows)
	slices.SortStableFunc(rows, func(a, b source.Record) int {
		for _, o := range q.Sort {
			if c := compareField(a[o.Field], b[o.Field], o); c != 0 {
				return c
			}
		}
		return 0
	})
	start := min(q.Offset, len(rows))
	end := len(rows)
	if q.Limit > 0 {
		end = min(start+q.Limit, end)
	}
	return source.Result{Rows: rows[start:end], Total: len(rows)}, nil
}

// compareField orders a and b by o: NULL is the smallest value, or after every other value
// with NullsLast; numbers compare as numbers, anything else as its string form.
func compareField(a, b any, o source.Order) int {
	if a == nil || b == nil {
		switch {
		case a == nil && b == nil:
			return 0
		case o.NullsLast:
			return map[bool]int{true: 1, false: -1}[a == nil]
		case o.Desc:
			return map[bool]int{true: 1, false: -1}[a == nil]
		}
		return map[bool]int{true: -1, false: 1}[a == nil]
	}
	var c int
	fa, aNum := toFloat(a)
	fb, bNum := toFloat(b)
	if aNum && bNum {
		c = cmp.Compare(fa, fb)
	} else {
		c = strings.Compare(fmt.Sprint(a), fmt.Sprint(b))
	}
	if o.Desc {
		return -c
	}
	return c
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case float64:
		return x, true
	case string:
		var f float64
		_, err := fmt.Sscan(x, &f)
		return f, err == nil
	}
	return 0, false
}

func (s *orderSource) last() source.Query { return s.queries[len(s.queries)-1] }

func (s *orderSource) Find(context.Context, string) (source.Record, error) {
	return nil, source.ErrNotFound
}

func (s *orderSource) Create(context.Context, source.Record) (string, error) { return "", nil }

func (s *orderSource) Update(ctx context.Context, key string, values source.Record) error {
	s.updates = append(s.updates, update{key, maps.Clone(values)})
	s.log = append(s.log, fmt.Sprintf("update %s tx=%v", key, ctx.Value(txKey{}) != nil))
	if s.updateErr != nil {
		if err := s.updateErr(key); err != nil {
			return err
		}
	}
	for _, r := range s.rows {
		if k, _ := source.NormalizeKey(s.key, r[s.key.Field]); k == key {
			maps.Copy(r, values)
			return nil
		}
	}
	return source.ErrNotFound
}

func (s *orderSource) Delete(context.Context, []string) (int, error) { return 0, nil }

// value is the field of the row whose key is id.
func (s *orderSource) value(id int64, field string) any {
	for _, r := range s.rows {
		if r["id"] == id {
			return r[field]
		}
	}
	return "absent"
}

// snapshot is every row, copied.
func (s *orderSource) snapshot() []source.Record {
	out := make([]source.Record, len(s.rows))
	for i, r := range s.rows {
		out[i] = maps.Clone(r)
	}
	return out
}

// txOrderSource is an orderSource with InTx: a failed fn restores the rows as they were.
type txOrderSource struct{ *orderSource }

func (s txOrderSource) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if ctx.Value(txKey{}) != nil {
		return fn(ctx)
	}
	before := s.snapshot()
	s.log = append(s.log, "begin")
	if err := fn(context.WithValue(ctx, txKey{}, true)); err != nil {
		s.rows = before
		s.log = append(s.log, "rollback")
		return err
	}
	s.log = append(s.log, "commit")
	return nil
}

// sortRows are A..D with sort 1..4 (ids 1..4), stored out of order.
func sortRows(sorts ...any) *orderSource {
	names := "ABCDEFGH"
	var rows []source.Record
	for i, v := range sorts {
		rows = append(rows, source.Record{"id": int64(i + 1), "title": names[i : i+1], "sort": v})
	}
	slices.Reverse(rows)
	return newOrderSource(rows...)
}

func listGrid(src source.DataSource, desc bool) *Grid {
	g := New("Banners").Source(src).Orderable("sort", desc)
	g.Column("title", "Title").Primary()
	return g
}

var reorderEnv = Env{Locale: "zh_TW", BaseURL: "/admin/banners"}

// reorder sends body (nil: none) to the reorder endpoint with method and returns the answer,
// checked against its schema: ReorderResponse or ReorderItemsResponse for a 200, else
// ErrorResponse. A POST body is checked against its request schema unless the answer is a 422.
func reorder(t *testing.T, g *Grid, env Env, method string, body any) (int, map[string]any) {
	t.Helper()
	raw := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		raw = string(b)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, "/admin/banners/_brume/reorder", strings.NewReader(raw))
	g.ServeEndpoint(context.Background(), env, w, r, EndpointReorder, "")
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type %q", ct)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %d %q: %v", w.Code, w.Body, err)
	}
	switch {
	case w.Code == 200 && method == "POST":
		contract.Assert(t, out, "ReorderResponse")
	case w.Code == 200:
		contract.Assert(t, out, "ReorderItemsResponse")
	default:
		contract.Assert(t, out, "ErrorResponse")
	}
	if m, ok := body.(map[string]any); ok && method == "POST" && w.Code != 422 {
		var req any
		_ = json.Unmarshal([]byte(raw), &req)
		if ids, list := m["ids"]; list {
			// {} stands for PHP's empty list, outside the schema.
			if _, obj := ids.(map[string]any); !obj {
				contract.Assert(t, req, "ReorderListRequest")
			}
		} else {
			contract.Assert(t, req, "ReorderMoveRequest")
		}
	}
	return w.Code, out
}

func move(t *testing.T, g *Grid, body map[string]any) (int, map[string]any) {
	t.Helper()
	return reorder(t, g, reorderEnv, "POST", body)
}

// sorts is the sort of each title, in id order.
func sorts(s *orderSource) map[string]any {
	out := map[string]any{}
	for _, r := range s.rows {
		out[r["title"].(string)] = r["sort"]
	}
	return out
}

func wantJSON(t *testing.T, what string, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var g any
	_ = json.Unmarshal(b, &g)
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s: %s, want %s", what, b, want)
	}
}

func wantSorts(t *testing.T, s *orderSource, want map[string]int64) {
	t.Helper()
	got := sorts(s)
	for k, v := range want {
		if f, ok := toFloat(got[k]); !ok || f != float64(v) {
			t.Errorf("sorts %v, want %v", got, want)
			return
		}
	}
}

func TestReorderListMove(t *testing.T) {
	src := sortRows(int64(1), int64(2), int64(3), int64(4))
	g := listGrid(src, false)

	// After: the moved row's undo puts it back before its old next row.
	status, body := move(t, g, map[string]any{"id": 1, "after": 3})
	if status != 200 {
		t.Fatalf("after: %d %v", status, body)
	}
	wantJSON(t, "after undo", body, `{"undo":{"id":1,"before":2}}`)
	wantSorts(t, src, map[string]int64{"B": 1, "C": 2, "A": 3, "D": 4})
	if got := len(src.updates); got != 3 {
		t.Errorf("after: %d updates, want 3 (D keeps 4)", got)
	}
	for _, u := range src.updates {
		if len(u.values) != 1 || u.values["sort"] == nil {
			t.Errorf("an update writes only the order field: %v", u)
		}
	}
	// The undo restores the order.
	if status, _ := move(t, g, body["undo"].(map[string]any)); status != 200 {
		t.Fatalf("undo %d", status)
	}
	wantSorts(t, src, map[string]int64{"A": 1, "B": 2, "C": 3, "D": 4})

	// A middle row: back before its old next row.
	_, body = move(t, g, map[string]any{"id": 2, "after": 4})
	wantJSON(t, "middle undo", body, `{"undo":{"id":2,"before":3}}`)
	wantSorts(t, src, map[string]int64{"A": 1, "C": 2, "D": 3, "B": 4})
	move(t, g, body["undo"].(map[string]any))

	// The last row: back after its old previous row.
	_, body = move(t, g, map[string]any{"id": 4, "before": 1})
	wantJSON(t, "last undo", body, `{"undo":{"id":4,"after":3}}`)
	wantSorts(t, src, map[string]int64{"D": 1, "A": 2, "B": 3, "C": 4})
	move(t, g, body["undo"].(map[string]any))
	wantSorts(t, src, map[string]int64{"A": 1, "B": 2, "C": 3, "D": 4})

	// Neither anchor: to the end.
	_, body = move(t, g, map[string]any{"id": 1})
	wantJSON(t, "to the end", body, `{"undo":{"id":1,"before":2}}`)
	wantSorts(t, src, map[string]int64{"B": 1, "C": 2, "D": 3, "A": 4})

	// A scope of one row has no undo.
	one := sortRows(int64(7))
	status, body = move(t, listGrid(one, false), map[string]any{"id": "1"})
	if status != 200 || len(body) != 0 {
		t.Errorf("one row: %d %v", status, body)
	}
	if got := one.value(1, "sort"); got != int64(1) {
		t.Errorf("one row renumbered to %v", got)
	}

	// desc numbers the first row N: D (NULL, last) moved first gets 4.
	src = sortRows(int64(3), int64(2), int64(1), nil)
	g = listGrid(src, true)
	_, body = move(t, g, map[string]any{"id": 4, "before": 1})
	wantJSON(t, "desc undo", body, `{"undo":{"id":4,"after":3}}`)
	wantSorts(t, src, map[string]int64{"A": 3, "B": 2, "C": 1, "D": 4})
	if len(src.updates) != 1 {
		t.Errorf("desc: %d updates, want 1", len(src.updates))
	}
	if want := []source.Order{{Field: "sort", Desc: true, NullsLast: true}, {Field: "id"}}; !reflect.DeepEqual(src.queries[0].Sort, want) {
		t.Errorf("desc scope sort %+v", src.queries[0].Sort)
	}
}

// Review Focus 4: rows 41–45 (sort NULL) come last; the first move numbers the whole scope
// 1..45 and updates only the rows whose value changes.
func TestReorderListRenumbers(t *testing.T) {
	var rows []source.Record
	for i := int64(1); i <= 45; i++ {
		var v any = i
		switch {
		case i > 40:
			v = nil
		case i == 5:
			v = "5.00"
		case i == 6:
			v = 6.0
		}
		rows = append(rows, source.Record{"id": i, "title": fmt.Sprint("banner ", i), "sort": v})
	}
	slices.Reverse(rows)
	src := newOrderSource(rows...)
	g := listGrid(src, false)

	status, body := move(t, g, map[string]any{"id": 2, "after": 3})
	if status != 200 {
		t.Fatalf("%d %v", status, body)
	}
	wantJSON(t, "undo", body, `{"undo":{"id":2,"before":3}}`)
	var keys []string
	for _, u := range src.updates {
		keys = append(keys, u.key)
	}
	if want := []string{"3", "2", "41", "42", "43", "44", "45"}; !reflect.DeepEqual(keys, want) {
		t.Errorf("updated %v, want %v", keys, want)
	}
	for i := int64(1); i <= 45; i++ {
		want := i
		switch i {
		case 2:
			want = 3
		case 3:
			want = 2
		}
		if f, _ := toFloat(src.value(i, "sort")); f != float64(want) {
			t.Errorf("row %d: sort %v, want %d", i, src.value(i, "sort"), want)
		}
	}
	// The scope: one locked query, the whole Source in its order, no count, paging or search.
	want := source.Query{Sort: []source.Order{{Field: "sort", NullsLast: true}, {Field: "id"}}, NoCount: true, Lock: true}
	if len(src.queries) != 1 || !reflect.DeepEqual(src.queries[0], want) {
		t.Errorf("queries %+v, want one %+v", src.queries, want)
	}

	// desc numbers N..1.
	src = sortRows(nil, nil, nil)
	move(t, listGrid(src, true), map[string]any{"id": 3, "before": 1})
	wantSorts(t, src, map[string]int64{"C": 3, "A": 2, "B": 1})

	// {ids} that is not exactly the scope writes nothing.
	src = newOrderSource(rows...)
	src.updates = nil
	ids := make([]any, 0, 45)
	for i := 45; i >= 1; i-- {
		ids = append(ids, i)
	}
	for _, bad := range [][]any{ids[1:], append(slices.Clone(ids), 46), append(slices.Clone(ids[1:]), 44)} {
		if status, _ := move(t, listGrid(src, false), map[string]any{"ids": bad}); status != 409 {
			t.Errorf("ids %v: %d, want 409", bad, status)
		}
	}
	if len(src.updates) != 0 {
		t.Errorf("a refused list wrote %v", src.updates)
	}
}

func TestReorderListSave(t *testing.T) {
	src := txOrderSource{sortRows(nil, int64(5), int64(9))} // A NULL, B 5, C 9: B, C, A
	g := listGrid(src, false)
	for _, ids := range [][]any{{3, 1}, {3, 1, 2, 2}, {3, 1, 2, 999}, {3, 1, 1}} {
		status, body := move(t, g, map[string]any{"ids": ids})
		if status != 409 || body["message"] != "項目已經變動，請重新整理後再調整順序。" {
			t.Errorf("ids %v: %d %v", ids, status, body)
		}
	}
	if len(src.updates) != 0 {
		t.Errorf("refused lists wrote %v", src.updates)
	}

	many := []any{3, 1, 2}
	for i := 1000; i <= 1997; i++ {
		many = append(many, i)
	}
	status, body := move(t, g, map[string]any{"ids": many})
	wantJSON(t, "1001 ids", map[string]any{"status": status, "body": body},
		`{"status":422,"body":{"message":"項目太多，無法一次調整順序。","errors":{"ids":["項目太多，無法一次調整順序。"]}}}`)
	// Keyed objects are refused. PHP would save the list-shaped {"0":1,"1":2,"2":3} as a list;
	// every other keyed object is 422 there too (ruling G5c-P4).
	for _, bad := range []any{"x", nil, map[string]any{"a": 1}, 3, map[string]any{"0": 1, "1": 2, "2": 3}} {
		status, body := move(t, g, map[string]any{"ids": bad})
		wantJSON(t, fmt.Sprint("ids ", bad), map[string]any{"status": status, "body": body},
			`{"status":422,"body":{"message":"ids 必須是這個列表的資料編號清單。","errors":{"ids":["ids 必須是這個列表的資料編號清單。"]}}}`)
	}
	for _, bad := range [][]any{{3, "x", 2}, {3, 1.5, 2}, {3, true, 2}, {3, -1, 2}} {
		status, body := move(t, g, map[string]any{"ids": bad})
		wantJSON(t, fmt.Sprint("ids ", bad), map[string]any{"status": status, "body": body},
			`{"status":422,"body":{"message":"id 的格式不正確：只能是這個列表的資料編號。","errors":{"ids":["id 的格式不正確：只能是這個列表的資料編號。"]}}}`)
	}
	if len(src.updates) != 0 {
		t.Errorf("refused lists wrote %v", src.updates)
	}

	status, body = move(t, g, map[string]any{"ids": []any{3, "1", "02"}})
	if status != 200 || len(body) != 0 {
		t.Fatalf("save: %d %v", status, body)
	}
	wantSorts(t, src.orderSource, map[string]int64{"C": 1, "A": 2, "B": 3})
	if !slices.Contains(src.log, "commit") || !slices.Contains(src.log, "query lock=true tx=true") {
		t.Errorf("save outside a locked transaction: %v", src.log)
	}

	// An empty JSON object is PHP's empty list: a scope of rows makes it a conflict.
	if status, _ := move(t, g, map[string]any{"ids": map[string]any{}}); status != 409 {
		t.Errorf("ids {}: %d, want 409", status)
	}
}

func TestReorderItems(t *testing.T) {
	src := sortRows(int64(3), nil, int64(1))
	src.rows = append(src.rows, source.Record{"id": int64(3), "title": "C", "sort": int64(1)}) // a repeated row
	g := listGrid(src, false)
	status, body := reorder(t, g, reorderEnv, "GET", nil)
	if status != 200 {
		t.Fatalf("%d %v", status, body)
	}
	wantJSON(t, "items", body, `{"items":[{"id":3,"label":"C"},{"id":1,"label":"A"},{"id":2,"label":"B"}]}`)
	want := source.Query{Sort: []source.Order{{Field: "sort", NullsLast: true}, {Field: "id"}}, NoCount: true, Limit: 1001}
	if !reflect.DeepEqual(src.last(), want) {
		t.Errorf("items query %+v, want %+v", src.last(), want)
	}
	if status, _ := reorder(t, g, reorderEnv, "HEAD", nil); status != 200 {
		t.Errorf("HEAD %d", status)
	}

	// ReorderLabel's field, as a string; a non-scalar is "".
	src = newOrderSource(
		source.Record{"id": int64(1), "title": "A", "sort": int64(1), "shop": int64(7)},
		source.Record{"id": int64(2), "title": "B", "sort": int64(2), "shop": 1.5},
		source.Record{"id": int64(3), "title": "C", "sort": int64(3), "shop": []any{1}},
		source.Record{"id": int64(4), "title": "D", "sort": int64(4), "shop": nil},
		source.Record{"id": int64(5), "title": "E", "sort": int64(5), "shop": true},
	)
	g = listGrid(src, false).ReorderLabel("shop")
	_, body = reorder(t, g, reorderEnv, "GET", nil)
	wantJSON(t, "labels", body, `{"items":[{"id":1,"label":"7"},{"id":2,"label":"1.5"},{"id":3,"label":""},{"id":4,"label":""},{"id":5,"label":"1"}]}`)

	// String keys stay strings.
	src = newOrderSource(source.Record{"id": "007", "title": "x", "sort": int64(1)})
	src.key = source.Key{Field: "id"}
	_, body = reorder(t, listGrid(src, false), reorderEnv, "GET", nil)
	wantJSON(t, "string keys", body, `{"items":[{"id":"007","label":"x"}]}`)

	// More than 1000 rows.
	var rows []source.Record
	for i := int64(1); i <= 1001; i++ {
		rows = append(rows, source.Record{"id": i, "title": "N", "sort": nil})
	}
	big := newOrderSource(rows...)
	status, body = reorder(t, listGrid(big, false), reorderEnv, "GET", nil)
	if status != 422 || body["message"] != "項目太多，無法一次調整順序。" || body["errors"] == nil {
		t.Errorf("1001 rows: %d %v", status, body)
	}
	// A move has no cap.
	if status, _ := move(t, listGrid(big, false), map[string]any{"id": 1}); status != 200 {
		t.Errorf("move in 1001 rows: %d", status)
	}
	if got := big.value(1, "sort"); got != int64(1001) {
		t.Errorf("moved to the end: %v", got)
	}

	// A tree has no 調整順序 dialog; a grid without ordering has no endpoint.
	tree := treeOf(nil, TreeOptions{})
	if status, body := reorder(t, tree, reorderEnv, "GET", nil); status != 404 || body["message"] != "這個列表沒有提供這項功能。" {
		t.Errorf("tree GET: %d %v", status, body)
	}
	plain := New("Plain").Source(sortRows(int64(1)))
	plain.Column("title", "Title")
	for _, method := range []string{"GET", "POST"} {
		if status, _ := reorder(t, plain, reorderEnv, method, map[string]any{"ids": []any{}}); status != 404 {
			t.Errorf("no ordering %s: %d", method, status)
		}
	}

	// POST needs update, before anything else; GET only the page's view.
	viewOnly := Env{Locale: "zh_TW", BaseURL: "/admin/banners", Can: canOnly("view")}
	src = sortRows(int64(1), int64(2))
	if status, _ := reorder(t, listGrid(src, false), viewOnly, "POST", map[string]any{"id": 1}); status != 403 {
		t.Errorf("POST without update: %d", status)
	}
	if status, _ := reorder(t, plain, viewOnly, "POST", map[string]any{"id": 1}); status != 403 {
		t.Errorf("POST without update, no ordering: %d", status)
	}
	if status, _ := reorder(t, listGrid(src, false), viewOnly, "GET", nil); status != 200 {
		t.Errorf("GET view only: %d", status)
	}
	if len(src.updates) != 0 {
		t.Errorf("a refused POST wrote %v", src.updates)
	}
}

// treeRowsOf is A (1) with A1 (2) and A2 (3), and B (4) with B1 (5) and its child B1a (6).
func treeRowsOf() []source.Record {
	return []source.Record{
		{"id": int64(6), "parent_id": int64(5), "position": int64(1), "name": "B1a"},
		{"id": int64(4), "parent_id": nil, "position": int64(2), "name": "B"},
		{"id": int64(3), "parent_id": int64(1), "position": int64(2), "name": "A2"},
		{"id": int64(1), "parent_id": nil, "position": int64(1), "name": "A"},
		{"id": int64(5), "parent_id": int64(4), "position": int64(1), "name": "B1"},
		{"id": int64(2), "parent_id": int64(1), "position": int64(1), "name": "A1"},
	}
}

// treeOf is a TreeView grid over rows (treeRowsOf when nil) in a transactional source.
func treeOf(rows []source.Record, opts TreeOptions) *Grid {
	if rows == nil {
		rows = treeRowsOf()
	}
	g := New("Tree").Source(txOrderSource{newOrderSource(rows...)})
	g.Column("name", "Name").Primary()
	g.TreeView("parent_id", "position", opts)
	return g
}

func srcOf(g *Grid) *orderSource { return g.src.(txOrderSource).orderSource }

// layout is each row's parent and position, by name.
func layout(s *orderSource) map[string]string {
	names := map[any]string{}
	for _, r := range s.rows {
		names[r["id"]] = r["name"].(string)
	}
	out := map[string]string{}
	for _, r := range s.rows {
		p := "-"
		if r["parent_id"] != nil {
			if n, ok := names[r["parent_id"]]; ok {
				p = n
			} else {
				p = fmt.Sprint(r["parent_id"])
			}
		}
		out[r["name"].(string)] = fmt.Sprintf("%s/%v", p, r["position"])
	}
	return out
}

func wantLayout(t *testing.T, what string, s *orderSource, want map[string]string) {
	t.Helper()
	if got := layout(s); !reflect.DeepEqual(got, want) {
		t.Errorf("%s: layout %v, want %v", what, got, want)
	}
}

// Inside a transaction the scope is locked (in key order) before it is read in order: PostgreSQL
// sorts a locking read before it locks, so a reorder that waited would renumber the old order
// (dbtest's TestReorderWaitsForCommittedOrder). Without a Transactor there is one read.
func TestReorderLocksBeforeReadingOrder(t *testing.T) {
	ordered := source.Query{Sort: []source.Order{{Field: "sort", NullsLast: true}, {Field: "id"}}, NoCount: true, Lock: true}
	tx := txOrderSource{sortRows(int64(1), int64(2), int64(3))}
	if status, body := move(t, listGrid(tx, false), map[string]any{"id": 3, "before": 1}); status != 200 {
		t.Fatalf("%d %v", status, body)
	}
	if want := []source.Query{{Sort: []source.Order{{Field: "id"}}, NoCount: true, Lock: true}, ordered}; !reflect.DeepEqual(tx.queries, want) {
		t.Errorf("transactor queries %+v", tx.queries)
	}
	if want := []string{"begin", "query lock=true tx=true", "query lock=true tx=true"}; !reflect.DeepEqual(tx.log[:3], want) {
		t.Errorf("log %v", tx.log)
	}

	plain := sortRows(int64(1), int64(2), int64(3))
	if status, body := move(t, listGrid(plain, false), map[string]any{"id": 3, "before": 1}); status != 200 {
		t.Fatalf("%d %v", status, body)
	}
	if !reflect.DeepEqual(plain.queries, []source.Query{ordered}) {
		t.Errorf("plain queries %+v", plain.queries)
	}
}

func TestReorderTreeMove(t *testing.T) {
	// Within siblings: only that group is renumbered, no parent written.
	g := treeOf(nil, TreeOptions{})
	src := srcOf(g)
	status, body := move(t, g, map[string]any{"id": 3, "parent": 1, "before": 2})
	if status != 200 {
		t.Fatalf("%d %v", status, body)
	}
	wantJSON(t, "siblings undo", body, `{"undo":{"id":3,"parent":1,"after":2}}`)
	wantLayout(t, "siblings", src, map[string]string{"A": "-/1", "A1": "A/2", "A2": "A/1", "B": "-/2", "B1": "B/1", "B1a": "B1/1"})
	if !reflect.DeepEqual(src.updates, []update{{"3", source.Record{"position": int64(1)}}, {"2", source.Record{"position": int64(2)}}}) {
		t.Errorf("siblings updates %v", src.updates)
	}
	if want := []source.Query{
		{Sort: []source.Order{{Field: "id"}}, NoCount: true, Lock: true},
		{Sort: []source.Order{{Field: "position", NullsLast: true}, {Field: "id"}}, NoCount: true, Lock: true},
	}; !reflect.DeepEqual(src.queries, want) {
		t.Errorf("tree scope %+v", src.queries)
	}
	if want := []string{"begin", "query lock=true tx=true", "query lock=true tx=true", "update 3 tx=true", "update 2 tx=true", "commit"}; !reflect.DeepEqual(src.log, want) {
		t.Errorf("log %v", src.log)
	}
	move(t, g, body["undo"].(map[string]any))
	wantLayout(t, "siblings undone", src, map[string]string{"A": "-/1", "A1": "A/1", "A2": "A/2", "B": "-/2", "B1": "B/1", "B1a": "B1/1"})

	// To another parent: the old and new groups renumbered, the parent written.
	src.updates = nil
	_, body = move(t, g, map[string]any{"id": 2, "parent": 4, "after": 5})
	wantJSON(t, "reparent undo", body, `{"undo":{"id":2,"parent":1,"before":3}}`)
	wantLayout(t, "reparent", src, map[string]string{"A": "-/1", "A2": "A/1", "B": "-/2", "B1": "B/1", "A1": "B/2", "B1a": "B1/1"})
	if !reflect.DeepEqual(src.updates, []update{{"3", source.Record{"position": int64(1)}}, {"2", source.Record{"position": int64(2), "parent_id": int64(4)}}}) {
		t.Errorf("reparent updates %v", src.updates)
	}
	move(t, g, body["undo"].(map[string]any))
	wantLayout(t, "reparent undone", src, map[string]string{"A": "-/1", "A1": "A/1", "A2": "A/2", "B": "-/2", "B1": "B/1", "B1a": "B1/1"})

	// To the top level, last: NULL written; the undo names the old parent.
	src.updates = nil
	_, body = move(t, g, map[string]any{"id": 5, "parent": nil})
	wantJSON(t, "top undo", body, `{"undo":{"id":5,"parent":4}}`)
	wantLayout(t, "top", src, map[string]string{"A": "-/1", "A1": "A/1", "A2": "A/2", "B": "-/2", "B1": "-/3", "B1a": "B1/1"})
	if !reflect.DeepEqual(src.updates, []update{{"5", source.Record{"position": int64(3), "parent_id": nil}}}) {
		t.Errorf("top updates %v", src.updates)
	}
	move(t, g, body["undo"].(map[string]any))

	// A root's undo has parent null.
	_, body = move(t, g, map[string]any{"id": "4", "parent": "1", "before": "2"})
	wantJSON(t, "root undo", body, `{"undo":{"id":4,"parent":null,"after":1}}`)
	wantLayout(t, "root moved", src, map[string]string{"A": "-/1", "B": "A/1", "A1": "A/2", "A2": "A/3", "B1": "B/1", "B1a": "B1/1"})
	move(t, g, body["undo"].(map[string]any))
	wantLayout(t, "root back", src, map[string]string{"A": "-/1", "A1": "A/1", "A2": "A/2", "B": "-/2", "B1": "B/1", "B1a": "B1/1"})

	// String keys stay strings in the undo.
	rows := []source.Record{
		{"id": "r", "parent_id": nil, "position": int64(1), "name": "r"},
		{"id": "007", "parent_id": "r", "position": int64(1), "name": "007"},
		{"id": "b", "parent_id": "r", "position": int64(2), "name": "b"},
		{"id": "s", "parent_id": nil, "position": int64(2), "name": "s"},
	}
	sg := treeOf(rows, TreeOptions{})
	srcOf(sg).key = source.Key{Field: "id"}
	_, body = move(t, sg, map[string]any{"id": "007", "parent": "s"})
	wantJSON(t, "string undo", body, `{"undo":{"id":"007","parent":"r","before":"b"}}`)
	wantLayout(t, "string keys", srcOf(sg), map[string]string{"r": "-/1", "b": "r/1", "s": "-/2", "007": "s/1"})
}

// Review Focus 1 and every 422 of the endpoint: nothing is written.
func TestReorderTreeRefusals(t *testing.T) {
	g := treeOf(nil, TreeOptions{})
	src := srcOf(g)
	before := layout(src)
	const (
		invalid    = "id 的格式不正確：只能是這個列表的資料編號。"
		conflict   = "項目已經變動，請重新整理後再調整順序。"
		descendant = "不能把項目移到自己或自己的子項底下。"
	)
	cases := []struct {
		name   string
		body   map[string]any
		status int
		key    string
		msg    string
	}{
		{"ids on a tree", map[string]any{"ids": []any{1}}, 422, "ids", "樹狀列表一次只能移動一個項目，不能整批儲存順序。"},
		{"both anchors", map[string]any{"id": 2, "parent": 1, "before": 3, "after": 3}, 422, "before", "只能指定 before 或 after 其中一個。"},
		{"no parent", map[string]any{"id": 2, "before": 3}, 422, "parent", "樹狀列表移動時必須指定 parent（移到最上層時為 null）。"},
		{"no id", map[string]any{"parent": 1}, 422, "id", invalid},
		{"id true", map[string]any{"id": true, "parent": 1}, 422, "id", invalid},
		{"id 1.5", map[string]any{"id": 1.5, "parent": 1}, 422, "id", invalid},
		{"id -1", map[string]any{"id": -1, "parent": 1}, 422, "id", invalid},
		{"id x", map[string]any{"id": "x", "parent": 1}, 422, "id", invalid},
		{"before x", map[string]any{"id": 2, "parent": 1, "before": "x"}, 422, "before", invalid},
		{"after null", map[string]any{"id": 2, "parent": 1, "after": nil}, 422, "after", invalid},
		{"parent x", map[string]any{"id": 2, "parent": "x"}, 422, "parent", invalid},
		{"before self", map[string]any{"id": 2, "parent": 1, "before": "002"}, 422, "before", "不能把項目移到自己的前面或後面。"},
		{"after self", map[string]any{"id": 2, "parent": 1, "after": 2}, 422, "after", "不能把項目移到自己的前面或後面。"},
		{"self parent", map[string]any{"id": 2, "parent": 2}, 422, "parent", descendant},
		{"parent in subtree", map[string]any{"id": 4, "parent": 6}, 422, "parent", descendant},
		{"anchor under another parent", map[string]any{"id": 2, "parent": 4, "before": 3}, 409, "", conflict},
		{"anchor a root, parent given", map[string]any{"id": 2, "parent": 1, "after": 4}, 409, "", conflict},
		{"anchor a child, top level", map[string]any{"id": 4, "parent": nil, "after": 2}, 409, "", conflict},
		{"deleted row", map[string]any{"id": 99, "parent": 1}, 409, "", conflict},
		{"deleted parent", map[string]any{"id": 2, "parent": 99}, 409, "", conflict},
		{"deleted anchor", map[string]any{"id": 2, "parent": 1, "before": 99}, 409, "", conflict},
	}
	for _, c := range cases {
		status, body := move(t, g, c.body)
		if status != c.status || body["message"] != c.msg {
			t.Errorf("%s: %d %v, want %d %q", c.name, status, body, c.status, c.msg)
			continue
		}
		errs, _ := body["errors"].(map[string]any)
		if c.key != "" && !reflect.DeepEqual(errs, map[string]any{c.key: []any{c.msg}}) {
			t.Errorf("%s: errors %v, want %s", c.name, errs, c.key)
		}
		if c.key == "" && errs != nil {
			t.Errorf("%s: a 409 with errors %v", c.name, errs)
		}
	}
	if len(src.updates) != 0 || !reflect.DeepEqual(layout(src), before) {
		t.Errorf("a refusal wrote %v", src.updates)
	}

	// A list refuses parent.
	status, body := move(t, listGrid(sortRows(int64(1), int64(2)), false), map[string]any{"id": 1, "parent": nil})
	wantJSON(t, "list parent", map[string]any{"status": status, "body": body},
		`{"status":422,"body":{"message":"這個列表不是樹狀結構，移動時不能指定 parent。","errors":{"parent":["這個列表不是樹狀結構，移動時不能指定 parent。"]}}}`)
	// Laravel's normalizeId drops leading zeros: "002" is row 2 of an integer key.
	if status, body := move(t, g, map[string]any{"id": "002", "parent": 1}); status != 200 {
		t.Errorf("002: %d %v", status, body)
	}
}

// Review Focus 3: maxDepth is checked only on a reparent.
func TestReorderMaxDepth(t *testing.T) {
	rows := []source.Record{
		{"id": int64(1), "parent_id": nil, "position": int64(1), "name": "A"},
		{"id": int64(2), "parent_id": int64(1), "position": int64(1), "name": "A1"},
		{"id": int64(3), "parent_id": nil, "position": int64(2), "name": "B"},
		{"id": int64(4), "parent_id": int64(3), "position": int64(1), "name": "B1"},
		{"id": int64(5), "parent_id": int64(4), "position": int64(1), "name": "deep1"},
		{"id": int64(6), "parent_id": int64(4), "position": int64(2), "name": "deep2"},
	}
	g := treeOf(rows, TreeOptions{MaxDepth: 2})
	src := srcOf(g)
	status, body := move(t, g, map[string]any{"id": 3, "parent": 1})
	wantJSON(t, "too deep", map[string]any{"status": status, "body": body},
		`{"status":422,"body":{"message":"最多只能有 2 層。","errors":{"parent":["最多只能有 2 層。"]}}}`)
	if len(src.updates) != 0 {
		t.Errorf("too deep wrote %v", src.updates)
	}
	if status, body := reorder(t, g, Env{Locale: "en", BaseURL: "/admin/banners"}, "POST", map[string]any{"id": 4, "parent": 2}); status != 422 || body["message"] != "The tree can have at most 2 levels." {
		t.Errorf("en: %d %v", status, body)
	}
	// Already at level 3 (older data): still reordered in place.
	if status, body := move(t, g, map[string]any{"id": 6, "parent": 4, "before": 5}); status != 200 {
		t.Errorf("in place at level 3: %d %v", status, body)
	}
	// Within the limit.
	for _, b := range []map[string]any{{"id": 2, "parent": 3}, {"id": 5, "parent": nil}} {
		if status, body := move(t, g, b); status != 200 {
			t.Errorf("%v: %d %v", b, status, body)
		}
	}
	wantLayout(t, "max depth", src, map[string]string{"A": "-/1", "B": "-/2", "B1": "B/1", "A1": "B/2", "deep2": "B1/1", "deep1": "-/3"})
}

// Review Focus 2, the write half: the top level is written as Root; an orphan or a cycle member
// reordered among the roots keeps its stored parent.
func TestTreeRootValueWrites(t *testing.T) {
	rows := []source.Record{
		{"id": int64(1), "parent_id": int64(0), "position": int64(1), "name": "R"},
		{"id": int64(2), "parent_id": int64(1), "position": int64(1), "name": "C"},
		{"id": int64(3), "parent_id": int64(99), "position": int64(2), "name": "orphan"},
		{"id": int64(4), "parent_id": int64(5), "position": int64(3), "name": "P"},
		{"id": int64(5), "parent_id": int64(4), "position": int64(4), "name": "Q"},
	}
	g := treeOf(rows, TreeOptions{Root: 0})
	src := srcOf(g)

	_, body := move(t, g, map[string]any{"id": 2, "parent": nil})
	wantJSON(t, "child to top undo", body, `{"undo":{"id":2,"parent":1}}`)
	if !reflect.DeepEqual(src.updates, []update{{"2", source.Record{"position": int64(5), "parent_id": 0}}}) {
		t.Errorf("child to top: %v", src.updates)
	}

	src.updates = nil
	_, body = move(t, g, map[string]any{"id": 3, "parent": nil, "before": 1})
	wantJSON(t, "orphan undo", body, `{"undo":{"id":3,"parent":null,"before":4}}`)
	for _, u := range src.updates {
		if _, ok := u.values["parent_id"]; ok {
			t.Errorf("an orphan reordered among the roots: %v", u)
		}
	}
	if got := src.value(3, "parent_id"); got != int64(99) {
		t.Errorf("orphan parent %v", got)
	}

	src.updates = nil
	move(t, g, map[string]any{"id": 5, "parent": nil, "before": 4})
	for _, u := range src.updates {
		if _, ok := u.values["parent_id"]; ok {
			t.Errorf("a cycle member reordered among the roots: %v", u)
		}
	}
	wantLayout(t, "roots", src, map[string]string{"orphan": "99/1", "R": "0/2", "Q": "P/3", "P": "Q/4", "C": "0/5"})

	// A cycle member moved under the row it is stored under: only its order is written, the
	// stored parent compared as a string.
	rows = []source.Record{
		{"id": int64(1), "parent_id": int64(0), "position": int64(1), "name": "R"},
		{"id": int64(4), "parent_id": "5", "position": int64(2), "name": "P"},
		{"id": int64(5), "parent_id": int64(4), "position": int64(3), "name": "Q"},
	}
	g = treeOf(rows, TreeOptions{Root: 0})
	if status, body := move(t, g, map[string]any{"id": 4, "parent": 5}); status != 200 {
		t.Fatalf("cycle: %d %v", status, body)
	}
	if want := []update{{"5", source.Record{"position": int64(2)}}, {"4", source.Record{"position": int64(1)}}}; !reflect.DeepEqual(srcOf(g).updates, want) {
		t.Errorf("updates %v, want %v", srcOf(g).updates, want)
	}
}

func TestOrderSaved(t *testing.T) {
	var calls [][]string
	var inTx []bool
	var fail error
	src := txOrderSource{sortRows(int64(1), int64(2), int64(3), int64(4))}
	var logs bytes.Buffer
	env := reorderEnv
	env.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	g := listGrid(src, false).OrderSaved(func(ctx context.Context, changed []string) error {
		calls = append(calls, changed)
		inTx = append(inTx, ctx.Value(txKey{}) != nil)
		return fail
	})

	if status, _ := reorder(t, g, env, "POST", map[string]any{"id": 2, "after": 3}); status != 200 {
		t.Fatalf("move %d", status)
	}
	if !reflect.DeepEqual(calls, [][]string{{"3", "2"}}) || !reflect.DeepEqual(inTx, []bool{true}) {
		t.Errorf("calls %v in tx %v", calls, inTx)
	}

	// Nothing changed: not called.
	calls = nil
	if status, body := reorder(t, g, env, "POST", map[string]any{"id": 4}); status != 200 || len(calls) != 0 {
		t.Errorf("no change: %d %v, calls %v", status, body, calls)
	}

	// An error rolls every write back: a logged 500.
	fail = errors.New("cache down")
	status, body := reorder(t, g, env, "POST", map[string]any{"ids": []any{4, 3, 2, 1}})
	if status != 500 || body["message"] == nil {
		t.Errorf("failing hook: %d %v", status, body)
	}
	wantSorts(t, src.orderSource, map[string]int64{"A": 1, "C": 2, "B": 3, "D": 4})
	if src.log[len(src.log)-1] != "rollback" || !strings.Contains(logs.String(), "cache down") {
		t.Errorf("log %v / %s", src.log, logs.String())
	}

	// Even one that wraps source.ErrNotFound (ruling R5): only a scope read or an Update maps
	// that to the 409.
	fail = fmt.Errorf("cache lookup: %w", source.ErrNotFound)
	if status, _ := reorder(t, g, env, "POST", map[string]any{"ids": []any{4, 3, 2, 1}}); status != 500 || !strings.Contains(logs.String(), "cache lookup") {
		t.Errorf("hook ErrNotFound: %d %s", status, logs.String())
	}
	wantSorts(t, src.orderSource, map[string]int64{"A": 1, "C": 2, "B": 3, "D": 4})

	// A *page.ValidationError is its ErrorResponse.
	fail = page.Invalid("sort", "順序被鎖定")
	status, body = reorder(t, g, env, "POST", map[string]any{"id": 1, "after": 4})
	wantJSON(t, "validation", map[string]any{"status": status, "body": body},
		`{"status":422,"body":{"message":"順序被鎖定","errors":{"sort":["順序被鎖定"]}}}`)
	wantSorts(t, src.orderSource, map[string]int64{"A": 1, "C": 2, "B": 3, "D": 4})
	v := page.Invalid("sort", "衝突")
	v.Status = 409
	fail = v
	if status, _ := reorder(t, g, env, "POST", map[string]any{"id": 1, "after": 4}); status != 409 {
		t.Errorf("its status: %d", status)
	}

	// A tree's move calls it too, with the keys it wrote.
	fail, calls = nil, nil
	tg := treeOf(nil, TreeOptions{}).OrderSaved(func(_ context.Context, changed []string) error {
		calls = append(calls, changed)
		return nil
	})
	move(t, tg, map[string]any{"id": 2, "parent": 4})
	if !reflect.DeepEqual(calls, [][]string{{"3", "2"}}) {
		t.Errorf("tree calls %v", calls)
	}
}

func TestReorderWriteErrors(t *testing.T) {
	// A row gone by the time it is written: 409, rolled back.
	src := txOrderSource{sortRows(int64(2), int64(1), int64(3))}
	src.updateErr = func(key string) error {
		if key == "1" {
			return source.ErrNotFound
		}
		return nil
	}
	status, body := move(t, listGrid(src, false), map[string]any{"id": 3, "before": 2})
	if status != 409 || body["message"] != "項目已經變動，請重新整理後再調整順序。" {
		t.Errorf("not found: %d %v", status, body)
	}
	wantSorts(t, src.orderSource, map[string]int64{"A": 2, "B": 1, "C": 3})

	// Anything else: a logged 500.
	var logs bytes.Buffer
	env := reorderEnv
	env.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	src.updateErr = func(string) error { return errors.New("disk full") }
	if status, _ := reorder(t, listGrid(src, false), env, "POST", map[string]any{"id": 3, "before": 2}); status != 500 || !strings.Contains(logs.String(), "disk full") {
		t.Errorf("write error: %d %s", status, logs.String())
	}
}
