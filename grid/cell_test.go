package grid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

func ptr(f float64) *float64 { return &f }

// cellRows are items 1 and 2 of shop 1 and item 3, which the source's scope hides.
func cellRows() *fakeSource {
	f := newFake(
		source.Record{"id": int64(1), "shop": "1", "customer": "Ada", "status": "open", "amount": int64(0), "active": int64(0), "due": time.Date(2026, 2, 28, 9, 30, 0, 0, time.UTC), "price": "12.5"},
		source.Record{"id": int64(2), "shop": "1", "customer": "Bea", "status": "paid", "amount": int64(5), "active": int64(1), "due": nil, "price": nil},
		source.Record{"id": int64(3), "shop": "2", "customer": "Cy", "status": "open", "amount": int64(0), "active": int64(0)},
	)
	f.outScope = map[string]bool{"3": true}
	return f
}

// cellGrid has one column per editor; customer has a Display closure, a maximum length of 5 and
// is required.
func cellGrid(src *fakeSource) *Grid {
	g := New("Cells").Source(src)
	g.Column("shop", "Shop")
	g.Column("customer", "Customer").Editable(TextEditor(5), Required).Display(func(v any, _ source.Record) any { return fmt.Sprint("Customer ", v) })
	g.Column("status", "Status").Editable(SelectEditor(Option{Value: "open", Label: "Open"}, Option{Value: "paid", Label: "Paid"}, Option{Value: "done", Label: "Done"}))
	g.Column("amount", "Amount").Numeric().Editable(NumberEditor(ptr(0), ptr(1000), nil))
	g.Column("active", "Active").Switch("", "")
	g.Column("due", "Due").Editable(DateEditor(false))
	g.Column("price", "Price").Editable(CurrencyEditor("NT$", 2))
	return g
}

// patch sends body (a string as is, anything else as JSON) to the cell endpoint of row id,
// checks the answer against CellUpdateResponse (200) or ErrorResponse, and returns it decoded. A
// 200 never carries feedback.
func patch(t *testing.T, g *Grid, env Env, id string, body any) (int, map[string]any) {
	t.Helper()
	raw, ok := body.(string)
	if !ok {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		raw = string(b)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("PATCH", "/admin/cells/_brume/cells/"+id, strings.NewReader(raw))
	g.ServeEndpoint(context.Background(), env, w, r, EndpointCell, id)
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type %q", ct)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %d %q: %v", w.Code, w.Body, err)
	}
	if w.Code == 200 {
		contract.Assert(t, out, "CellUpdateResponse")
		if _, ok := out["feedback"]; ok {
			t.Errorf("feedback sent: %v", out)
		}
	} else {
		contract.Assert(t, out, "ErrorResponse")
	}
	return w.Code, out
}

func cellBody(column string, value any) map[string]any {
	return map[string]any{"column": column, "value": value}
}

func TestCellCheckOrder(t *testing.T) {
	forbiddenBody := map[string]any{"message": "You don't have permission to use this"}
	cases := []struct {
		name   string
		grid   func(src *fakeSource) *Grid
		can    func(string) bool
		id     string
		body   any
		status int
		want   map[string]any
	}{
		{
			name: "1. no editable column: 404",
			grid: func(src *fakeSource) *Grid {
				g := New("Cells").Source(src)
				g.Column("customer", "Customer")
				return g
			},
			id: "1", body: cellBody("customer", "Eve"), status: 404,
			want: map[string]any{"message": "This list does not offer that."},
		},
		{
			name: "2. the user may edit no column: 403 before the body is read",
			can:  canOnly("view"),
			id:   "x", body: "not json", status: 403, want: forbiddenBody,
		},
		{
			name: "3. not a CellUpdateRequest: 422",
			id:   "x", body: map[string]any{}, status: 422,
			want: map[string]any{
				"message": "The column field is required. (and 1 more error)",
				"errors":  map[string]any{"column": []any{"The column field is required."}, "value": []any{"The value field must be present."}},
			},
		},
		{
			name: "3. not JSON: read as an empty body",
			id:   "1", body: "[", status: 422,
			want: map[string]any{
				"message": "The column field is required. (and 1 more error)",
				"errors":  map[string]any{"column": []any{"The column field is required."}, "value": []any{"The value field must be present."}},
			},
		},
		{
			name: "3. a column that is not a string",
			id:   "1", body: map[string]any{"column": []any{"customer"}, "value": "Eve"}, status: 422,
			want: map[string]any{
				"message": "The column field must be a string.",
				"errors":  map[string]any{"column": []any{"The column field must be a string."}},
			},
		},
		{
			name: "3. a body error comes before a column the user may not edit",
			can:  canOnly("view", "refund"),
			id:   "1", body: map[string]any{"column": "customer"}, status: 422,
			want: map[string]any{
				"message": "The value field must be present.",
				"errors":  map[string]any{"value": []any{"The value field must be present."}},
			},
		},
		{
			name: "4. a column that is not editable: 422, before its permission",
			can:  canOnly("view", "refund"),
			id:   "x", body: cellBody("shop", "2"), status: 422,
			want: map[string]any{"message": "This column cannot be edited here.", "errors": map[string]any{"column": []any{"This column cannot be edited here."}}},
		},
		{
			name: "4. an undeclared field",
			id:   "1", body: cellBody("password", "x"), status: 422,
			want: map[string]any{"message": "This column cannot be edited here.", "errors": map[string]any{"column": []any{"This column cannot be edited here."}}},
		},
		{
			name: "5. a column the user may not edit: 403, before the id",
			can:  canOnly("view", "refund"),
			id:   "x", body: cellBody("customer", "Eve"), status: 403, want: forbiddenBody,
		},
		{
			name: "6. an id that cannot be a key: 422, before the value",
			id:   "1abc", body: cellBody("status", "nope"), status: 422,
			want: map[string]any{"message": "That id is not valid: it must be the id of a row in this list.", "errors": map[string]any{"id": []any{"That id is not valid: it must be the id of a row in this list."}}},
		},
		{
			name: "7. an invalid value: 422 keyed by the column, before the row lookup",
			id:   "99", body: cellBody("status", "nope"), status: 422,
			want: map[string]any{"message": "The selected Status is invalid.", "errors": map[string]any{"status": []any{"The selected Status is invalid."}}},
		},
		{
			name: "8. a row not in the base query: 404",
			id:   "99", body: cellBody("status", "paid"), status: 404,
			want: map[string]any{"message": "This row could not be found. It may have been deleted, or is not in this list."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := cellRows()
			var g *Grid
			if tc.grid != nil {
				g = tc.grid(src)
			} else {
				g = cellGrid(src)
				// A column with its own ability: "refund" lets the user past step 2 only.
				g.Column("note", "Note").Editable(TextareaEditor()).EditPermission("refund")
			}
			env := testEnv
			env.Can = tc.can
			code, body := patch(t, g, env, tc.id, tc.body)
			if code != tc.status || !reflect.DeepEqual(body, tc.want) {
				t.Errorf("got %d %v\nwant %d %v", code, body, tc.status, tc.want)
			}
			if len(src.updates) != 0 {
				t.Errorf("updated %v", src.updates)
			}
		})
	}
}

func TestCellSavesAndAnswersTheRow(t *testing.T) {
	src := cellRows()
	g := cellGrid(src)
	g.RowAction("ship", "Ship").Handle(noop).Visible(func(r source.Record) bool { return r["status"] == "paid" })
	code, body := patch(t, g, testEnv, "001", cellBody("status", "paid"))
	if code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	if want := []update{{"1", source.Record{"status": "paid"}}}; !reflect.DeepEqual(src.updates, want) {
		t.Errorf("updates %v", src.updates)
	}
	// Re-read through the base query by the key, and built as a list row.
	if q := src.last(); !reflect.DeepEqual(q.Keys, []string{"1"}) || !q.NoCount || q.Search != nil || q.Conditions != nil || q.Limit != 0 {
		t.Errorf("re-read %+v", q)
	}
	row := body["row"].(map[string]any)
	want := map[string]any{
		"id": 1.0, "shop": "1", "customer": "Customer Ada", "status": "paid", "amount": 0.0, "active": false,
		"due": "2026-02-28", "price": "12.50",
		"_meta": map[string]any{"raw": map[string]any{"customer": "Ada"}, "actions": []any{"ship"}},
	}
	if !reflect.DeepEqual(row, want) {
		t.Errorf("row %v\nwant %v", row, want)
	}
	if len(body) != 1 {
		t.Errorf("body %v", body)
	}

	// A row the edit moves out of the source's scope is answered as saved.
	src.rows[1]["status"] = "open"
	src.queries = nil
	moved := &scopeOnSave{fakeSource: src}
	g = cellGrid(src).Source(moved)
	code, body = patch(t, g, testEnv, "2", cellBody("customer", "Eve"))
	if code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	if row := body["row"].(map[string]any); row["customer"] != "Customer Eve" || row["id"] != 2.0 {
		t.Errorf("moved row %v", row)
	}
}

// scopeOnSave hides each row it updates from later queries, as an edit that moves a row out of
// the base query.
type scopeOnSave struct{ *fakeSource }

func (s *scopeOnSave) Update(ctx context.Context, key string, values source.Record) error {
	if err := s.fakeSource.Update(ctx, key, values); err != nil {
		return err
	}
	s.outScope[key] = true
	return nil
}

func TestCellIdOutsideScopeIs404(t *testing.T) {
	notFound := map[string]any{"message": "This row could not be found. It may have been deleted, or is not in this list."}
	src := cellRows()
	g := cellGrid(src)
	// Row 3 exists in the table but not in the source's scope.
	code, body := patch(t, g, testEnv, "3", cellBody("customer", "Eve"))
	if code != 404 || !reflect.DeepEqual(body, notFound) {
		t.Errorf("out of scope: %d %v", code, body)
	}
	if len(src.updates) != 0 || src.rows[2]["customer"] != "Cy" {
		t.Errorf("row 3 written: %v", src.updates)
	}
	// The lookup asks the base query for the key only.
	if q := src.last(); !reflect.DeepEqual(q.Keys, []string{"3"}) || !q.NoCount || q.Search != nil || q.Conditions != nil {
		t.Errorf("lookup %+v", q)
	}
	// A case-insensitive collation returning another key's row does not match it.
	src = cellRows()
	src.key = source.Key{Field: "id"}
	src.foldKeys = true
	src.rows[0]["id"] = "abc"
	code, body = patch(t, cellGrid(src), testEnv, "ABC", cellBody("customer", "Eve"))
	if code != 404 || len(src.updates) != 0 {
		t.Errorf("folded key: %d %v %v", code, body, src.updates)
	}
	// The source refusing the update as out of scope is the same 404.
	src = cellRows()
	src.updateErr = fmt.Errorf("wrapped: %w", source.ErrNotFound)
	code, body = patch(t, cellGrid(src), testEnv, "1", cellBody("customer", "Eve"))
	if code != 404 || !reflect.DeepEqual(body, notFound) {
		t.Errorf("update ErrNotFound: %d %v", code, body)
	}
	// Any other error is a 500.
	src = cellRows()
	src.updateErr = errors.New("disk full")
	env := testEnv
	env.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	code, _ = patch(t, cellGrid(src), env, "1", cellBody("customer", "Eve"))
	if code != 500 {
		t.Errorf("update error: %d", code)
	}
}

func TestEditorValueRules(t *testing.T) {
	type tc struct {
		value string // raw JSON
		saved any    // the value given to Update, when errs is nil
		errs  []string
	}
	ed := func(e Editor, rules ...Rule) func(g *Grid) {
		return func(g *Grid) { g.Column("v", "Field").Editable(e, rules...) }
	}
	one := []Option{{Value: "1", Label: "One"}, {Value: "2", Label: "Two"}}
	tables := []struct {
		name   string
		locale string
		column func(g *Grid)
		cases  []tc
	}{
		{"select", "en", ed(SelectEditor(one...)), []tc{
			{`"1"`, "1", nil},
			{`1`, "1", nil},
			{`"01"`, nil, []string{"The selected Field is invalid."}},
			{`true`, nil, []string{"The selected Field is invalid."}},
			{`1.0`, nil, []string{"The selected Field is invalid."}},
			{`["1"]`, nil, []string{"The selected Field is invalid."}},
			{`""`, nil, []string{"The selected Field is invalid."}},
			{`"  "`, nil, []string{"The selected Field is invalid."}},
			{`null`, nil, []string{"The selected Field is invalid."}},
		}},
		{"radio", "zh_TW", ed(RadioEditor(one...)), []tc{
			{`"2"`, "2", nil},
			{`"3"`, nil, []string{"Field 選擇的值無效。"}},
		}},
		{"switch", "en", func(g *Grid) { g.Column("v", "Field").Switch("Yes", "No") }, []tc{
			{`"1"`, true, nil}, {`true`, true, nil}, {`1`, true, nil},
			{`"0"`, false, nil}, {`false`, false, nil}, {`0`, false, nil},
			{`"yes"`, nil, []string{"The Field field must be true or false."}},
			{`2`, nil, []string{"The Field field must be true or false."}},
			{`1.0`, nil, []string{"The Field field must be true or false."}},
			{`null`, nil, []string{"The Field field must be true or false."}},
			{`""`, nil, []string{"The Field field must be true or false."}},
		}},
		{"number", "en", ed(NumberEditor(ptr(0), ptr(1000), nil)), []tc{
			{`"15"`, "15", nil},
			{`15`, int64(15), nil},
			{`1.5`, 1.5, nil},
			{`"abc"`, nil, []string{"The Field field must be a number."}},
			{`-1`, nil, []string{"The Field field must be at least 0."}},
			{`1001`, nil, []string{"The Field field must not be greater than 1000."}},
			{`[5]`, nil, []string{"The Field field must be a number."}},
			{`""`, nil, []string{"The Field field must be a number."}},
		}},
		{"number, whole step", "zh_TW", ed(NumberEditor(nil, ptr(2.5), ptr(1))), []tc{
			{`"2"`, "2", nil},
			{`"1.5"`, nil, []string{"Field 必須是整數。"}},
			{`"3"`, nil, []string{"Field 不得超過 2.5。"}},
			{`1e2`, nil, []string{"Field 不得超過 2.5。"}},
			{`"1e2"`, nil, []string{"Field 必須是整數。", "Field 不得超過 2.5。"}},
		}},
		{"number, fractional step", "en", ed(NumberEditor(nil, nil, ptr(0.5))), []tc{
			{`"1.5"`, "1.5", nil},
		}},
		{"text", "en", ed(TextEditor(5), Required), []tc{
			{`"Eve"`, "Eve", nil},
			{`12345`, int64(12345), nil},
			{`"Evelyn"`, nil, []string{"The Field field must not be greater than 5 characters."}},
			{`"愛麗絲夢遊"`, "愛麗絲夢遊", nil},
			{`""`, nil, []string{"The Field field is required."}},
			{`null`, nil, []string{"The Field field is required."}},
			{`["Eve"]`, nil, []string{"The Field must be text."}},
		}},
		{"textarea keeps a blank", "en", ed(TextareaEditor()), []tc{
			{`"  "`, "  ", nil},
			{`null`, nil, nil},
			{`{"a":1}`, nil, []string{"The Field must be text."}},
		}},
		{"date", "en", ed(DateEditor(false)), []tc{
			{`"2026-02-28"`, "2026-02-28", nil},
			{`"2026-02-30"`, nil, []string{"The Field field must match the format Y-m-d."}},
			{`"2026-2-28"`, nil, []string{"The Field field must match the format Y-m-d."}},
			{`"2026-02-28T14:30"`, nil, []string{"The Field field must match the format Y-m-d."}},
			{`""`, nil, []string{"The Field field must match the format Y-m-d."}},
		}},
		{"datetime", "zh_CN", ed(DateEditor(true)), []tc{
			{`"2026-02-28T14:30"`, "2026-02-28 14:30:00", nil},
			{`"2026-02-28 14:30"`, nil, []string{`Field 必须符合 Y-m-d\TH:i 格式。`}},
			{`"2026-02-30T14:30"`, nil, []string{`Field 必须符合 Y-m-d\TH:i 格式。`}},
		}},
		{"currency", "en", ed(CurrencyEditor("NT$", 2)), []tc{
			{`"1280.5"`, "1280.50", nil},
			{`12`, "12.00", nil},
			{`"-0.001"`, "0.00", nil},
			{`"0.995"`, "1.00", nil},
			{`"abc"`, nil, []string{"The Field field must be a number.", "The Field field format is invalid."}},
			{`"1e3"`, nil, []string{"The Field field format is invalid."}},
		}},
		{"currency, no decimals", "en", ed(CurrencyEditor("", 0)), []tc{
			{`"1280.5"`, "1281", nil},
			{`"-12.4"`, "-12", nil},
		}},
		{"a host rule runs after the editor's, on the prepared value, and messages are unique", "en",
			ed(SelectEditor(one...), func(_, attribute string, v any) string {
				if v == nil {
					return "The selected " + attribute + " is invalid."
				}
				if v == "2" {
					return attribute + " cannot be two."
				}
				return ""
			}), []tc{
				{`"2"`, nil, []string{"Field cannot be two."}},
				{`""`, nil, []string{"The selected Field is invalid."}},
			}},
	}
	for _, table := range tables {
		for _, c := range table.cases {
			t.Run(table.name+" "+c.value, func(t *testing.T) {
				src := cellRows()
				g := New("Cells").Source(src)
				table.column(g)
				env := testEnv
				env.Locale = table.locale
				body := `{"column":"v","value":` + c.value + `}`
				var req map[string]any
				if err := json.Unmarshal([]byte(body), &req); err != nil {
					t.Fatal(err)
				}
				contract.Assert(t, req, "CellUpdateRequest")
				code, out := patch(t, g, env, "1", body)
				if c.errs != nil {
					errs, _ := out["errors"].(map[string]any)
					want := make([]any, len(c.errs))
					for i, e := range c.errs {
						want[i] = e
					}
					if code != 422 || !reflect.DeepEqual(errs, map[string]any{"v": want}) {
						t.Errorf("got %d %v, want 422 %v", code, out, c.errs)
					}
					if len(src.updates) != 0 {
						t.Errorf("saved %v", src.updates)
					}
					return
				}
				if code != 200 {
					t.Fatalf("got %d %v", code, out)
				}
				if want := []update{{"1", source.Record{"v": c.saved}}}; !reflect.DeepEqual(src.updates, want) {
					t.Errorf("saved %#v, want %#v", src.updates[0].values["v"], c.saved)
				}
			})
		}
	}
}

func TestReadOnlyFallback(t *testing.T) {
	build := func() *Grid {
		g := New("Cells").Source(cellRows())
		g.Column("customer", "Customer").Editable(TextEditor(0))
		g.Column("status", "Status").Editable(SelectEditor(Option{Value: "open", Label: "Open"}, Option{Value: "paid", Label: "Paid"}))
		g.Column("kind", "Kind").Editable(RadioEditor(Option{Value: "a", Label: "A"}))
		g.Column("active", "Active").Switch("", "")
		g.Column("shown", "Shown").Switch("Visible", "Hidden")
		g.Column("labelled", "Labelled").Switch("", "").Label("info")
		g.Column("closure", "Closure").Switch("", "").Display(func(v any, _ source.Record) any { return fmt.Sprint(v) })
		g.Column("note", "Note").Editable(TextareaEditor()).EditPermission("annotate")
		return g
	}
	columns := func(page map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, c := range page["columns"].([]any) {
			c := c.(map[string]any)
			out[c["key"].(string)] = c
		}
		return out
	}

	// Allowed: every editor is sent, and no fallback display.
	page, _ := envelope(t, build(), "")
	cols := columns(page)
	wantEditors := map[string]any{
		"customer": map[string]any{"type": "text"},
		"status":   map[string]any{"type": "select", "options": []any{map[string]any{"value": "open", "label": "Open"}, map[string]any{"value": "paid", "label": "Paid"}}},
		"kind":     map[string]any{"type": "radio", "options": []any{map[string]any{"value": "a", "label": "A"}}},
		"active":   map[string]any{"type": "switch"},
		"shown":    map[string]any{"type": "switch", "onLabel": "Visible", "offLabel": "Hidden"},
		"labelled": map[string]any{"type": "switch"},
		"closure":  map[string]any{"type": "switch"},
		"note":     map[string]any{"type": "textarea"},
	}
	for key, want := range wantEditors {
		if !reflect.DeepEqual(cols[key]["editor"], want) {
			t.Errorf("%s editor %v", key, cols[key]["editor"])
		}
		if key != "labelled" && cols[key]["display"] != nil {
			t.Errorf("%s display %v", key, cols[key]["display"])
		}
	}

	// Read-only (no update): no editor; a label display where the column has none of its own.
	env := testEnv
	env.Locale = "zh_TW"
	env.Can = canOnly("view", "annotate")
	g := build()
	raw, _, err := g.Envelope(context.Background(), env, g.ParseState(nil))
	if err != nil {
		t.Fatal(err)
	}
	contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": raw}, "PageEnvelope")
	page = decode(t, raw)
	cols = columns(page)
	for key := range wantEditors {
		if _, ok := cols[key]["editor"]; ok != (key == "note") {
			t.Errorf("%s editor %v", key, cols[key]["editor"])
		}
	}
	wantDisplays := map[string]any{
		"customer": nil,
		"note":     nil,
		"closure":  nil,
		"labelled": map[string]any{"type": "label", "tone": "info"},
		"status": map[string]any{"type": "label", "options": map[string]any{
			"open": map[string]any{"label": "Open", "tone": "neutral"},
			"paid": map[string]any{"label": "Paid", "tone": "neutral"},
		}},
		"kind": map[string]any{"type": "label", "options": map[string]any{"a": map[string]any{"label": "A", "tone": "neutral"}}},
		"active": map[string]any{"type": "label", "options": map[string]any{
			"true":  map[string]any{"label": "開啟", "tone": "success"},
			"false": map[string]any{"label": "關閉", "tone": "neutral"},
		}},
		"shown": map[string]any{"type": "label", "options": map[string]any{
			"true":  map[string]any{"label": "Visible", "tone": "success"},
			"false": map[string]any{"label": "Hidden", "tone": "neutral"},
		}},
	}
	for key, want := range wantDisplays {
		if !reflect.DeepEqual(cols[key]["display"], want) {
			t.Errorf("%s display %v, want %v", key, cols[key]["display"], want)
		}
	}
	// The switch cell stays a JSON bool under the fallback; under a label() of its own it is 1/0.
	row := page["rows"].([]any)[1].(map[string]any)
	if row["active"] != true || row["shown"] != false || row["labelled"] != 0.0 || row["closure"] != "false" {
		t.Errorf("row %v", row)
	}
	// The fallback options stay a JSON object.
	b, _ := json.Marshal(raw["columns"])
	if !strings.Contains(string(b), `"options":{"false":`) {
		t.Errorf("options not an object: %s", b)
	}
}

func TestRawMetaWithDisplay(t *testing.T) {
	src := newFake(source.Record{
		"id": int64(1), "customer": "Ada", "status": "paid", "active": "1",
		"due":   time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC),
		"at":    "2026-02-28 14:30:15",
		"price": int64(1280),
	})
	g := New("Cells").Source(src)
	g.Column("customer", "Customer").Editable(TextEditor(0)).Display(func(v any, _ source.Record) any { return fmt.Sprint("Customer ", v) })
	g.Column("status", "Status").Editable(SelectEditor(Option{Value: "paid", Label: "Paid"}))
	g.Column("active", "Active").Switch("", "").Display(func(v any, _ source.Record) any {
		if v == true {
			return "on"
		}
		return "off"
	})
	g.Column("due", "Due").Editable(DateEditor(false)).Display(func(v any, _ source.Record) any { return fmt.Sprint("Due ", v) })
	g.Column("at", "At").Editable(DateEditor(true)).Display(func(v any, _ source.Record) any { return fmt.Sprint("At ", v) })
	g.Column("price", "Price").Editable(CurrencyEditor("NT$", 2)).Display(func(v any, _ source.Record) any { return fmt.Sprint("NT$", v) })
	g.Column("plain", "Plain").Display(func(any, source.Record) any { return "x" })
	page, _ := envelope(t, g, "")
	row := page["rows"].([]any)[0].(map[string]any)
	want := map[string]any{
		"id": 1.0, "customer": "Customer Ada", "status": "paid", "active": "on",
		"due": "Due 2026-02-28", "at": "At 2026-02-28T14:30", "price": "NT$1280.00", "plain": "x",
		"_meta": map[string]any{"raw": map[string]any{
			"customer": "Ada", "active": true, "due": "2026-02-28", "at": "2026-02-28T14:30", "price": "1280.00",
		}},
	}
	if !reflect.DeepEqual(row, want) {
		t.Errorf("row %v\nwant %v", row, want)
	}
}

func TestCellBodiesValidate(t *testing.T) {
	// Every editor's schema is a valid InlineEditor in the envelope.
	src := cellRows()
	g := cellGrid(src)
	g.Column("kind", "Kind").Editable(RadioEditor(Option{Value: "a", Label: "A", Disabled: true}))
	g.Column("note", "Note").Editable(TextareaEditor())
	g.Column("on", "On").Switch("Yes", "No")
	g.Column("at", "At").Editable(DateEditor(true))
	g.Column("step", "Step").Editable(NumberEditor(ptr(-1.5), nil, ptr(0.5)))
	page, _ := envelope(t, g, "")
	editors := map[string]any{}
	for _, c := range page["columns"].([]any) {
		c := c.(map[string]any)
		if e, ok := c["editor"]; ok {
			editors[c["key"].(string)] = e
		}
	}
	want := map[string]any{
		"customer": map[string]any{"type": "text", "maxLength": 5.0},
		"status": map[string]any{"type": "select", "options": []any{
			map[string]any{"value": "open", "label": "Open"}, map[string]any{"value": "paid", "label": "Paid"}, map[string]any{"value": "done", "label": "Done"},
		}},
		"amount": map[string]any{"type": "number", "min": 0.0, "max": 1000.0},
		"active": map[string]any{"type": "switch"},
		"due":    map[string]any{"type": "date", "withTime": false},
		"price":  map[string]any{"type": "currency", "symbol": "NT$", "decimals": 2.0},
		"kind":   map[string]any{"type": "radio", "options": []any{map[string]any{"value": "a", "label": "A", "disabled": true}}},
		"note":   map[string]any{"type": "textarea"},
		"on":     map[string]any{"type": "switch", "onLabel": "Yes", "offLabel": "No"},
		"at":     map[string]any{"type": "date", "withTime": true},
		"step":   map[string]any{"type": "number", "min": -1.5, "step": 0.5},
	}
	if !reflect.DeepEqual(editors, want) {
		t.Errorf("editors %v\nwant %v", editors, want)
	}
	if d := CurrencyEditor("", 0).schema(); d["symbol"] != "NT$" || d["decimals"] != 0 {
		t.Errorf("currency defaults %v", d)
	}

	// Each request and answer of a save is a CellUpdateRequest and a CellUpdateResponse; the
	// value may be null.
	for _, body := range []map[string]any{cellBody("customer", "Eve"), cellBody("active", true), cellBody("amount", 7), cellBody("due", "2026-03-01"), cellBody("price", "9.9"), cellBody("note", nil)} {
		contract.Assert(t, body, "CellUpdateRequest")
		if code, out := patch(t, g, testEnv, "2", body); code != 200 {
			t.Errorf("%v: %d %v", body, code, out)
		}
	}
	got := map[string]any{}
	for _, u := range src.updates {
		for k, v := range u.values {
			got[k] = v
		}
	}
	wantSaved := map[string]any{"customer": "Eve", "active": true, "amount": int64(7), "due": "2026-03-01", "price": "9.90", "note": nil}
	if !reflect.DeepEqual(got, wantSaved) {
		t.Errorf("saved %#v", got)
	}
	// The value key must be present, even null.
	code, out := patch(t, g, testEnv, "2", `{"column":"note"}`)
	if code != 422 || !reflect.DeepEqual(out["errors"], map[string]any{"value": []any{"The value field must be present."}}) {
		t.Errorf("no value: %d %v", code, out)
	}
}

func TestEditorPanicsOnPrimaryOrKey(t *testing.T) {
	panics := map[string]func(g *Grid){
		"editable primary":       func(g *Grid) { g.Column("name", "Name").Primary().Editable(TextEditor(0)) },
		"primary editable":       func(g *Grid) { g.Column("name", "Name").Editable(TextEditor(0)).Primary() },
		"switch primary":         func(g *Grid) { g.Column("name", "Name").Primary().Switch("", "") },
		"dotted key":             func(g *Grid) { g.Column("user.name", "User").Editable(TextEditor(0)) },
		"dotted switch":          func(g *Grid) { g.Column("user.active", "User").Switch("", "") },
		"id column":              func(g *Grid) { g.Column("id", "ID").Editable(NumberEditor(nil, nil, nil)) },
		"id switch":              func(g *Grid) { g.Column("id", "ID").Switch("", "") },
		"select without options": func(g *Grid) { g.Column("s", "S").Editable(SelectEditor()) },
		"radio without options":  func(g *Grid) { g.Column("s", "S").Editable(RadioEditor()) },
		"text length below 0":    func(g *Grid) { g.Column("s", "S").Editable(TextEditor(-1)) },
		"currency decimals":      func(g *Grid) { g.Column("s", "S").Editable(CurrencyEditor("$", -1)) },
		"bad ability":            func(g *Grid) { g.Column("s", "S").Editable(TextEditor(0)).EditPermission("orders.edit") },
		"key field of the source": func(g *Grid) {
			src := newFake(source.Record{"code": "a"})
			src.key = source.Key{Field: "code"}
			g.Source(src)
			g.Column("code", "Code").Editable(TextEditor(0))
			_, _, _ = g.Envelope(context.Background(), testEnv, State{})
		},
	}
	for name, declare := range panics {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			declare(New("Cells").Source(cellRows()))
		})
	}
	// A zero Editor is a text editor.
	g := New("Cells").Source(cellRows())
	g.Column("customer", "Customer").Editable(Editor{})
	page, _ := envelope(t, g, "")
	if e := page["columns"].([]any)[0].(map[string]any)["editor"]; !reflect.DeepEqual(e, map[string]any{"type": "text"}) {
		t.Errorf("zero editor %v", e)
	}
}

func TestEditorNullable(t *testing.T) {
	type tc struct {
		editor Editor
		rules  []Rule
		value  string // raw JSON
		saved  any
		errs   []string
	}
	cases := []tc{
		{NumberEditor(ptr(1), nil, nil), []Rule{Nullable}, `""`, nil, nil},
		{NumberEditor(ptr(1), nil, nil), []Rule{Nullable}, `null`, nil, nil},
		{NumberEditor(ptr(1), nil, nil), []Rule{Nullable}, `"abc"`, nil, []string{"The Field field must be a number."}},
		{NumberEditor(ptr(1), nil, nil), []Rule{Nullable}, `"0"`, nil, []string{"The Field field must be at least 1."}},
		{NumberEditor(ptr(1), nil, nil), []Rule{Nullable}, `"5"`, "5", nil},
		{SelectEditor(Option{Value: "a", Label: "A"}), []Rule{Nullable}, `"  "`, nil, nil},
		{DateEditor(false), []Rule{Nullable}, `""`, nil, nil},
		{TextEditor(3), []Rule{Nullable}, `"   "`, nil, nil},
		{TextEditor(3), []Rule{Nullable}, `"abcd"`, nil, []string{"The Field field must not be greater than 3 characters."}},
		// Required is implicit: it still refuses a blank value, and other rules are skipped.
		{CurrencyEditor("", 0), []Rule{Nullable, Required, func(string, string, any) string { return "host" }}, `""`, nil, []string{"The Field field is required."}},
		{CurrencyEditor("", 0), []Rule{func(string, string, any) string { return "host" }, Nullable}, `null`, nil, nil},
	}
	for i, c := range cases {
		src := cellRows()
		g := New("Cells").Source(src)
		g.Column("v", "Field").Editable(c.editor, c.rules...)
		code, out := patch(t, g, testEnv, "1", `{"column":"v","value":`+c.value+`}`)
		if c.errs != nil {
			want := make([]any, len(c.errs))
			for j, e := range c.errs {
				want[j] = e
			}
			if code != 422 || !reflect.DeepEqual(out["errors"], map[string]any{"v": want}) {
				t.Errorf("%d: got %d %v, want %v", i, code, out, c.errs)
			}
			continue
		}
		if code != 200 {
			t.Errorf("%d: got %d %v", i, code, out)
			continue
		}
		if want := []update{{"1", source.Record{"v": c.saved}}}; !reflect.DeepEqual(src.updates, want) {
			t.Errorf("%d: saved %#v, want %#v", i, src.updates, want)
		}
	}
}
