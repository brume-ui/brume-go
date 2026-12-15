package grid

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

func quickFields(f *form.Form) {
	f.Text("customer", "客戶").Required().MaxLength(50)
	f.Currency("amount", "金額").Required().Min(0)
}

// quickSaver is a QuickCreateUsing func that records it ran and answers 200 {"saved": true}.
func quickSaver(ran *int) func(w http.ResponseWriter, r *http.Request, fields func(*form.Form)) {
	return func(w http.ResponseWriter, r *http.Request, fields func(*form.Form)) {
		*ran++
		f := form.New("訂單")
		fields(f)
		if len(f.PlainFields(form.Env{})) != 2 {
			http.Error(w, "fields", 500)
			return
		}
		writeJSON(w, map[string]any{"saved": true})
	}
}

func TestQuickCreateEnvelope(t *testing.T) {
	quick := func(g *Grid, env Env) any {
		t.Helper()
		pg, _, err := g.Envelope(context.Background(), env, State{})
		if err != nil {
			t.Fatal(err)
		}
		contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": pg}, "PageEnvelope")
		return decode(t, pg)["quickCreate"]
	}
	var ran int
	declared := func() *Grid {
		return New("Orders").Source(actionRows()).QuickCreate(quickFields).QuickCreateUsing(quickSaver(&ran))
	}
	f := form.New("")
	quickFields(f)
	want := map[string]any{
		"label":     "快速新增",
		"fields":    decode(t, map[string]any{"f": f.PlainFields(form.Env{Locale: "zh_TW"})})["f"],
		"submitUrl": "/admin/orders/_brume/quick-create",
	}
	if got := quick(declared(), zhEnv); !reflect.DeepEqual(got, want) {
		t.Errorf("quickCreate\n got %v\nwant %v", got, want)
	}

	env := zhEnv
	env.Can = canOnly("view", "update")
	if got := quick(declared(), env); got != nil {
		t.Errorf("without create: %v", got)
	}
	if got := quick(New("Orders").Source(actionRows()).QuickCreate(quickFields), zhEnv); got != nil {
		t.Errorf("without a save: %v", got)
	}
	if got := quick(New("Orders").Source(actionRows()).QuickCreate(func(*form.Form) {}).QuickCreateUsing(quickSaver(&ran)), zhEnv); got != nil {
		t.Errorf("without fields: %v", got)
	}
	noPage := zhEnv
	noPage.BaseURL = ""
	if got := quick(declared(), noPage); got != nil {
		t.Errorf("without a page URL: %v", got)
	}
	if ran != 0 {
		t.Errorf("the save ran %d times while rendering", ran)
	}
}

func TestQuickCreateEndpoint(t *testing.T) {
	serve := func(g *Grid, env Env) (int, map[string]any) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/admin/orders/_brume/quick-create", strings.NewReader(`{"values":{}}`))
		g.ServeEndpoint(context.Background(), env, w, r, EndpointQuickCreate, "")
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %d %q: %v", w.Code, w.Body, err)
		}
		if w.Code != 200 {
			contract.Assert(t, out, "ErrorResponse")
		}
		return w.Code, out
	}
	var ran int
	declared := func() *Grid {
		return New("Orders").Source(actionRows()).QuickCreate(quickFields).QuickCreateUsing(quickSaver(&ran))
	}
	noCreate := zhEnv
	noCreate.Can = canOnly("view", "update")

	// The create ability is checked first, whatever the grid declares (the route's ability).
	for name, g := range map[string]*Grid{"declared": declared(), "undeclared": New("Orders").Source(actionRows())} {
		if status, body := serve(g, noCreate); status != 403 || body["message"] != "你沒有權限使用這個功能" {
			t.Errorf("%s without create: %d %v", name, status, body)
		}
	}
	for name, g := range map[string]*Grid{
		"undeclared":   New("Orders").Source(actionRows()),
		"without save": New("Orders").Source(actionRows()).QuickCreate(quickFields),
		"no fields":    New("Orders").Source(actionRows()).QuickCreate(func(*form.Form) {}).QuickCreateUsing(quickSaver(&ran)),
	} {
		if status, body := serve(g, zhEnv); status != 404 || body["message"] != "這個列表沒有提供這項功能。" {
			t.Errorf("%s: %d %v", name, status, body)
		}
	}
	if ran != 0 {
		t.Fatalf("the save ran %d times", ran)
	}
	if status, body := serve(declared(), zhEnv); status != 200 || body["saved"] != true || ran != 1 {
		t.Errorf("save: %d %v, ran %d", status, body, ran)
	}
}

// noChildren is a ChildStore that holds nothing.
type noChildren struct{}

func (noChildren) Children(context.Context, string, string) ([]source.Child, error) { return nil, nil }
func (noChildren) Save(context.Context, string, source.ChildDiff) error             { return nil }

func TestQuickCreateDeclarationPanics(t *testing.T) {
	for name, fn := range map[string]func(){
		"upload field": func() { New("x").QuickCreate(func(f *form.Form) { f.Image("cover", "") }) },
		"nil func":     func() { New("x").QuickCreate(nil) },
		"relation repeater in an action form": func() {
			New("x").RowAction("a", "A").Form(func(f *form.Form) {
				f.Repeater("l", "L", func(r *form.Form) { r.Text("sku", "S") }).HasMany(noChildren{})
			}, "", "")
		},
		"relation repeater": func() {
			New("x").QuickCreate(func(f *form.Form) {
				f.Repeater("l", "L", func(r *form.Form) { r.Text("sku", "S") }).HasMany(noChildren{})
			})
		},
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
