package grid

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// cancelForm is the 取消訂單 action form: a required reason and an optional fee.
func cancelForm(f *form.Form) {
	f.Textarea("reason", "取消原因").Required().MaxLength(200)
	f.Decimal("fee", "手續費")
}

// cancelGrid has a row action "cancel" with cancelForm (hidden on locked rows) and rows 1–3, of
// which 9 is outside the source's scope. The handler's calls are appended to called.
func cancelGrid(called *[]*ActionCall) *Grid {
	src := actionRows()
	src.rows = append(src.rows, source.Record{"id": int64(9), "status": "open"})
	src.outScope = map[string]bool{"9": true}
	g := New("Orders").Source(src)
	g.Column("status", "Status")
	g.RowAction("cancel", "取消訂單").
		Form(cancelForm, "取消訂單", "確認取消").
		Visible(func(r source.Record) bool { return r["status"] != "locked" }).
		Handle(func(_ context.Context, c *ActionCall) (*Feedback, error) {
			*called = append(*called, c)
			return nil, nil
		})
	return g
}

var zhEnv = Env{Locale: "zh_TW", BaseURL: "/admin/orders"}

func TestActionFormEnvelope(t *testing.T) {
	var called []*ActionCall
	pg, _, err := cancelGrid(&called).Envelope(context.Background(), zhEnv, State{})
	if err != nil {
		t.Fatal(err)
	}
	contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": pg}, "PageEnvelope")
	row := decode(t, pg)["actions"].(map[string]any)["row"].([]any)
	want := map[string]any{
		"key": "cancel", "label": "取消訂單",
		"form": map[string]any{
			"fields": []any{
				map[string]any{"rules": []any{
					map[string]any{"rule": "required", "message": "取消原因 為必填。"},
					map[string]any{"rule": "maxLength", "value": float64(200), "message": "取消原因 不得超過 200 個字元。"},
				}, "type": "textarea", "name": "reason", "label": "取消原因", "required": true, "maxLength": float64(200)},
				decode(t, map[string]any{"f": func() []map[string]any {
					f := form.New("")
					f.Decimal("fee", "手續費")
					return f.PlainFields(form.Env{Locale: "zh_TW"})
				}()})["f"].([]any)[0],
			},
			"title":       "取消訂單",
			"submitLabel": "確認取消",
		},
	}
	if len(row) != 1 || !reflect.DeepEqual(row[0], want) {
		t.Errorf("row actions\n got %v\nwant %v", row, want)
	}

	// B§4.2 key order: key, label, form, icon, tone, confirm...; within form fields, title,
	// submitLabel. Title and submitLabel "" are left out.
	g := New("Orders").Source(actionRows())
	g.Tool("note", "備註").Form(cancelForm, "", "").Icon("pencil").Danger().Handle(noop)
	g.RowAction("ship", "出貨").Form(cancelForm, "出貨資訊", "確認").Icon("truck").Handle(noop)
	pg, _, err = g.Envelope(context.Background(), zhEnv, State{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(pg["actions"])
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, seq := range [][]string{
		{`"key":"ship"`, `"label":"出貨"`, `"form":{"fields":`, `"title":"出貨資訊"`, `"submitLabel":"確認"`, `"icon":"truck"`},
		{`"key":"note"`, `"label":"備註"`, `"form":{"fields":`, `"icon":"pencil"`, `"tone":"danger"`},
	} {
		// Each part is looked for after the previous one, from the action's key on.
		at := 0
		for _, part := range seq {
			i := strings.Index(s[at:], part)
			if i < 0 {
				t.Errorf("%s out of order in %s", part, s)
				break
			}
			at += i + len(part)
		}
	}
	tools := decode(t, pg)["actions"].(map[string]any)["tools"].([]any)
	if f := tools[0].(map[string]any)["form"].(map[string]any); f["title"] != nil || f["submitLabel"] != nil {
		t.Errorf("empty title/submitLabel sent: %v", f)
	}
}

func TestActionFormDeclarationPanics(t *testing.T) {
	for name, fn := range map[string]func(){
		"upload field":    func() { New("x").RowAction("a", "A").Form(func(f *form.Form) { f.Image("cover", "") }, "", "") },
		"layout node":     func() { New("x").Tool("a", "A").Form(func(f *form.Form) { f.Divider("") }, "", "") },
		"nil fields func": func() { New("x").Tool("a", "A").Form(nil, "", "") },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			fn()
		})
	}
}

func TestActionInputOrder(t *testing.T) {
	forbidden := "你沒有權限使用這個功能"
	notFound := "找不到要操作的資料，可能已經刪除，或不在這個列表裡。"
	cases := []struct {
		name   string
		can    func(string) bool
		key    string
		body   any
		status int
		errors map[string]any // the 422's errors; nil checks message only
		msg    string
	}{
		{"unknown key", nil, "nope", map[string]any{"target": "row", "ids": []any{1}}, 404, nil, "這個列表沒有提供這項功能。"},
		{"not allowed", canOnly("view"), "cancel", map[string]any{"target": "row", "ids": []any{1}}, 403, nil, forbidden},
		{"row outside the scope, before the input", nil, "cancel", map[string]any{"target": "row", "ids": []any{9}}, 404, nil, notFound},
		{"Visible refuses, before the input", nil, "cancel", map[string]any{"target": "row", "ids": []any{3}}, 403, nil, "這筆資料不能執行這項操作。"},
		{"input missing", nil, "cancel", map[string]any{"target": "row", "ids": []any{1}}, 422,
			map[string]any{"input": []any{"Input must be an object."}}, "Input must be an object."},
		{"input a list", nil, "cancel", map[string]any{"target": "row", "ids": []any{1}, "input": []any{"x"}}, 422,
			map[string]any{"input": []any{"Input must be an object."}}, "Input must be an object."},
		{"input a string", nil, "cancel", map[string]any{"target": "row", "ids": []any{1}, "input": "x"}, 422,
			map[string]any{"input": []any{"Input must be an object."}}, "Input must be an object."},
		{"input null", nil, "cancel", map[string]any{"target": "row", "ids": []any{1}, "input": nil}, 422,
			map[string]any{"input": []any{"Input must be an object."}}, "Input must be an object."},
		{"empty input validates", nil, "cancel", map[string]any{"target": "row", "ids": []any{1}, "input": map[string]any{}}, 422,
			map[string]any{"reason": []any{"取消原因 為必填。"}}, "取消原因 為必填。"},
		{"runs", nil, "cancel", map[string]any{"target": "row", "ids": []any{1}, "input": map[string]any{"reason": "客戶要求"}}, 200, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var called []*ActionCall
			env := zhEnv
			env.Can = c.can
			status, body := post(t, cancelGrid(&called), env, c.key, c.body)
			if status != c.status {
				t.Fatalf("status %d, want %d: %v", status, c.status, body)
			}
			if c.status == 200 {
				if len(called) != 1 {
					t.Errorf("handler ran %d times", len(called))
				}
				return
			}
			if len(called) > 0 {
				t.Error("the handler ran")
			}
			if c.msg != "" && body["message"] != c.msg {
				t.Errorf("message %q, want %q", body["message"], c.msg)
			}
			if c.errors != nil && !reflect.DeepEqual(body["errors"], c.errors) {
				t.Errorf("errors %v, want %v", body["errors"], c.errors)
			}
		})
	}
}

func TestActionInputErrorsUnprefixed(t *testing.T) {
	var called []*ActionCall
	g := cancelGrid(&called)
	status, body := post(t, g, zhEnv, "cancel", map[string]any{"target": "row", "ids": []any{1},
		"input": map[string]any{"reason": strings.Repeat("x", 201), "fee": 1.5}})
	if status != 422 {
		t.Fatalf("%d %v", status, body)
	}
	errs := body["errors"].(map[string]any)
	if _, ok := errs["reason"]; !ok {
		t.Errorf("no errors.reason: %v", errs)
	}
	if _, ok := errs["fee"]; !ok {
		t.Errorf("no errors.fee: %v", errs)
	}
	for k := range errs {
		if strings.HasPrefix(k, "input.") {
			t.Errorf("prefixed key %q", k)
		}
	}

	// The handler gets the validated input: trimmed (G3-R5), undeclared keys dropped, a decimal
	// as submitted (not rounded or canonicalized).
	called = nil
	status, body = post(t, cancelGrid(&called), zhEnv, "cancel", map[string]any{"target": "row", "ids": []any{2},
		"input": map[string]any{"reason": "  客戶要求取消 ", "fee": "1.50", "status": "hacked"}})
	if status != 200 || len(called) != 1 {
		t.Fatalf("%d %v", status, body)
	}
	if want := map[string]any{"reason": "客戶要求取消", "fee": "1.50"}; !reflect.DeepEqual(called[0].Input, want) {
		t.Errorf("input %#v, want %#v", called[0].Input, want)
	}

	// G4a types reach the handler canonical, as their columns would store them
	// (Field::canonicalInput, Action::validateInput).
	var shift []*ActionCall
	g = New("Orders").Source(actionRows())
	g.RowAction("shift", "排班").Form(func(f *form.Form) {
		f.Time("at", "時間")
		f.Color("tint", "顏色")
		f.Ip("ip", "IP")
		f.Month("month", "月份")
		f.Range("band", "區間", "lo", "hi").Decimals(2)
	}, "排班", "確認").Handle(func(_ context.Context, c *ActionCall) (*Feedback, error) {
		shift = append(shift, c)
		return nil, nil
	})
	status, body = post(t, g, zhEnv, "shift", map[string]any{"target": "row", "ids": []any{1},
		"input": map[string]any{"at": "22:00", "tint": "#ABC", "ip": " ", "month": "3", "band": map[string]any{"start": "1.5", "end": "2"}}})
	if status != 200 || len(shift) != 1 {
		t.Fatalf("%d %v", status, body)
	}
	if want := map[string]any{"at": "22:00:00", "tint": "#aabbcc", "ip": nil, "month": int64(3),
		"band": map[string]any{"start": "1.50", "end": "2.00"}}; !reflect.DeepEqual(shift[0].Input, want) {
		t.Errorf("input %#v, want %#v", shift[0].Input, want)
	}

	// An action without a form ignores input entirely, and its handler gets none.
	var got *ActionCall
	g = New("Orders").Source(actionRows())
	g.RowAction("close", "Close").Handle(func(_ context.Context, c *ActionCall) (*Feedback, error) { got = c; return nil, nil })
	if status, body := post(t, g, zhEnv, "close", map[string]any{"target": "row", "ids": []any{1}, "input": "junk"}); status != 200 {
		t.Fatalf("no form: %d %v", status, body)
	}
	if len(got.Input) != 0 {
		t.Errorf("no-form input %v", got.Input)
	}
}

// txSource is a fakeSource with InTx, logging begin, commit and rollback.
type txSource struct {
	*fakeSource
	log []string
}

type txKey struct{}

func (s *txSource) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if ctx.Value(txKey{}) != nil {
		return fn(ctx)
	}
	s.log = append(s.log, "begin")
	if err := fn(context.WithValue(ctx, txKey{}, true)); err != nil {
		s.log = append(s.log, "rollback")
		return err
	}
	s.log = append(s.log, "commit")
	return nil
}

func TestActionHandlerRunsInTx(t *testing.T) {
	var logs bytes.Buffer
	env := zhEnv
	env.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	for _, c := range []struct {
		name   string
		result func() (*Feedback, error)
		status int
		body   map[string]any
		log    []string
	}{
		{"feedback commits", func() (*Feedback, error) { return Toast("info", "已取消"), nil }, 200,
			map[string]any{"feedback": map[string]any{"toast": map[string]any{"type": "info", "message": "已取消"}}}, []string{"begin", "in tx", "commit"}},
		{"nil feedback commits", func() (*Feedback, error) { return nil, nil }, 200,
			map[string]any{"feedback": map[string]any{"toast": map[string]any{"type": "success", "message": "已完成「取消訂單」"}, "refresh": true}}, []string{"begin", "in tx", "commit"}},
		{"validation error rolls back, 422 with its keys", func() (*Feedback, error) {
			return nil, page.Invalid("note", "庫存不足").Add("note", "再試一次")
		}, 422, map[string]any{"message": "庫存不足 (and 1 more error)", "errors": map[string]any{"note": []any{"庫存不足", "再試一次"}}},
			[]string{"begin", "in tx", "rollback"}},
		{"its status is kept", func() (*Feedback, error) {
			v := page.Invalid("note", "衝突")
			v.Status = 409
			return nil, v
		}, 409, map[string]any{"message": "衝突", "errors": map[string]any{"note": []any{"衝突"}}}, []string{"begin", "in tx", "rollback"}},
		{"a wrapped validation error too", func() (*Feedback, error) {
			return nil, errors.Join(errors.New("ctx"), page.Invalid("reason", "太短"))
		}, 422, map[string]any{"message": "太短", "errors": map[string]any{"reason": []any{"太短"}}}, []string{"begin", "in tx", "rollback"}},
		{"other error rolls back, 500", func() (*Feedback, error) { return nil, errors.New("boom") }, 500,
			map[string]any{"message": "系統發生錯誤"}, []string{"begin", "in tx", "rollback"}},
		{"Rollback rolls back and answers its feedback", func() (*Feedback, error) {
			return nil, &Rollback{Feedback: Toast("error", "不能取消")}
		}, 200, map[string]any{"feedback": map[string]any{"toast": map[string]any{"type": "error", "message": "不能取消"}}}, []string{"begin", "in tx", "rollback"}},
		{"Rollback without feedback answers that the action was not done", func() (*Feedback, error) {
			return nil, &Rollback{}
		}, 200, map[string]any{"feedback": map[string]any{"toast": map[string]any{"type": "error", "message": "「取消訂單」沒有完成"}, "refresh": true}}, []string{"begin", "in tx", "rollback"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := &txSource{fakeSource: actionRows()}
			g := New("Orders").Source(src)
			g.RowAction("cancel", "取消訂單").Form(cancelForm, "", "").Handle(func(ctx context.Context, _ *ActionCall) (*Feedback, error) {
				if ctx.Value(txKey{}) != nil {
					src.log = append(src.log, "in tx")
				}
				return c.result()
			})
			status, body := post(t, g, env, "cancel", map[string]any{"target": "row", "ids": []any{1}, "input": map[string]any{"reason": "x"}})
			if status != c.status || !reflect.DeepEqual(body, c.body) {
				t.Errorf("%d %v, want %d %v", status, body, c.status, c.body)
			}
			if !reflect.DeepEqual(src.log, c.log) {
				t.Errorf("log %v, want %v", src.log, c.log)
			}
		})
	}

	// Input is validated before the transaction opens: a 422 there begins nothing.
	src := &txSource{fakeSource: actionRows()}
	g := New("Orders").Source(src)
	g.RowAction("cancel", "取消訂單").Form(cancelForm, "", "").Handle(noop)
	if status, _ := post(t, g, env, "cancel", map[string]any{"target": "row", "ids": []any{1}, "input": map[string]any{}}); status != 422 || len(src.log) != 0 {
		t.Errorf("input 422: %d, log %v", status, src.log)
	}

	// The built-in delete runs in the transaction too.
	src = &txSource{fakeSource: actionRows()}
	g = New("Orders").Source(src).Deletable()
	if status, _ := post(t, g, env, "delete", map[string]any{"target": "row", "ids": []any{1}}); status != 200 || !reflect.DeepEqual(src.log, []string{"begin", "commit"}) {
		t.Errorf("delete: %d, log %v", status, src.log)
	}
}

// A field's Default is sent as its defaultValue: the page opens the action dialog with it and
// posts it when the user leaves it alone.
func TestActionFormDefault(t *testing.T) {
	g := New("Orders").Source(actionRows())
	g.RowAction("x", "X").Form(func(f *form.Form) { f.Text("mode", "M").Default("off") }, "", "").Handle(noop)
	pg, _, err := g.Envelope(context.Background(), zhEnv, State{})
	if err != nil {
		t.Fatal(err)
	}
	contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": pg}, "PageEnvelope")
	row := decode(t, pg)["actions"].(map[string]any)["row"].([]any)
	fields := row[0].(map[string]any)["form"].(map[string]any)["fields"].([]any)
	if got := fields[0].(map[string]any)["defaultValue"]; got != "off" {
		t.Errorf("defaultValue %#v, want \"off\"", got)
	}
}
