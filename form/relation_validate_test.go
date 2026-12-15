package form

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// parentStore is a ChildStore whose children depend on the parent asked for, as a real table's
// do. It records every Children call's parent and context.
type parentStore struct {
	byParent map[string][]source.Child
	identity []string
	parents  []string
	ctxs     []context.Context
}

func (s *parentStore) Children(ctx context.Context, parent, _ string) ([]source.Child, error) {
	s.parents = append(s.parents, parent)
	s.ctxs = append(s.ctxs, ctx)
	var out []source.Child
	for _, c := range s.byParent[parent] {
		out = append(out, source.Child{ID: c.ID, Values: maps.Clone(c.Values)})
	}
	return out, nil
}

func (s *parentStore) Save(context.Context, string, source.ChildDiff) error {
	return errors.New("parentStore: Save is not used here")
}

func (s *parentStore) IdentityColumns() []string { return s.identity }

// orderLines are the order lines of orders 5 and 6.
func orderLines() *parentStore {
	return &parentStore{identity: []string{"id", "order_id"}, byParent: map[string][]source.Child{
		"5": {{ID: "7", Values: source.Record{"id": int64(7), "order_id": int64(5), "sku": "A", "qty": int64(1)}}},
		"6": {{ID: "9", Values: source.Record{"id": int64(9), "order_id": int64(6), "sku": "Z", "qty": int64(4)}}},
	}}
}

// bundleComponents are the pivot rows of bundle 12: 3 (quantity 2) first, then 2 (quantity 1).
func bundleComponents() *parentStore {
	return &parentStore{identity: []string{"bundle_id", "component_id"}, byParent: map[string][]source.Child{
		"12": {
			{ID: "3", Values: source.Record{"bundle_id": int64(12), "component_id": int64(3), "quantity": int64(2), "position": int64(0)}},
			{ID: "2", Values: source.Record{"bundle_id": int64(12), "component_id": int64(2), "quantity": int64(1), "position": int64(1)}},
		},
	}}
}

// planJSON is the form's relation plan as JSON, for comparing: each container's field, whether
// it was touched, its removed ids and its rows; "null" without a plan.
func planJSON(t *testing.T, f *Form) string {
	t.Helper()
	p := f.relationPlan()
	if p == nil {
		return "null"
	}
	type row struct {
		ID       string         `json:"id"`
		Exists   bool           `json:"exists"`
		Position int            `json:"position"`
		Values   map[string]any `json:"values"`
	}
	type container struct {
		Field   string   `json:"field"`
		Touched bool     `json:"touched"`
		Removed []string `json:"removed"`
		Rows    []row    `json:"rows"`
	}
	var out []container
	for _, c := range p.containers {
		cj := container{Field: c.fld.path(), Touched: c.touched, Removed: c.removed}
		for _, r := range c.rows {
			cj.Rows = append(cj.Rows, row{r.id, r.exists, r.position, r.values})
		}
		out = append(out, cj)
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Review Focus 1: a foreign or stale id never names another parent's row. A new selection outside
// the option source is "Invalid relation graph." at the field (RelationPlanner::owner, ruling T7-a).
func TestRelationForeignIDs(t *testing.T) {
	order := source.Record{"id": int64(5)}
	env := Env{Locale: zh, RecordKey: "5"}
	graph := []string{"Invalid relation graph."}

	t.Run("repeater rows", func(t *testing.T) {
		for name, tc := range map[string]struct {
			raw  string
			want map[string][]string
		}{
			"another parent's child": {`{"lines":[{"_brume":{"key":"record:9","id":"9"},"sku":"X"}]}`, map[string][]string{"lines.0": graph}},
			"a deleted child":        {`{"lines":[{"_brume":{"key":"record:8","id":"8"},"sku":"X"}]}`, map[string][]string{"lines.0": graph}},
			"padded id":              {`{"lines":[{"_brume":{"key":"record:7","id":"007"},"sku":"X"}]}`, map[string][]string{"lines.0": graph}},
			"integer id":             {`{"lines":[{"_brume":{"key":"record:7","id":7},"sku":"X"}]}`, map[string][]string{"lines.0": graph}},
			"empty id":               {`{"lines":[{"_brume":{"key":"record:7","id":""},"sku":"X"}]}`, map[string][]string{"lines.0": graph}},
			"foreign second row":     {`{"lines":[{"_brume":{"key":"n"},"sku":"N"},{"_brume":{"key":"x","id":"9"},"sku":"X"}]}`, map[string][]string{"lines.1": graph}},
			"id twice":               {`{"lines":[{"_brume":{"key":"a","id":"7"},"sku":"A"},{"_brume":{"key":"b","id":"7"},"sku":"B"}]}`, map[string][]string{"lines.1": graph}},
			"key twice":              {`{"lines":[{"_brume":{"key":"a"},"sku":"A"},{"_brume":{"key":"a"},"sku":"B"}]}`, map[string][]string{"lines.1": graph}},
			"unknown identity key":   {`{"lines":[{"_brume":{"key":"a","parent":"6"},"sku":"A"}]}`, map[string][]string{"lines.0": graph}},
			"no identity":            {`{"lines":[{"sku":"A"}]}`, map[string][]string{"lines.0": graph}},
			"not a list":             {`{"lines":{"_brume":{"key":"a"}}}`, map[string][]string{"lines": {"明細 必須是清單。", "明細 必須是陣列。"}}},
			// Laravel keeps the request's {} an object, which the array check refuses (ruling T7-a).
			"an empty object": {`{"lines":{}}`, map[string][]string{"lines": {"明細 必須是陣列。"}}},
		} {
			t.Run(name, func(t *testing.T) {
				store := orderLines()
				f, _ := linesForm(store, false)
				f.ForRecord(order)
				_, verr := validateSave(t, f, env, tc.raw)
				wantErrors(t, verr, tc.want)
				if got := planJSON(t, f); got != "null" {
					t.Errorf("a refused save left a plan: %s", got)
				}
				if !reflect.DeepEqual(store.parents, []string{"5"}) {
					t.Errorf("children read for %v, want this parent's only", store.parents)
				}
			})
		}
	})

	t.Run("an id on create", func(t *testing.T) {
		store := orderLines()
		f, _ := linesForm(store, false)
		_, verr := validateSave(t, f, Env{Locale: zh}, `{"lines":[{"_brume":{"key":"record:7","id":"7"},"sku":"X"}]}`)
		wantErrors(t, verr, map[string][]string{"lines.0": graph})
		if store.parents != nil {
			t.Errorf("a new record's children were read: %v", store.parents)
		}
	})

	t.Run("this parent's child", func(t *testing.T) {
		f, _ := linesForm(orderLines(), false)
		f.ForRecord(order)
		clean, verr := validateSave(t, f, env, `{"lines":[{"_brume":{"key":"record:7","id":"7"},"sku":"A2"},{"_brume":{"key":"n1"},"sku":"B"}]}`)
		wantErrors(t, verr, nil)
		rows := clean["lines"].([]any)
		for _, r := range rows {
			contract.Assert(t, r.(map[string]any)["_brume"], "RowIdentity")
		}
		if !reflect.DeepEqual(rows[0].(map[string]any)["_brume"], map[string]any{"key": "record:7", "id": "7"}) {
			t.Errorf("clean identity %v", rows[0])
		}
		want := `[{"field":"lines","touched":true,"removed":null,"rows":[{"id":"7","exists":true,"position":0,"values":{"sku":"A2"}},{"id":"","exists":false,"position":1,"values":{"sku":"B"}}]}]`
		if got := planJSON(t, f); got != want {
			t.Errorf("plan\n got %s\nwant %s", got, want)
		}
	})

	t.Run("a selection outside the option source", func(t *testing.T) {
		for name, build := range map[string]func(f *Form){
			"pivot": func(f *Form) {
				f.Switch("is_bundle", "組合商品")
				f.RelationPicker("components", "組合內容", products()).Pivot(bundleComponents()).
					Extra(func(e *Form) { e.Number("quantity", "數量") })
			},
			"direct": func(f *Form) {
				f.RelationPicker("components", "組合內容", products()).Direct(bundleComponents())
			},
			"json": func(f *Form) {
				f.RelationPicker("components", "組合內容", products())
			},
		} {
			t.Run(name, func(t *testing.T) {
				// 12 is the bundle itself: the source leaves it out, as a product cannot pick itself.
				f := New("商品").ForRecord(source.Record{"id": int64(12)})
				build(f)
				_, verr := validateSave(t, f, Env{Locale: zh, RecordKey: "12"}, `{"components":[{"id":"2"},{"id":"12"}]}`)
				wantErrors(t, verr, map[string][]string{"components": graph})
				if got := planJSON(t, f); got != "null" {
					t.Errorf("a refused save left a plan: %s", got)
				}
			})
		}
		t.Run("belongsTo", func(t *testing.T) {
			f := New("商品").ForRecord(source.Record{"id": int64(12), "owner_id": int64(3)})
			f.RelationPicker("owner", "Owner", products()).Multiple(false).BelongsTo("owner_id")
			_, verr := validateSave(t, f, Env{Locale: zh, RecordKey: "12"}, `{"owner":{"id":"12"}}`)
			wantErrors(t, verr, map[string][]string{"owner": graph})
		})
	})

	// A selection the record already holds that has since left the source is checked after the
	// rules, as RelationPlanner::eligible: "Selection is not currently eligible." (ruling T7-a).
	t.Run("a kept selection outside the option source", func(t *testing.T) {
		notEligible := []string{"Selection is not currently eligible."}
		f := New("商品").ForRecord(source.Record{"id": int64(12), "owner_id": int64(9), "picks": `[{"id":"9"}]`})
		f.RelationPicker("owner", "Owner", products()).Multiple(false).BelongsTo("owner_id")
		_, verr := validateSave(t, f, Env{Locale: zh, RecordKey: "12"}, `{"owner":{"id":"9"}}`)
		wantErrors(t, verr, map[string][]string{"owner": notEligible})
		if got := planJSON(t, f); got != "null" {
			t.Errorf("a refused save left a plan: %s", got)
		}

		f = New("商品").ForRecord(source.Record{"id": int64(12), "picks": `[{"id":"9"}]`})
		f.RelationPicker("picks", "Picks", products())
		_, verr = validateSave(t, f, Env{Locale: zh, RecordKey: "12"}, `{"picks":[{"id":"2"},{"id":"9"}]}`)
		wantErrors(t, verr, map[string][]string{"picks": notEligible})
		if got := planJSON(t, f); got != "null" {
			t.Errorf("a refused save left a plan: %s", got)
		}
	})
}

// Review Focus 2: absent, empty, inactive and read-only containers.
func TestRelationContainerPresence(t *testing.T) {
	bundle := source.Record{"id": int64(12), "is_bundle": true}
	env := Env{Locale: zh, RecordKey: "12"}
	untouched := `[{"field":"components","touched":false,"removed":null,"rows":null}]`

	bundled := func(s source.ChildStore) *Form { return bundleForm(s) }
	for name, tc := range map[string]struct {
		build func(store source.ChildStore) *Form
		raw   string
		want  string
	}{
		"absent keeps every child": {bundled, `{"is_bundle":true}`, untouched},
		"[] removes every child": {bundled, `{"is_bundle":true,"components":[]}`,
			`[{"field":"components","touched":true,"removed":["3","2"],"rows":null}]`},
		"null removes every child": {bundled, `{"is_bundle":true,"components":null}`,
			`[{"field":"components","touched":true,"removed":["3","2"],"rows":null}]`},
		// Go-only: parity by analysis (Laravel's ConvertEmptyStringsToNull makes "" null).
		"empty string removes every child": {bundled, `{"is_bundle":true,"components":""}`,
			`[{"field":"components","touched":true,"removed":["3","2"],"rows":null}]`},
		"inactive keeps them": {bundled, `{"is_bundle":false,"components":[{"id":"4","quantity":1}]}`, untouched},
		"read-only keeps them": {func(s source.ChildStore) *Form {
			f := New("商品")
			f.RelationPicker("components", "組合內容", products()).Pivot(s).OrderColumn("position").ReadOnly().
				Extra(func(e *Form) { e.Number("quantity", "數量").Min(1).Required() })
			return f
		}, `{"components":[{"id":"4","quantity":1}]}`, untouched},
		"kept, changed and new": {bundled, `{"is_bundle":true,"components":[{"id":"2","quantity":5},{"id":"4","quantity":1}]}`,
			`[{"field":"components","touched":true,"removed":["3"],"rows":[{"id":"2","exists":true,"position":0,"values":{"quantity":5}},{"id":"4","exists":false,"position":1,"values":{"quantity":1}}]}]`},
	} {
		t.Run(name, func(t *testing.T) {
			f := tc.build(bundleComponents()).ForRecord(bundle)
			clean, verr := validateSave(t, f, env, tc.raw)
			wantErrors(t, verr, nil)
			if got := planJSON(t, f); got != tc.want {
				t.Errorf("plan\n got %s\nwant %s", got, tc.want)
			}
			v, present := clean["components"]
			if tc.want == untouched && present {
				t.Errorf("an untouched container is in the clean values: %v", v)
			}
			if present {
				contract.Assert(t, v, "RelationValue")
			}
		})
	}

	t.Run("relation repeater", func(t *testing.T) {
		for raw, want := range map[string]string{
			`{}`:           `[{"field":"lines","touched":false,"removed":null,"rows":null}]`,
			`{"lines":[]}`: `[{"field":"lines","touched":true,"removed":["7"],"rows":null}]`,
			`{"lines":[{"_brume":{"key":"n"},"sku":"N"}]}`: `[{"field":"lines","touched":true,"removed":["7"],"rows":[{"id":"","exists":false,"position":0,"values":{"sku":"N"}}]}]`,
		} {
			f, _ := linesForm(orderLines(), false)
			f.ForRecord(source.Record{"id": int64(5)})
			_, verr := validateSave(t, f, Env{Locale: zh, RecordKey: "5"}, raw)
			wantErrors(t, verr, nil)
			if got := planJSON(t, f); got != want {
				t.Errorf("%s: plan\n got %s\nwant %s", raw, got, want)
			}
		}
		f := New("訂單").ForRecord(source.Record{"id": int64(5)})
		f.Repeater("lines", "明細", func(r *Form) { r.Text("sku", "貨號").Required() }).HasMany(orderLines()).ReadOnly()
		_, verr := validateSave(t, f, Env{Locale: zh, RecordKey: "5"}, `{"lines":[]}`)
		wantErrors(t, verr, nil)
		if got := planJSON(t, f); got != `[{"field":"lines","touched":false,"removed":null,"rows":null}]` {
			t.Errorf("read-only: %s", got)
		}
	})
}

// A value of the wrong shape is the validator's array failure at the field (ruling T7-a, as
// Conditions::canonical); a well-shaped value whose identities are bad is the planner's refusal.
func TestPickerSelectionShapes(t *testing.T) {
	graph := []string{"Invalid relation graph."}
	picksArray, ownerArray := []string{"Picks 必須是陣列。"}, []string{"Owner 必須是陣列。"}
	build := func() *Form {
		f := New("x")
		f.RelationPicker("picks", "Picks", products())
		f.RelationPicker("owner", "Owner", products()).Multiple(false)
		return f
	}
	for raw, want := range map[string]map[string][]string{
		`{"picks":[{"id":7}]}`:               {"picks": picksArray},
		`{"picks":[{"id":"007"}]}`:           {"picks": graph},
		`{"picks":[{"id":""}]}`:              {"picks": picksArray},
		`{"picks":[{"quantity":1}]}`:         {"picks": picksArray},
		`{"picks":[{"id":"2"},{"id":"2"}]}`:  {"picks.1": graph},
		`{"picks":[{"id":"2"},{"id":"02"}]}`: {"picks": graph},
		`{"picks":{"id":"2"}}`:               {"picks": picksArray},
		`{"picks":"2"}`:                      {"picks": picksArray},
		`{"picks":["2"]}`:                    {"picks": picksArray},
		`{"picks":[[]]}`:                     {"picks": picksArray},
		`{"owner":[{"id":"2"}]}`:             {"owner": ownerArray},
		`{"owner":"2"}`:                      {"owner": ownerArray},
		`{"owner":{"id":2}}`:                 {"owner": ownerArray},
		// A new selection outside the source is refused while the planner evaluates (owner()).
		`{"owner":{"id":"9"}}`:                           {"owner": graph},
		`{"picks":[{"id":"9"},{"id":"x"}]}`:              {"picks": graph},
		`{"picks":[{"id":"2"},{"id":"3"}],"owner":null}`: nil,
	} {
		t.Run(raw, func(t *testing.T) {
			f := build()
			clean, verr := validateSave(t, f, productEnv(), raw)
			wantErrors(t, verr, want)
			if want != nil {
				return
			}
			if !reflect.DeepEqual(clean, map[string]any{"picks": []any{map[string]any{"id": "2"}, map[string]any{"id": "3"}}, "owner": nil}) {
				t.Errorf("clean %#v", clean)
			}
			contract.Assert(t, clean["picks"], "RelationValue")
			contract.Assert(t, clean["owner"], "RelationValue")
		})
	}

	t.Run("belongsTo", func(t *testing.T) {
		for raw, want := range map[string]any{`{"owner":{"id":"3"}}`: "3", `{"owner":null}`: nil} {
			f := New("x").ForRecord(source.Record{"id": int64(12), "owner_id": int64(2)})
			f.RelationPicker("owner", "Owner", products()).Multiple(false).BelongsTo("owner_id")
			clean, verr := validateSave(t, f, Env{Locale: zh, RecordKey: "12"}, raw)
			wantErrors(t, verr, nil)
			contract.Assert(t, clean["owner"], "RelationValue")
			c := f.relationPlan().containers[0]
			if !c.touched || c.belongsToValue() != want {
				t.Errorf("%s: touched %v value %#v", raw, c.touched, c.belongsToValue())
			}
		}
	})
}

func TestPickerExtrasErrors(t *testing.T) {
	f := bundleForm(bundleComponents()).ForRecord(source.Record{"id": int64(12), "is_bundle": true})
	_, verr := validateSave(t, f, Env{Locale: zh, RecordKey: "12"}, `{"is_bundle":true,"components":[{"id":"2","quantity":1},{"id":"3"}]}`)
	wantErrors(t, verr, map[string][]string{"components.1.quantity": {"數量 為必填。"}})

	_, verr = validateSave(t, f, Env{Locale: zh, RecordKey: "12"}, `{"is_bundle":true,"components":[{"id":"2","quantity":0}]}`)
	wantErrors(t, verr, map[string][]string{"components.0.quantity": {"數量 至少 1。"}})

	t.Run("single", func(t *testing.T) {
		f := New("x")
		f.RelationPicker("pick", "Pick", products()).Multiple(false).Extra(func(e *Form) { e.Text("note", "備註").Required() })
		_, verr := validateSave(t, f, productEnv(), `{"pick":{"id":"2"}}`)
		wantErrors(t, verr, map[string][]string{"pick.note": {"備註 為必填。"}})
	})

	t.Run("a read-only extra keeps its stored value", func(t *testing.T) {
		f := New("x").ForRecord(source.Record{"id": int64(1), "picks": `[{"id":"2","note":"old","other":1}]`})
		f.RelationPicker("picks", "Picks", products()).Extra(func(e *Form) {
			e.Text("note", "備註").ReadOnly()
			e.Number("qty", "數量")
		})
		clean, verr := validateSave(t, f, Env{Locale: zh, RecordKey: "1"}, `{"picks":[{"id":"2","note":"new","qty":3},{"id":"3","note":"x"}]}`)
		wantErrors(t, verr, nil)
		b, _ := json.Marshal(clean["picks"])
		if string(b) != `[{"id":"2","note":"old","qty":3},{"id":"3"}]` {
			t.Errorf("picks %s", b)
		}
		contract.Assert(t, clean["picks"], "RelationValue")
	})

	t.Run("a json picker in embeds", func(t *testing.T) {
		f := New("x").ForRecord(source.Record{"id": int64(1), "meta": `{"color":"red","picks":[{"id":"3","note":"old"}]}`})
		f.Embeds("meta", "Meta", func(e *Form) {
			e.Text("color", "Color")
			e.RelationPicker("picks", "Picks", products()).Extra(func(x *Form) { x.Text("note", "備註").Required() })
		})
		_, verr := validateSave(t, f, Env{Locale: zh, RecordKey: "1"}, `{"meta":{"picks":[{"id":"3"}]}}`)
		wantErrors(t, verr, map[string][]string{"meta.picks.0.note": {"備註 為必填。"}})
		_, verr = validateSave(t, f, Env{Locale: zh, RecordKey: "1"}, `{"meta":{"picks":[{"id":"12","note":"x"}]}}`)
		wantErrors(t, verr, map[string][]string{"meta.picks": {"Invalid relation graph."}})
		clean, verr := validateSave(t, f, Env{Locale: zh, RecordKey: "1"}, `{"meta":{"color":"blue","picks":[{"id":"4","note":"n"},{"id":"3","note":"o"}]}}`)
		wantErrors(t, verr, nil)
		meta := clean["meta"].(map[string]any)
		want := []any{map[string]any{"id": "4", "note": "n"}, map[string]any{"id": "3", "note": "o"}}
		if !reflect.DeepEqual(meta["picks"], want) || meta["color"] != "blue" {
			t.Errorf("meta %#v", meta)
		}
		contract.Assert(t, meta["picks"], "RelationValue")
	})
}

type rerunKey struct{}

// Go runs ValidateSave twice, before and after the Saving hook: the second run reads the children
// again with its own context and judges what the hook left, and its plan replaces the first.
func TestRelationPlanRerun(t *testing.T) {
	store := orderLines()
	f, _ := linesForm(store, false)
	f.ForRecord(source.Record{"id": int64(5)})
	env := Env{Locale: zh, RecordKey: "5"}
	first := context.WithValue(context.Background(), rerunKey{}, "first")
	clean, err := f.ValidateSave(first, env, decodeValues(t, `{"lines":[{"_brume":{"key":"record:7","id":"7"},"sku":"A2"},{"_brume":{"key":"n1"},"sku":"B"}]}`))
	if err != nil {
		t.Fatal(err)
	}

	// A Saving hook empties a required row value: the second run refuses it and drops the plan.
	clean["lines"].([]any)[1].(map[string]any)["sku"] = ""
	second := context.WithValue(context.Background(), rerunKey{}, "second")
	_, verr := judged(t, func(_ context.Context, env Env, v map[string]any) (map[string]any, error) {
		return f.ValidateSave(second, env, v)
	}, env, mustJSON(t, clean))
	wantErrors(t, verr, map[string][]string{"lines.1.sku": {"貨號 為必填。"}})
	if got := planJSON(t, f); got != "null" {
		t.Errorf("plan after a refused rerun: %s", got)
	}

	// The hook changes the value instead: the plan is the second run's.
	clean["lines"].([]any)[1].(map[string]any)["sku"] = "C"
	if _, err := f.ValidateSave(second, env, decodeValues(t, mustJSON(t, clean))); err != nil {
		t.Fatal(err)
	}
	want := `[{"field":"lines","touched":true,"removed":null,"rows":[{"id":"7","exists":true,"position":0,"values":{"sku":"A2"}},{"id":"","exists":false,"position":1,"values":{"sku":"C"}}]}]`
	if got := planJSON(t, f); got != want {
		t.Errorf("plan\n got %s\nwant %s", got, want)
	}
	var seen []any
	for _, c := range store.ctxs {
		seen = append(seen, c.Value(rerunKey{}))
	}
	if !reflect.DeepEqual(seen, []any{"first", "second", "second"}) {
		t.Errorf("children read with contexts %v, want one read per run with its own context", seen)
	}
	c := f.relationPlan().containers[0]
	if len(c.existing) != 1 || c.existing[0].ID != "7" || c.existing[0].Values["sku"] != "A" {
		t.Errorf("existing %#v", c.existing)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Rulings T2-a and T2-c: what relation containers may sit in.
func TestRelationContainerPlacement(t *testing.T) {
	render := func(f *Form) { f.Envelope(productEnv(), "create") }
	for name, tc := range map[string]struct {
		fn   func(f *Form)
		want string
	}{
		"json repeater in picker extras": {func(f *Form) {
			f.RelationPicker("p", "P", products()).Extra(func(e *Form) { e.Repeater("lines", "L", func(r *Form) { r.Text("a", "A") }) })
			render(f)
		}, "brume: nested relations are not supported yet"},
		"pivot picker in embeds": {func(f *Form) {
			f.Embeds("meta", "M", func(e *Form) { e.RelationPicker("p", "P", products()).Pivot(bundleComponents()) })
			render(f)
		}, "brume: An Eloquent relation requires a model owner, not a JSON row."},
		"direct picker in embeds": {func(f *Form) {
			f.Embeds("meta", "M", func(e *Form) { e.RelationPicker("p", "P", products()).Direct(bundleComponents()) })
			render(f)
		}, "brume: An Eloquent relation requires a model owner, not a JSON row."},
		"belongsTo picker in embeds": {func(f *Form) {
			f.Embeds("meta", "M", func(e *Form) { e.RelationPicker("p", "P", products()).Multiple(false).BelongsTo("owner_id") })
			render(f)
		}, "brume: An Eloquent relation requires a model owner, not a JSON row."},
		"relation repeater in embeds": {func(f *Form) {
			f.Embeds("meta", "M", func(e *Form) { e.Repeater("lines", "L", func(r *Form) { r.Text("a", "A") }).HasMany(orderLines()) })
			render(f)
		}, "brume: An Eloquent relation requires a model owner, not a JSON row."},
		"json picker in a json row (T2-a)": {func(f *Form) {
			f.Repeater("items", "Items", func(r *Form) { r.RelationPicker("p", "P", products()) })
			render(f)
		}, "brume: nested relations are not supported yet"},
		"json picker in embeds": {func(f *Form) {
			f.Embeds("meta", "M", func(e *Form) { e.RelationPicker("p", "P", products()) })
			render(f)
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := panicText(func() { tc.fn(New("x")) }); got != tc.want {
				t.Errorf("panic\n got %q\nwant %q", got, tc.want)
			}
		})
	}
}

// Relation rows are records: their fields are judged against the child row (nil for a new one),
// a JSON repeater inside a row is planned from the child's column, and Row conditions in picker
// extras read their own selection.
func TestRelationRowScopes(t *testing.T) {
	env := Env{Locale: zh, RecordKey: "5"}

	t.Run("fields judged against the child row", func(t *testing.T) {
		store := orderLines()
		store.byParent["5"][0].Values["locked"] = true
		f := New("訂單").ForRecord(source.Record{"id": int64(5)})
		f.Repeater("lines", "明細", func(r *Form) {
			r.Text("sku", "貨號").Required().ReadOnlyWhen(func(rec source.Record) bool { return rec != nil && rec["locked"] == true })
		}).HasMany(store)
		clean, verr := validateSave(t, f, env, `{"lines":[{"_brume":{"key":"record:7","id":"7"},"sku":"forged"},{"_brume":{"key":"n"},"sku":"N"}]}`)
		wantErrors(t, verr, nil)
		if got := mustJSON(t, clean); got != `{"lines":[{"_brume":{"id":"7","key":"record:7"}},{"_brume":{"key":"n"},"sku":"N"}]}` {
			t.Errorf("clean %s", got)
		}
		assertRelationRows(t, clean["lines"])
	})

	t.Run("a json repeater inside a relation row", func(t *testing.T) {
		store := orderLines()
		store.byParent["5"][0].Values["subs"] = `[{"_brume":{"key":"s1"},"note":"old","kept":1}]`
		f := New("訂單").ForRecord(source.Record{"id": int64(5)})
		f.Repeater("lines", "明細", func(r *Form) {
			r.Text("sku", "貨號")
			r.Repeater("subs", "子項", func(s *Form) { s.Text("note", "備註").Required() })
		}).HasMany(store)
		_, verr := validateSave(t, f, env, `{"lines":[{"_brume":{"key":"record:7","id":"7"},"subs":[{"_brume":{"key":"s1"}}]}]}`)
		wantErrors(t, verr, map[string][]string{"lines.0.subs.0.note": {"備註 為必填。"}})
		clean, verr := validateSave(t, f, env, `{"lines":[{"_brume":{"key":"record:7","id":"7"},"subs":[{"_brume":{"key":"s1"},"note":"new"}]}]}`)
		wantErrors(t, verr, nil)
		if got := mustJSON(t, clean); got != `{"lines":[{"_brume":{"id":"7","key":"record:7"},"subs":[{"_brume":{"key":"s1"},"note":"new"}]}]}` {
			t.Errorf("clean %s", got)
		}
		assertRelationRows(t, clean["lines"])
		pr := f.root().rowPlan["lines.0.subs.0"]
		if pr == nil || pr.stored["kept"] == nil || !reflect.DeepEqual(pr.chain[0], rowRef{Path: "lines", Key: "record:7", ID: "7"}) {
			t.Errorf("nested row plan %#v", pr)
		}
	})

	t.Run("row conditions in picker extras", func(t *testing.T) {
		for _, multiple := range []bool{true, false} {
			f := New("x")
			f.RelationPicker("picks", "Picks", products()).Multiple(multiple).Extra(func(e *Form) {
				e.Text("kind", "種類")
				e.Text("detail", "細節").Required().ShowWhen(Eq(Row("kind"), "x"))
			})
			wrap := func(sel string) string {
				if multiple {
					return `{"picks":[` + sel + `]}`
				}
				return `{"picks":` + sel + `}`
			}
			at := "picks.detail"
			if multiple {
				at = "picks.0.detail"
			}
			_, verr := validateSave(t, f, productEnv(), wrap(`{"id":"2","kind":"x"}`))
			wantErrors(t, verr, map[string][]string{at: {"細節 為必填。"}})
			_, verr = validateSave(t, f, productEnv(), wrap(`{"id":"2","kind":"y"}`))
			wantErrors(t, verr, nil)
		}
	})
}

// Fill and Archive leave relation containers to the relation save: no column is written for a
// HasMany repeater or a Pivot or Direct picker; a BelongsTo picker writes its own column.
func TestRelationContainersAreNotColumns(t *testing.T) {
	f := New("訂單").ForRecord(source.Record{"id": int64(5), "owner_id": int64(2)})
	f.Text("name", "名稱")
	f.Repeater("lines", "明細", func(r *Form) { r.Text("sku", "貨號") }).HasMany(orderLines())
	f.RelationPicker("components", "組合內容", products()).Pivot(bundleComponents())
	f.RelationPicker("members", "成員", products()).Direct(bundleComponents())
	f.RelationPicker("owner", "Owner", products()).Multiple(false).BelongsTo("owner_id")
	clean, verr := validateSave(t, f, Env{Locale: zh, RecordKey: "5"},
		`{"name":"N","lines":[{"_brume":{"key":"record:7","id":"7"},"sku":"B"}],"components":[{"id":"3"}],"members":[{"id":"4"}],"owner":{"id":"3"}}`)
	wantErrors(t, verr, nil)
	if err := f.Archive(context.Background(), Env{Locale: zh, RecordKey: "5"}, clean); err != nil {
		t.Fatal(err)
	}
	columns, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(columns, source.Record{"name": "N", "owner_id": "3"}) {
		t.Errorf("columns %#v", columns)
	}
	p := f.relationPlan()
	if got := len(p.containers); got != 4 {
		t.Errorf("%d containers", got)
	}
	if c := p.container(f.fieldAt("owner")); c == nil || !c.touched || c.belongsToValue() != "3" {
		t.Errorf("owner %#v", c)
	}
	if p.container(f.fieldAt("name")) != nil {
		t.Error("a plain field has a container plan")
	}
}

// assertRelationRows checks clean relation repeater rows against the contract: a list of objects,
// each _brume a RowIdentity.
func assertRelationRows(t *testing.T, v any) {
	t.Helper()
	rows, ok := v.([]any)
	if !ok {
		t.Fatalf("rows %#v", v)
	}
	for _, r := range rows {
		contract.Assert(t, r.(map[string]any)["_brume"], "RowIdentity")
	}
}

// Fix round 1: Unique looks in the page's source, so it is refused in relation rows at any depth.
func TestUniqueInRelationRows(t *testing.T) {
	const want = "brume: unique fields inside relation rows are not supported yet"
	render := func(f *Form) { f.Envelope(productEnv(), "create") }
	for name, fn := range map[string]func(f *Form){
		"relation repeater row": func(f *Form) {
			f.Repeater("lines", "L", func(r *Form) { r.Text("sku", "S").Unique() }).HasMany(orderLines())
		},
		"json row in a relation row": func(f *Form) {
			f.Repeater("lines", "L", func(r *Form) {
				r.Repeater("subs", "S", func(s *Form) { s.Text("code", "C").Unique() })
			}).HasMany(orderLines())
		},
		"pivot extras": func(f *Form) {
			f.RelationPicker("p", "P", products()).Pivot(bundleComponents()).Extra(func(e *Form) { e.Text("code", "C").Unique() })
		},
		"json picker extras": func(f *Form) {
			f.RelationPicker("p", "P", products()).Extra(func(e *Form) { e.Text("code", "C").Unique() })
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := panicText(func() { f := New("x"); fn(f); render(f) }); got != want {
				t.Errorf("panic %q", got)
			}
		})
	}
}

// Fix round 1: a nested JSON row inside a relation row is judged against the child record on the
// page and on save alike.
func TestNestedRowOwnerIsTheChild(t *testing.T) {
	store := orderLines()
	store.byParent["5"][0].Values["subs"] = `[{"_brume":{"key":"s1"},"note":"old"}]`
	store.byParent["5"][0].Values["locked"] = true
	build := func() *Form {
		f := New("訂單").ForRecord(source.Record{"id": int64(5), "locked": false})
		f.Repeater("lines", "明細", func(r *Form) {
			r.Text("sku", "貨號")
			r.Repeater("subs", "子項", func(s *Form) {
				s.Text("note", "備註").ReadOnlyWhen(func(rec source.Record) bool { return rec != nil && rec["locked"] == true })
			})
		}).HasMany(store)
		return f
	}
	env := Env{Locale: zh, SubmitURL: "/admin/orders/5", RecordKey: "5"}
	pg := envelopeJSON(t, build(), env, "edit")
	rowFields, _ := json.Marshal(pg["form"].(map[string]any)["rowFields"])
	if want := `{"fields":{"note":{"readOnly":true,"rules":[]}},"row":[{"id":"7","key":"record:7","path":"lines"},{"key":"s1","path":"lines.*.subs"}]}`; !strings.Contains(string(rowFields), want) {
		t.Errorf("rowFields %s\nwant to contain %s", rowFields, want)
	}
	f := build()
	clean, verr := validateSave(t, f, env, `{"lines":[{"_brume":{"key":"record:7","id":"7"},"subs":[{"_brume":{"key":"s1"},"note":"forged"}]}]}`)
	wantErrors(t, verr, nil)
	if got := mustJSON(t, clean); got != `{"lines":[{"_brume":{"id":"7","key":"record:7"},"subs":[{"_brume":{"key":"s1"},"note":"old"}]}]}` {
		t.Errorf("clean %s", got)
	}
	assertRelationRows(t, clean["lines"])
}

// Fix round 1: stored ids a store repeats are a 500, never a 422; a clean value that does not
// match the plan is an error, never a silent plan.
func TestRelationStoredAndPlanErrors(t *testing.T) {
	dup := &parentStore{byParent: map[string][]source.Child{"12": {{ID: "3"}, {ID: "3"}}}}
	for name, f := range map[string]*Form{
		"pivot": func() *Form {
			f := New("x").ForRecord(source.Record{"id": int64(12)})
			f.RelationPicker("components", "C", products()).Pivot(dup)
			return f
		}(),
		"has many": func() *Form {
			f := New("x").ForRecord(source.Record{"id": int64(12)})
			f.Repeater("lines", "L", func(r *Form) { r.Text("sku", "S") }).HasMany(dup)
			return f
		}(),
	} {
		_, err := f.ValidateSave(context.Background(), Env{Locale: zh, RecordKey: "12"}, decodeValues(t, `{"components":[{"id":"3"}],"lines":[]}`))
		var verr *page.ValidationError
		if err == nil || errors.As(err, &verr) {
			t.Errorf("%s: err = %v, want a 500", name, err)
		}
	}

	f, _ := linesForm(orderLines(), false)
	f.ForRecord(source.Record{"id": int64(5)})
	vd, err := f.root().newValidation(context.Background(), Env{Locale: zh, RecordKey: "5"}, decodeValues(t, `{"lines":[{"_brume":{"key":"n"},"sku":"N"}]}`), true)
	if err != nil {
		t.Fatal(err)
	}
	clean, err := vd.run()
	if err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]any{"extra row": []any{map[string]any{}, map[string]any{}}, "scalar row": []any{"x"}, "scalar": "x"} {
		tampered := map[string]any{"lines": bad}
		if _, err := vd.relationPlan(tampered); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := vd.relationPlan(clean); err != nil {
		t.Error(err)
	}
}
