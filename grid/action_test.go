package grid

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// actionRows are orders 1 and 2 (open) and 3 (locked).
func actionRows() *fakeSource {
	return newFake(
		source.Record{"id": int64(1), "status": "open"},
		source.Record{"id": int64(2), "status": "open"},
		source.Record{"id": int64(3), "status": "locked"},
	)
}

// canOnly is an Env.Can allowing only the abilities listed.
func canOnly(abilities ...string) func(string) bool {
	return func(a string) bool { return slices.Contains(abilities, a) }
}

// post sends body (a string as is, anything else as JSON) to the action endpoint keyed key, checks
// the answer against ActionResponse (200) or ErrorResponse, and returns it decoded.
func post(t *testing.T, g *Grid, env Env, key string, body any) (int, map[string]any) {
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
	r := httptest.NewRequest("POST", "/admin/orders/_brume/actions/"+key, strings.NewReader(raw))
	g.ServeEndpoint(context.Background(), env, w, r, EndpointAction, key)
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type %q", ct)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %d %q: %v", w.Code, w.Body, err)
	}
	if w.Code == 200 {
		contract.Assert(t, out, "ActionResponse")
	} else {
		contract.Assert(t, out, "ErrorResponse")
	}
	return w.Code, out
}

func feedbackOf(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	fb, ok := body["feedback"].(map[string]any)
	if !ok {
		t.Fatalf("no feedback in %v", body)
	}
	return fb
}

func noop(context.Context, *ActionCall) (*Feedback, error) { return nil, nil }

func TestActionsEnvelopeOrderAndPermissions(t *testing.T) {
	build := func() *Grid {
		g := New("Orders").Source(actionRows())
		g.Column("status", "Status")
		g.RowAction("close", "Close").Icon("check").Shortcut("c").Exposed().Handle(noop)
		g.RowAction("lock", "Lock").Danger().Confirm("Lock this?", "", "").Handle(noop)
		g.BatchAction("close", "Close").Confirm("Close {count}?", "Customers are told.", "Close them").Handle(noop)
		g.Tool("sync", "Sync").Icon("refresh-cw").Handle(noop)
		g.Tool("refund", "Refund").Permission("refund").Handle(noop)
		return g.Deletable()
	}
	actions := func(env Env) map[string]any {
		t.Helper()
		page, _, err := build().Envelope(context.Background(), env, State{})
		if err != nil {
			t.Fatal(err)
		}
		contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": page}, "PageEnvelope")
		return decode(t, page)["actions"].(map[string]any)
	}
	rowDelete := map[string]any{"key": "delete", "label": "Delete", "icon": "trash-2", "tone": "danger",
		"confirm": map[string]any{"title": "Delete this row?", "description": "This cannot be undone.", "confirmLabel": "Delete"}}
	batchDelete := map[string]any{"key": "delete", "label": "Delete", "icon": "trash-2", "tone": "danger",
		"confirm": map[string]any{"title": "Delete the {count} selected rows?", "confirmLabel": "Delete {count}"}}
	want := map[string]any{
		"row": []any{
			map[string]any{"key": "close", "label": "Close", "icon": "check", "shortcut": "c", "exposed": true},
			map[string]any{"key": "lock", "label": "Lock", "tone": "danger", "confirm": map[string]any{"title": "Lock this?", "confirmLabel": "Lock"}},
			rowDelete,
		},
		"batch": []any{
			map[string]any{"key": "close", "label": "Close", "confirm": map[string]any{"title": "Close {count}?", "description": "Customers are told.", "confirmLabel": "Close them"}},
			batchDelete,
		},
		"tools": []any{
			map[string]any{"key": "sync", "label": "Sync", "icon": "refresh-cw"},
			map[string]any{"key": "refund", "label": "Refund"},
		},
	}
	if got := actions(testEnv); !reflect.DeepEqual(got, want) {
		t.Errorf("all allowed:\n got %v\nwant %v", got, want)
	}

	env := testEnv
	env.Can = canOnly("view", "delete", "refund")
	want = map[string]any{"row": []any{rowDelete}, "batch": []any{batchDelete}, "tools": []any{map[string]any{"key": "refund", "label": "Refund"}}}
	if got := actions(env); !reflect.DeepEqual(got, want) {
		t.Errorf("without update:\n got %v\nwant %v", got, want)
	}

	env.Can = canOnly("view", "update")
	got := actions(env)
	for _, target := range []string{"row", "batch", "tools"} {
		for _, a := range got[target].([]any) {
			if k := a.(map[string]any)["key"]; k == "delete" || k == "refund" {
				t.Errorf("without delete/refund: %s lists %v", target, k)
			}
		}
	}
	if n := len(got["row"].([]any)); n != 2 {
		t.Errorf("without delete: %d row actions", n)
	}

	// Declaring actions offers the action endpoint, even to a user who may run none of them.
	env.Can = canOnly("view")
	page, _, _ := build().Envelope(context.Background(), env, State{})
	if page["endpoints"].(map[string]any)["action"] != "/admin/orders/_brume/actions/{action}" {
		t.Errorf("endpoints %v", page["endpoints"])
	}

	// Without a page URL nothing could run them: no actions.
	page, _, _ = build().Envelope(context.Background(), Env{Locale: "en"}, State{})
	if want := map[string]any{"row": []any{}, "batch": []any{}, "tools": []any{}}; !reflect.DeepEqual(decode(t, page)["actions"], want) {
		t.Errorf("no endpoints: %v", page["actions"])
	}
}

func TestMetaActionsAllOrNothing(t *testing.T) {
	metaActions := func(g *Grid, env Env) []any {
		t.Helper()
		page, _, err := g.Envelope(context.Background(), env, State{})
		if err != nil {
			t.Fatal(err)
		}
		contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": page}, "PageEnvelope")
		var out []any
		for _, r := range rowsOf(decode(t, page)) {
			meta, _ := r["_meta"].(map[string]any)
			out = append(out, meta["actions"])
		}
		return out
	}
	open := func(r source.Record) bool { return r["status"] == "open" }

	// No row action has Visible: _meta.actions is left out (every action on every row).
	g := New("Orders").Source(actionRows()).Deletable()
	g.RowAction("close", "Close").Handle(noop)
	if got := metaActions(g, testEnv); !reflect.DeepEqual(got, []any{nil, nil, nil}) {
		t.Errorf("no Visible: %v", got)
	}

	// One has: every row lists every allowed, visible key, delete included.
	g = New("Orders").Source(actionRows()).Deletable()
	g.RowAction("close", "Close").Visible(open).Handle(noop)
	g.RowAction("note", "Note").Handle(noop)
	want := []any{[]any{"close", "note", "delete"}, []any{"close", "note", "delete"}, []any{"note", "delete"}}
	if got := metaActions(g, testEnv); !reflect.DeepEqual(got, want) {
		t.Errorf("with Visible: %v", got)
	}

	// An empty list is still sent: no action on that row.
	g = New("Orders").Source(actionRows())
	g.RowAction("close", "Close").Visible(open).Handle(noop)
	if got := metaActions(g, testEnv); !reflect.DeepEqual(got, []any{[]any{"close"}, []any{"close"}, []any{}}) {
		t.Errorf("empty list: %v", got)
	}

	// Only allowed actions count: the user may not run the one with Visible, so it is all.
	g = New("Orders").Source(actionRows()).Deletable()
	g.RowAction("close", "Close").Visible(open).Handle(noop)
	env := testEnv
	env.Can = canOnly("delete")
	if got := metaActions(g, env); !reflect.DeepEqual(got, []any{nil, nil, nil}) {
		t.Errorf("Visible action not allowed: %v", got)
	}
}

// checkGrid has row close (Permission "close", hidden on locked rows), batch close (update),
// a tool sync, and rows 1–3 of which 9 is outside the source's scope.
func checkGrid(called *[]*ActionCall) *Grid {
	src := actionRows()
	src.rows = append(src.rows, source.Record{"id": int64(9), "status": "open"})
	src.outScope = map[string]bool{"9": true}
	record := func(_ context.Context, c *ActionCall) (*Feedback, error) {
		*called = append(*called, c)
		return nil, nil
	}
	g := New("Orders").Source(src)
	g.RowAction("close", "Close").Permission("close").Visible(func(r source.Record) bool { return r["status"] != "locked" }).Handle(record)
	g.BatchAction("close", "Close").Handle(record)
	g.Tool("sync", "Sync").Handle(record)
	return g
}

func TestActionCheckOrder(t *testing.T) {
	forbidden := "You don't have permission to use this"
	all := canOnly("view", "update", "close")
	noClose := canOnly("view", "update")
	cases := []struct {
		name    string
		can     func(string) bool
		key     string
		body    any
		status  int
		message string
	}{
		{"1 unknown key, before the body", nil, "nope", "not json", 404, "This list does not offer that."},
		{"2 no action allowed, before the body", canOnly("view"), "close", "not json", 403, forbidden},
		{"3 body invalid", all, "close", map[string]any{"target": "all", "ids": []any{1}}, 422, "The selected target is invalid."},
		{"4 target has no such action", all, "sync", map[string]any{"target": "row", "ids": []any{1}}, 404, "This list does not offer that."},
		{"5 action not allowed for the target", noClose, "close", map[string]any{"target": "row", "ids": []any{1}}, 403, forbidden},
		{"5 same key allowed on another target", noClose, "close", map[string]any{"target": "batch", "ids": []any{1}}, 200, ""},
		{"6 an id outside the scope", all, "close", map[string]any{"target": "batch", "ids": []any{1, 9}}, 404, "Some of these rows could not be found. They may have been deleted, or are not in this list."},
		{"6 an id that does not exist", all, "close", map[string]any{"target": "row", "ids": []any{"42"}}, 404, "Some of these rows could not be found. They may have been deleted, or are not in this list."},
		{"7 a row Visible refuses", all, "close", map[string]any{"target": "row", "ids": []any{3}}, 403, "This action is not available for that row."},
		{"7 Visible is the row action's only", all, "close", map[string]any{"target": "batch", "ids": []any{3}}, 200, ""},
		{"runs", all, "close", map[string]any{"target": "row", "ids": []any{"01"}}, 200, ""},
		{"a tool", all, "sync", map[string]any{"target": "tool", "ids": []any{}, "input": map[string]any{"ignored": true}}, 200, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var called []*ActionCall
			env := testEnv
			env.Can = c.can
			status, body := post(t, checkGrid(&called), env, c.key, c.body)
			if status != c.status {
				t.Fatalf("status %d, want %d: %v", status, c.status, body)
			}
			if c.status != 200 {
				if body["message"] != c.message {
					t.Errorf("message %q, want %q", body["message"], c.message)
				}
				if len(called) > 0 {
					t.Errorf("the handler ran")
				}
			} else if len(called) != 1 {
				t.Errorf("handler ran %d times", len(called))
			}
		})
	}
}

func TestActionIdMatrix(t *testing.T) {
	invalid := "That id is not valid: it must be the id of a row in this list."
	cases := []struct {
		name    string
		body    string
		errors  map[string]any
		message string
	}{
		{"target all", `{"target":"all","ids":[1]}`, map[string]any{"target": []any{"The selected target is invalid."}}, ""},
		{"no target", `{"ids":[1]}`, map[string]any{"target": []any{"The target field is required."}}, ""},
		{"blank target", `{"target":" ","ids":[1]}`, map[string]any{"target": []any{"The target field is required."}}, ""},
		{"target not a string", `{"target":5,"ids":[1]}`, map[string]any{"target": []any{"The target field must be a string.", "The selected target is invalid."}}, "The target field must be a string. (and 1 more error)"},
		{"no ids", `{"target":"tool"}`, map[string]any{"ids": []any{"The ids field must be present."}}, ""},
		{"ids null", `{"target":"tool","ids":null}`, map[string]any{"ids": []any{"The ids field must be an array.", "The ids field must be a list."}}, "The ids field must be an array. (and 1 more error)"},
		{"ids not a list", `{"target":"batch","ids":{"x":1}}`, map[string]any{"ids": []any{"The ids field must be a list."}}, ""},
		{"an id that is a list", `{"target":"batch","ids":[[1]]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"a boolean id", `{"target":"batch","ids":[true]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"a null id", `{"target":"batch","ids":[null]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"a float id", `{"target":"batch","ids":[1.5]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"a whole float id", `{"target":"batch","ids":[1.0]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"digits then letters", `{"target":"batch","ids":["1abc"]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"an empty string", `{"target":"batch","ids":[""]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"a space", `{"target":"batch","ids":[" "]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"a negative id", `{"target":"batch","ids":[-1]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"a signed string", `{"target":"batch","ids":["+1"]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"a decimal string", `{"target":"batch","ids":["1.0"]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"beyond int64 as a string", `{"target":"batch","ids":["99999999999999999999"]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"beyond int64 as a number", `{"target":"batch","ids":[99999999999999999999]}`, map[string]any{"ids.0": []any{invalid}}, ""},
		{"second id bad", `{"target":"batch","ids":[1,"x",2,"y"]}`, map[string]any{"ids.1": []any{invalid}, "ids.3": []any{invalid}}, invalid + " (and 1 more error)"},
		{"a row with two ids", `{"target":"row","ids":[1,2]}`, map[string]any{"ids": []any{"The ids field must contain 1 items."}}, ""},
		{"a row with no id", `{"target":"row","ids":[]}`, map[string]any{"ids": []any{"The ids field must contain 1 items."}}, ""},
		{"a batch with no id", `{"target":"batch","ids":[]}`, map[string]any{"ids": []any{"The ids field must have at least 1 items."}}, ""},
		{"a tool with ids", `{"target":"tool","ids":[1]}`, map[string]any{"ids": []any{"The ids field must not have more than 0 items."}}, ""},
		{"not JSON", `{"target":`, map[string]any{"target": []any{"The target field is required."}, "ids": []any{"The ids field must be present."}}, "The target field is required. (and 1 more error)"},
		{"not an object", `[1]`, map[string]any{"target": []any{"The target field is required."}, "ids": []any{"The ids field must be present."}}, "The target field is required. (and 1 more error)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var called []*ActionCall
			g := checkGrid(&called)
			status, body := post(t, g, testEnv, "close", c.body)
			if status != 422 {
				t.Fatalf("status %d: %v", status, body)
			}
			if !reflect.DeepEqual(body["errors"], c.errors) {
				t.Errorf("errors %v, want %v", body["errors"], c.errors)
			}
			want := c.message
			if want == "" {
				for _, msgs := range c.errors {
					want = msgs.([]any)[0].(string)
				}
			}
			if body["message"] != want {
				t.Errorf("message %q, want %q", body["message"], want)
			}
			if len(called) > 0 || len(g.src.(*fakeSource).queries) > 0 {
				t.Errorf("an invalid body reached the source or the handler")
			}
		})
	}

	// Ids are normalized, then de-duplicated in their first order.
	var called []*ActionCall
	status, _ := post(t, checkGrid(&called), testEnv, "close", `{"target":"batch","ids":["02",1,"1",2,"001"]}`)
	if status != 200 || !reflect.DeepEqual(called[0].Keys, []string{"2", "1"}) {
		t.Errorf("normalized: %d %v", status, called)
	}
}

func TestActionIdOutsideScopeIs404(t *testing.T) {
	var called []*ActionCall
	g := checkGrid(&called)
	src := g.src.(*fakeSource)
	src.outScope["2"] = true // the source returns fewer rows than asked
	status, body := post(t, g, testEnv, "close", map[string]any{"target": "batch", "ids": []any{1, 2}})
	if status != 404 || body["message"] != "Some of these rows could not be found. They may have been deleted, or are not in this list." || len(called) > 0 {
		t.Errorf("%d %v %d", status, body, len(called))
	}
	// The lookup is the base query: only the keys, no count, no search, filters, sort or paging.
	if q := src.last(); !reflect.DeepEqual(q, source.Query{Keys: []string{"1", "2"}, NoCount: true}) {
		t.Errorf("lookup %#v", q)
	}

	// A string key must match exactly, whatever the source's collation returns.
	str := newFake(source.Record{"code": "abc"})
	str.key = source.Key{Field: "code"}
	str.foldKeys = true
	g = New("Codes").Source(str)
	g.RowAction("close", "Close").Handle(noop)
	if status, _ := post(t, g, testEnv, "close", map[string]any{"target": "row", "ids": []any{"ABC"}}); status != 404 {
		t.Errorf("case-folded match: %d", status)
	}
	if status, _ := post(t, g, testEnv, "close", map[string]any{"target": "row", "ids": []any{"abc"}}); status != 200 {
		t.Errorf("exact match: %d", status)
	}
}

func TestBatchCap(t *testing.T) {
	src := newFake()
	for i := 1; i <= 51; i++ {
		src.rows = append(src.rows, source.Record{"id": int64(i)})
	}
	g := New("Orders").Source(src).PerPage(20, 10, 50)
	g.BatchAction("close", "Close").Handle(noop)
	ids := make([]any, 51)
	for i := range ids {
		ids[i] = i + 1
	}
	status, body := post(t, g, testEnv, "close", map[string]any{"target": "batch", "ids": ids})
	if status != 422 || !reflect.DeepEqual(body["errors"], map[string]any{"ids": []any{"You can act on at most 50 rows at once."}}) {
		t.Errorf("51 ids: %d %v", status, body)
	}
	if status, body := post(t, g, testEnv, "close", map[string]any{"target": "batch", "ids": ids[:50]}); status != 200 {
		t.Errorf("50 ids: %d %v", status, body)
	}
	// The cap counts the ids sent, before duplicates collapse (Laravel's max rule).
	dup := make([]any, 51)
	for i := range dup {
		dup[i] = 1
	}
	if status, _ := post(t, g, testEnv, "close", map[string]any{"target": "batch", "ids": dup}); status != 422 {
		t.Errorf("51 duplicate ids: %d", status)
	}
}

// A huge batch is refused in linear time: one request cannot burn the CPU de-duplicating ids.
func TestBatchCapHugeBodyIsFast(t *testing.T) {
	g := New("Orders").Source(actionRows())
	g.BatchAction("close", "Close").Handle(noop)
	var b strings.Builder
	b.WriteString(`{"target":"batch","ids":[`)
	for i := range 50_000 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(i + 1))
	}
	b.WriteString(`]}`)
	start := time.Now()
	status, body := post(t, g, testEnv, "close", b.String())
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("50k ids took %v", took)
	}
	if status != 422 || !reflect.DeepEqual(body["errors"], map[string]any{"ids": []any{"You can act on at most 100 rows at once."}}) {
		t.Errorf("%d %v", status, body["errors"])
	}
}

func TestNilFeedbackDefault(t *testing.T) {
	var got *ActionCall
	g := New("Orders").Source(actionRows())
	g.RowAction("close", "Close").Handle(func(_ context.Context, c *ActionCall) (*Feedback, error) {
		got = c
		return nil, nil
	})
	env := testEnv
	env.User = testUser{"7"}
	status, body := post(t, g, env, "close", map[string]any{"target": "row", "ids": []any{"2"}})
	want := map[string]any{"feedback": map[string]any{"toast": map[string]any{"type": "success", "message": "Done: “Close”"}, "refresh": true}}
	if status != 200 || !reflect.DeepEqual(body, want) {
		t.Errorf("%d %v", status, body)
	}
	if got == nil || got.Target != "row" || !reflect.DeepEqual(got.Keys, []string{"2"}) ||
		!reflect.DeepEqual(got.Rows, []source.Record{{"id": int64(2), "status": "open"}}) || got.User != env.User {
		t.Errorf("call %#v", got)
	}

	// A tool runs with no keys and no rows, and never queries the source.
	src := actionRows()
	g = New("Orders").Source(src)
	g.Tool("sync", "Sync").Handle(func(_ context.Context, c *ActionCall) (*Feedback, error) {
		got = c
		return Toast("info", "Synced"), nil
	})
	status, body = post(t, g, testEnv, "sync", map[string]any{"target": "tool", "ids": []any{}})
	if status != 200 || !reflect.DeepEqual(body, map[string]any{"feedback": map[string]any{"toast": map[string]any{"type": "info", "message": "Synced"}}}) {
		t.Errorf("tool: %d %v", status, body)
	}
	if got.Target != "tool" || len(got.Keys) != 0 || len(got.Rows) != 0 || len(src.queries) != 0 {
		t.Errorf("tool call %#v, %d queries", got, len(src.queries))
	}

	// A handler error is logged and answered 500.
	var logs bytes.Buffer
	env = testEnv
	env.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	g = New("Orders").Source(actionRows())
	g.RowAction("close", "Close").Handle(func(context.Context, *ActionCall) (*Feedback, error) {
		return nil, errors.New("boom")
	})
	status, body = post(t, g, env, "close", map[string]any{"target": "row", "ids": []any{1}})
	if status != 500 || body["message"] != "Something went wrong" || !strings.Contains(logs.String(), "boom") {
		t.Errorf("handler error: %d %v %q", status, body, logs.String())
	}
}

type testUser struct{ id string }

func (u testUser) ID() string        { return u.id }
func (u testUser) Name() string      { return "Ann" }
func (u testUser) Login() string     { return "ann" }
func (u testUser) AvatarURL() string { return "" }

func TestUnsafeRedirectDropped(t *testing.T) {
	feedback := func(f *Feedback) map[string]any {
		t.Helper()
		g := New("Orders").Source(actionRows())
		g.RowAction("go", "Go").Handle(func(context.Context, *ActionCall) (*Feedback, error) { return f, nil })
		status, body := post(t, g, testEnv, "go", map[string]any{"target": "row", "ids": []any{1}})
		if status != 200 {
			t.Fatalf("%d %v", status, body)
		}
		return feedbackOf(t, body)
	}
	got := feedback(Toast("info", "x").Redirect("javascript:alert(1)").Download(" data:text/html,x", "a.html"))
	if !reflect.DeepEqual(got, map[string]any{"toast": map[string]any{"type": "info", "message": "x"}}) {
		t.Errorf("unsafe: %v", got)
	}
	got = feedback(Toast("warning", "y").Refresh().Redirect("/admin/invoices").Download("https://cdn.example.com/a.pdf", "a.pdf"))
	want := map[string]any{"toast": map[string]any{"type": "warning", "message": "y"}, "refresh": true,
		"redirect": "/admin/invoices", "download": map[string]any{"url": "https://cdn.example.com/a.pdf", "filename": "a.pdf"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("safe: %v", got)
	}
	got = feedback(Toast("error", "z").Download("mailto:a@example.com", "").Redirect("tel:123"))
	want = map[string]any{"toast": map[string]any{"type": "error", "message": "z"}, "redirect": "tel:123", "download": map[string]any{"url": "mailto:a@example.com"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("no filename: %v", got)
	}
	// Feedback is an object even with nothing in it.
	raw, _ := json.Marshal(Toast("info", "x").Redirect("javascript:x"))
	if string(raw) != `{"toast":{"type":"info","message":"x"}}` {
		t.Errorf("json %s", raw)
	}
	defer func() {
		if recover() == nil {
			t.Errorf("Toast(pink) did not panic")
		}
	}()
	Toast("pink", "x")
}

func TestDeleteFeedbackNoneSomeAll(t *testing.T) {
	cases := []struct {
		target  string
		ids     []any
		deleted int
		toast   map[string]any
	}{
		{"row", []any{1}, 0, map[string]any{"type": "warning", "message": "Nothing was deleted."}},
		{"batch", []any{1, 2, 3}, 2, map[string]any{"type": "warning", "message": "Deleted 2 of 3 rows; the others were kept."}},
		{"row", []any{1}, 1, map[string]any{"type": "success", "message": "Deleted 1 row"}},
		{"batch", []any{3, 1, 2}, 3, map[string]any{"type": "success", "message": "Deleted 3 rows"}},
	}
	for _, c := range cases {
		src := actionRows()
		src.deleteN = c.deleted
		g := New("Orders").Source(src).Deletable()
		status, body := post(t, g, testEnv, "delete", map[string]any{"target": c.target, "ids": c.ids})
		want := map[string]any{"toast": c.toast, "refresh": true}
		if status != 200 || !reflect.DeepEqual(feedbackOf(t, body), want) {
			t.Errorf("%v deleting %d: %d %v", c.ids, c.deleted, status, body)
		}
		var keys []string
		for _, id := range c.ids {
			keys = append(keys, fmt.Sprint(id))
		}
		if len(src.deleted) != 1 || !reflect.DeepEqual(src.deleted[0], keys) {
			t.Errorf("Delete got %v, want %v", src.deleted, keys)
		}
	}
	// zh_TW reads the one form; the delete needs the delete ability, not update.
	src := actionRows()
	g := New("Orders").Source(src).Deletable()
	env := Env{Locale: "zh_TW", BaseURL: "/admin/orders", Can: canOnly("delete")}
	if status, body := post(t, g, env, "delete", map[string]any{"target": "batch", "ids": []any{1, 2}}); status != 200 ||
		feedbackOf(t, body)["toast"].(map[string]any)["message"] != "已刪除 2 筆" {
		t.Errorf("zh_TW: %d %v", status, body)
	}
	env.Can = canOnly("update")
	if status, _ := post(t, New("Orders").Source(src).Deletable(), env, "delete", map[string]any{"target": "row", "ids": []any{1}}); status != 403 {
		t.Errorf("delete without the delete ability: %d", status)
	}
}

func TestDeleteRefusal(t *testing.T) {
	src := actionRows()
	var hooked []source.Record
	g := New("Orders").Source(src).Deletable(func(_ context.Context, rows []source.Record) error {
		hooked = rows
		return fmt.Errorf("wrapped: %w", &Refusal{Message: "Shipped orders cannot be deleted."})
	})
	status, body := post(t, g, testEnv, "delete", map[string]any{"target": "row", "ids": []any{2}})
	want := map[string]any{"feedback": map[string]any{"toast": map[string]any{"type": "error", "message": "Shipped orders cannot be deleted."}, "refresh": true}}
	if status != 200 || !reflect.DeepEqual(body, want) {
		t.Errorf("%d %v", status, body)
	}
	if len(src.deleted) != 0 || !reflect.DeepEqual(hooked, []source.Record{{"id": int64(2), "status": "open"}}) {
		t.Errorf("deleted %v, hook rows %v", src.deleted, hooked)
	}
	if (&Refusal{Message: "no"}).Error() != "no" {
		t.Error("Refusal.Error")
	}

	// Any other hook error is a logged 500, and nothing is deleted either.
	g = New("Orders").Source(src).Deletable(func(context.Context, []source.Record) error { return errors.New("db down") })
	env := testEnv
	env.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	if status, _ := post(t, g, env, "delete", map[string]any{"target": "row", "ids": []any{2}}); status != 500 || len(src.deleted) != 0 {
		t.Errorf("hook error: %d %v", status, src.deleted)
	}
}

func TestActionBodiesValidate(t *testing.T) {
	// The requests the tests send are ActionRequests; the answers are checked in post.
	for _, req := range []string{
		`{"target":"row","ids":[1]}`,
		`{"target":"batch","ids":["01",2]}`,
		`{"target":"tool","ids":[],"input":{"note":"x"}}`,
	} {
		var v any
		if err := json.Unmarshal([]byte(req), &v); err != nil {
			t.Fatal(err)
		}
		contract.Assert(t, v, "ActionRequest")
	}
	g := checkGrid(&[]*ActionCall{})
	for _, c := range []struct {
		key  string
		body string
	}{
		{"close", `{"target":"row","ids":[1]}`},
		{"close", `{"target":"batch","ids":["01",2]}`},
		{"sync", `{"target":"tool","ids":[],"input":{"note":"x"}}`},
		{"close", `{"target":"row","ids":[3]}`},
		{"close", `{"target":"row","ids":[]}`},
		{"nope", `{}`},
	} {
		post(t, g, testEnv, c.key, c.body)
	}
}

func TestActionDeclarationPanics(t *testing.T) {
	cases := map[string]func(){
		"empty key":          func() { New("x").RowAction("", "X") },
		"duplicate row key":  func() { g := New("x"); g.RowAction("a", "A"); g.RowAction("a", "B") },
		"delete key taken":   func() { g := New("x"); g.RowAction("delete", "D"); g.Deletable() },
		"delete then key":    func() { g := New("x").Deletable(); g.BatchAction("delete", "D") },
		"Visible on a batch": func() { New("x").BatchAction("a", "A").Visible(func(source.Record) bool { return true }) },
		"Visible on a tool":  func() { New("x").Tool("a", "A").Visible(func(source.Record) bool { return true }) },
		"long shortcut":      func() { New("x").RowAction("a", "A").Shortcut("ab") },
		"bad permission":     func() { New("x").RowAction("a", "A").Permission("orders.refund") },
		"two delete hooks":   func() { New("x").Deletable(nil, nil) },
		"nil handler":        func() { New("x").RowAction("a", "A").Handle(nil) },
		"no handler at serve": func() {
			g := New("x").Source(actionRows())
			g.RowAction("a", "A")
			g.Envelope(context.Background(), testEnv, State{})
		},
	}
	for name, fn := range cases {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			fn()
		}()
	}
	// These are fine.
	g := New("x")
	g.RowAction("a", "A").Shortcut("Enter").Permission("refund").Handle(noop)
	g.BatchAction("a", "A").Shortcut("é").Handle(noop)
	g.Tool("delete", "Not the built-in").Handle(noop)
	g.Deletable()
}

// ActionCall.Rows come in the order of ActionCall.Keys, whatever order the Source answered in.
func TestActionRowsFollowKeys(t *testing.T) {
	var got *ActionCall
	g := New("Orders").Source(actionRows())
	g.BatchAction("close", "Close").Handle(func(_ context.Context, c *ActionCall) (*Feedback, error) { got = c; return nil, nil })
	if status, body := post(t, g, testEnv, "close", map[string]any{"target": "batch", "ids": []any{3, 1, 2, 3}}); status != 200 {
		t.Fatalf("%d %v", status, body)
	}
	if !reflect.DeepEqual(got.Keys, []string{"3", "1", "2"}) {
		t.Fatalf("keys %v", got.Keys)
	}
	for i, row := range got.Rows {
		if k := fmt.Sprint(row["id"]); k != got.Keys[i] {
			t.Errorf("row %d is %s, key %s", i, k, got.Keys[i])
		}
	}
}

// Over the batch cap only the too_many error is answered: no per-id error for the ids sent.
func TestBatchCapNoPerIdErrors(t *testing.T) {
	g := New("Orders").Source(actionRows()).PerPage(10, 10)
	g.BatchAction("close", "Close").Handle(noop)
	ids := []any{"x", -1}
	for i := range 10 {
		ids = append(ids, i+1)
	}
	status, body := post(t, g, testEnv, "close", map[string]any{"target": "batch", "ids": ids})
	if status != 422 || !reflect.DeepEqual(body["errors"], map[string]any{"ids": []any{"You can act on at most 10 rows at once."}}) {
		t.Errorf("%d %v", status, body["errors"])
	}
}

// A body over the server's limit (http.MaxBytesReader) answers 413, not a 422 for an empty body.
func TestBodyTooLargeIs413(t *testing.T) {
	g := New("Orders").Source(actionRows())
	g.BatchAction("close", "Close").Handle(noop)
	g.Column("status", "Status").Editable(TextEditor(0))
	big := `{"target":"batch","ids":[1],"input":"` + strings.Repeat("a", 2048) + `"}`
	for _, c := range []struct {
		method string
		ep     Endpoint
		param  string
		body   string
	}{
		{"POST", EndpointAction, "close", big},
		{"PATCH", EndpointCell, "1", `{"column":"status","value":"` + strings.Repeat("a", 2048) + `"}`},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(c.method, "/admin/orders/_brume/x", strings.NewReader(c.body))
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		g.ServeEndpoint(context.Background(), testEnv, w, r, c.ep, c.param)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: decode %d %q", c.ep, w.Code, w.Body)
		}
		contract.Assert(t, out, "ErrorResponse")
		if w.Code != 413 || out["message"] != "Request Entity Too Large" {
			t.Errorf("%s: %d %v", c.ep, w.Code, out)
		}
	}
}

// A protocol-relative URL (//host, or with backslashes, which browsers read as slashes) leaves
// the site, so it is dropped like javascript:.
func TestSafeHrefRefusesProtocolRelative(t *testing.T) {
	for _, h := range []string{"//evil.example/x", " //evil.example", "\\\\evil.example", "/\\evil.example", "\\/evil.example", "\t/\n/evil.example"} {
		if safeHref(h) {
			t.Errorf("%q is safe", h)
		}
	}
	for _, h := range []string{"/admin/x", "x/y", "?page=2", "#top", "https://example.com", "mailto:a@b", "tel:1", "./a//b"} {
		if !safeHref(h) {
			t.Errorf("%q is unsafe", h)
		}
	}
	if fb := Toast("info", "x").Redirect("//evil.example").Download("\\\\evil.example/a", ""); mustJSON(t, fb) != `{"toast":{"type":"info","message":"x"}}` {
		t.Errorf("feedback kept %s", mustJSON(t, fb))
	}
}

// A second Deletable call would silently drop the first one's hook, so it panics.
func TestDeletableTwicePanics(t *testing.T) {
	defer func() {
		if r := recover(); r != "brume: Deletable already declared" {
			t.Errorf("panic %v", r)
		}
	}()
	New("x").Deletable(func(context.Context, []source.Record) error { return nil }).Deletable()
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
