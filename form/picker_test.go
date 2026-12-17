package form

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/internal/memsource"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// fakeChildren is a ChildStore holding fixed rows; calls records each Children call as
// "parent|order". identity is what IdentityColumns answers.
type fakeChildren struct {
	rows     []source.Child
	identity []string
	err      error
	calls    []string
}

func (s *fakeChildren) Children(_ context.Context, parent, order string) ([]source.Child, error) {
	s.calls = append(s.calls, parent+"|"+order)
	return s.rows, s.err
}

func (s *fakeChildren) Save(context.Context, string, source.ChildDiff) error {
	return errors.New("fakeChildren: Save is not used here")
}

func (s *fakeChildren) IdentityColumns() []string { return s.identity }

// products are the rows the pickers choose from.
func products() *source.OptionSource {
	rows := memsource.New(
		source.Record{"id": int64(2), "name": "Bolt", "identifier": "DEMO-002"},
		source.Record{"id": int64(3), "name": "Nut", "identifier": "DEMO-003"},
		source.Record{"id": int64(4), "name": "Gear", "identifier": "DEMO-004"},
	)
	return source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) { return rows, nil }, "name").
		Search("name", "identifier").Column("identifier", "貨號")
}

const productOptions = "/admin/products/_brume/form-options"

func productEnv() Env {
	return Env{Locale: zh, SubmitURL: "/admin/products", OptionsURL: productOptions}
}

// bundleForm is digest C§1.2's 商品 form: the 組合內容 pivot picker with a quantity extra.
func bundleForm(store source.ChildStore) *Form {
	f := New("商品")
	f.Switch("is_bundle", "組合商品").Default(false)
	f.RelationPicker("components", "組合內容", products()).Pivot(store).OrderColumn("position").
		ShowWhen(Eq(Root("is_bundle"), true)).
		Extra(func(e *Form) { e.Number("quantity", "數量").Min(1).Required() })
	return f
}

func TestPickerSchema(t *testing.T) {
	ref := New("x").Number("quantity", "數量").Min(1).Required()
	pg := envelopeJSON(t, bundleForm(&fakeChildren{}), productEnv(), "create")
	pgRaw, err := bundleForm(&fakeChildren{}).Envelope(productEnv(), "create")
	if err != nil {
		t.Fatal(err)
	}
	got := fieldDef(t, pgRaw, "components")
	want := `{"hydrateAuthority":true,"remote":{"url":"/admin/products/_brume/form-options?field=components"},` +
		`"type":"relation","name":"components","label":"組合內容","multiple":true,` +
		`"showWhen":{"op":"eq","field":{"scope":"root","path":"is_bundle"},"value":true},` +
		`"fields":[{"type":"field","field":` + fieldJSON(t, ref) + `}]}`
	if got != want {
		t.Errorf("components\n got %s\nwant %s", got, want)
	}
	contract.Assert(t, json.RawMessage(got), "FieldDef")
	if v := pg["values"].(map[string]any)["components"]; !reflect.DeepEqual(v, []any{}) {
		t.Errorf("create value = %#v, want []", v)
	}

	t.Run("without extras", func(t *testing.T) {
		f := New("x")
		f.RelationPicker("tags", "Tags", products())
		f.RelationPicker("owner", "Owner", products()).Multiple(false).BelongsTo("owner_id").Required()
		pg, err := f.Envelope(productEnv(), "create")
		if err != nil {
			t.Fatal(err)
		}
		assertPage(t, pg)
		if got, want := fieldDef(t, pg, "tags"), `{"remote":{"url":"/admin/products/_brume/form-options?field=tags"},"type":"relation","name":"tags","label":"Tags","multiple":true,"fields":[]}`; got != want {
			t.Errorf("tags\n got %s\nwant %s", got, want)
		}
		if got, want := fieldDef(t, pg, "owner"), `{"remote":{"url":"/admin/products/_brume/form-options?field=owner"},"rules":[{"rule":"required","message":"Owner 為必填。"}],"type":"relation","name":"owner","label":"Owner","multiple":false,"required":true,"fields":[]}`; got != want {
			t.Errorf("owner\n got %s\nwant %s", got, want)
		}
		if v, ok := pg["values"].(map[string]any)["owner"]; !ok || v != nil {
			t.Errorf("owner create value = %#v, want null", v)
		}
	})

	t.Run("dependencies", func(t *testing.T) {
		f := New("x")
		f.Text("kind", "Kind")
		f.RelationPicker("picks", "Picks", products()).Remote(products(), map[string]string{"kind": "kind"})
		pg := mustEnvelope(t, f, productEnv())
		if got := fieldDef(t, pg, "picks"); !strings.HasPrefix(got, `{"remote":{"url":"/admin/products/_brume/form-options?field=picks","dependsOn":{"kind":{"scope":"root","path":"kind"}}},"type":"relation"`) {
			t.Errorf("picks %s", got)
		}
	})
}

func TestPickerDeclarationChecks(t *testing.T) {
	src := products()
	pivot := func() *fakeChildren { return &fakeChildren{identity: []string{"bundle_id", "component_id"}} }
	render := func(f *Form) { f.Envelope(productEnv(), "create") }
	const ordering = "brume: Picker ordering requires multiple owned intermediary or pivot selections."
	for name, tc := range map[string]struct {
		fn   func(f *Form)
		want string
	}{
		"extra named id": {func(f *Form) {
			f.RelationPicker("p", "P", src).Extra(func(e *Form) { e.Text("id", "") })
		}, "brume: Reserved row field: id"},
		"extra under id": {func(f *Form) {
			f.RelationPicker("p", "P", src).Extra(func(e *Form) { e.Text("id.note", "") })
		}, "brume: Reserved row field: id.note"},
		"extra named _brume": {func(f *Form) {
			f.RelationPicker("p", "P", src).Extra(func(e *Form) { e.Text("_brume", "") })
		}, "brume: Unsafe form path: _brume"},
		"belongsTo multiple": {func(f *Form) {
			f.RelationPicker("p", "P", src).BelongsTo("owner_id")
			render(f)
		}, "brume: BelongsTo picker requires multiple(false)."},
		"belongsTo multiple set later": {func(f *Form) {
			f.RelationPicker("p", "P", src).Multiple(false).BelongsTo("owner_id").Multiple(true)
			render(f)
		}, "brume: BelongsTo picker requires multiple(false)."},
		"order on json": {func(f *Form) {
			f.RelationPicker("p", "P", src).OrderColumn("position")
			render(f)
		}, "brume: associateBy, orderColumn and restoreRemoved require a picker relation; JSON selections keep their submitted order."},
		"order on single pivot": {func(f *Form) {
			f.RelationPicker("p", "P", src).Pivot(pivot()).OrderColumn("position").Multiple(false)
			render(f)
		}, ordering},
		"order on direct": {func(f *Form) {
			f.RelationPicker("p", "P", src).Direct(&fakeChildren{}).OrderColumn("position")
			render(f)
		}, ordering},
		"order on belongsTo": {func(f *Form) {
			f.RelationPicker("p", "P", src).Multiple(false).BelongsTo("owner_id").OrderColumn("position")
			render(f)
		}, ordering},
		"order names identity": {func(f *Form) {
			f.RelationPicker("p", "P", src).Pivot(pivot()).OrderColumn("component_id")
			render(f)
		}, "brume: Picker ordering cannot replace relation identity."},
		"order is an extra": {func(f *Form) {
			f.RelationPicker("p", "P", src).Pivot(pivot()).OrderColumn("position").Extra(func(e *Form) { e.Number("pos", "").Column("position") })
			render(f)
		}, "brume: Picker ordering is metadata, not an editable extra."},
		"extra names pivot identity": {func(f *Form) {
			f.RelationPicker("p", "P", src).Extra(func(e *Form) { e.Number("bundle_id", "") }).Pivot(pivot())
			render(f)
		}, "brume: Pivot identity and timestamps cannot be editable extras."},
		"relation picker in json row": {func(f *Form) {
			f.Repeater("items", "Items", func(r *Form) { r.RelationPicker("p", "P", src).Pivot(pivot()) })
			render(f)
		}, "brume: An Eloquent relation requires a model owner, not a JSON row."},

		"picker in picker extras": {func(f *Form) {
			f.RelationPicker("p", "P", src).Pivot(pivot()).Extra(func(e *Form) { e.RelationPicker("q", "Q", src) })
			render(f)
		}, "brume: nested relations are not supported yet"},
		"extras on belongsTo": {func(f *Form) {
			f.RelationPicker("p", "P", src).Extra(func(e *Form) { e.Text("note", "") }).Multiple(false).BelongsTo("owner_id")
			render(f)
		}, "brume: BelongsTo extras require an explicit writable source"},
		"direct extras require identity columns": {func(f *Form) {
			f.RelationPicker("p", "P", src).Direct(&fakeChildren{}).Extra(func(e *Form) { e.Text("note", "") })
			render(f)
		}, panicRelationAttributes},
		"upload in extras": {func(f *Form) {
			f.RelationPicker("p", "P", src).Extra(func(e *Form) { e.Image("photo", "") })
			render(f)
		}, "brume: upload fields inside relation rows are not supported yet"},
		"editor images in extras": {func(f *Form) {
			f.RelationPicker("p", "P", src).Extra(func(e *Form) { e.Markdown("body", "").Images() })
			render(f)
		}, "brume: markdown fields inside relation rows are not supported yet"},
		"remote in extras": {func(f *Form) {
			f.RelationPicker("p", "P", src).Extra(func(e *Form) { e.Select("c", "").Remote(src, nil) })
			render(f)
		}, "brume: remote fields inside relation rows are not supported yet"},
		"order on json repeater": {func(f *Form) {
			f.Repeater("items", "Items", func(r *Form) { r.Text("a", "") }).OrderColumn("position")
			render(f)
		}, "brume: OrderColumn requires a HasMany repeater or a multiple Pivot picker (items)."},
		"order on text": {func(f *Form) {
			f.Text("a", "").OrderColumn("position")
		}, "brume: OrderColumn does not apply to a text field (a)"},
		"order not a column": {func(f *Form) {
			f.RelationPicker("p", "P", src).Pivot(pivot()).OrderColumn("a.b")
		}, `brume: Option attributes must be column identifiers ("a.b").`},
		"two modes": {func(f *Form) {
			f.RelationPicker("p", "P", src).Pivot(pivot()).Direct(&fakeChildren{})
		}, "brume: A relation picker takes one of BelongsTo, Pivot or Direct (p)."},
		"nil store": {func(f *Form) {
			f.RelationPicker("p", "P", src).Pivot(nil)
		}, "brume: Pivot needs a child store (p)."},
		"nil source": {func(f *Form) {
			f.RelationPicker("p", "P", nil)
		}, "brume: A relation picker needs an option source (p)."},
		"belongsTo on a select": {func(f *Form) {
			f.Select("a", "").BelongsTo("owner_id")
		}, "brume: BelongsTo does not apply to a select field (a)"},
		"plain fields": {func(f *Form) {
			f.RelationPicker("p", "P", src)
			f.PlainFields(Env{})
		}, "brume: action and quick-create forms take flat fields only (no layout, upload, listbox, keyValue, list, dotted name, remote options, ExcludeSelectedIn, relation picker or repeater)"},
		"upload extra": {func(f *Form) {
			f.Image("photo", "").Extra(func(e *Form) { e.RelationPicker("p", "P", src) })
		}, "brume: Upload extras must be flat non-upload fields."},
	} {
		t.Run(name, func(t *testing.T) {
			if got := panicText(func() { tc.fn(New("x")) }); got != tc.want {
				t.Errorf("panic\n got %q\nwant %q", got, tc.want)
			}
		})
	}

	t.Run("builder order does not matter", func(t *testing.T) {
		f := New("x")
		f.RelationPicker("p", "P", src).OrderColumn("position").Extra(func(e *Form) { e.Number("quantity", "") }).Pivot(pivot())
		f.RelationPicker("o", "O", src).BelongsTo("owner_id").Multiple(false)
		if got := panicText(func() { render(f) }); got != "" {
			t.Errorf("panic %q", got)
		}
	})
}

// pickerValues is the values of f's edit envelope for rec, checked against the contract.
func pickerValues(t *testing.T, f *Form, rec source.Record) (map[string]any, map[string]any) {
	t.Helper()
	env := productEnv()
	env.SubmitURL = "/admin/products/12"
	pg := envelopeJSON(t, f.ForRecord(rec), env, "edit")
	return pg["values"].(map[string]any), pg["form"].(map[string]any)
}

func TestPickerValues(t *testing.T) {
	jsonForm := func(multiple bool) *Form {
		f := New("x")
		f.RelationPicker("picks", "Picks", products()).Multiple(multiple).
			Extra(func(e *Form) { e.Number("quantity", "數量").Default(1) })
		return f
	}

	t.Run("json", func(t *testing.T) {
		for name, stored := range map[string]any{
			"string":  `[{"id":3,"quantity":2},{"id":"4","note":"x"}]`,
			"bytes":   []byte(`[{"id":3,"quantity":2},{"id":"4","note":"x"}]`),
			"decoded": []any{map[string]any{"id": int64(3), "quantity": 2}, map[string]any{"id": "4", "note": "x"}},
		} {
			values, form := pickerValues(t, jsonForm(true), source.Record{"id": int64(12), "picks": stored})
			want := []any{map[string]any{"id": "3", "quantity": float64(2)}, map[string]any{"id": "4", "quantity": float64(1)}}
			if !reflect.DeepEqual(values["picks"], want) {
				t.Errorf("%s: picks = %#v", name, values["picks"])
			}
			contract.Assert(t, values["picks"], "RelationValue")
			rowFields, _ := json.Marshal(form["rowFields"])
			if !strings.Contains(string(rowFields), `{"fields":{"quantity":{"readOnly":false,"rules":[{"message":"數量 必須是整數。","rule":"integer"}]}},"row":[{"id":"3","key":"3","path":"picks"}]}`) {
				t.Errorf("%s: rowFields %s", name, rowFields)
			}
		}
		values, _ := pickerValues(t, jsonForm(true), source.Record{"id": int64(12), "picks": nil})
		if !reflect.DeepEqual(values["picks"], []any{}) {
			t.Errorf("nil picks = %#v", values["picks"])
		}
		values, _ = pickerValues(t, jsonForm(false), source.Record{"id": int64(12), "picks": `{"id":"5"}`})
		if !reflect.DeepEqual(values["picks"], map[string]any{"id": "5", "quantity": float64(1)}) {
			t.Errorf("single = %#v", values["picks"])
		}
		values, _ = pickerValues(t, jsonForm(false), source.Record{"id": int64(12)})
		if v, ok := values["picks"]; !ok || v != nil {
			t.Errorf("single none = %#v", v)
		}
	})

	t.Run("bad stored json is a 500", func(t *testing.T) {
		for name, stored := range map[string]any{
			"empty id":   `[{"id":""}]`,
			"duplicate":  `[{"id":"3"},{"id":"3"}]`,
			"int twice":  `[{"id":3},{"id":"3"}]`,
			"no id":      `[{"quantity":1}]`,
			"float id":   `[{"id":3.5}]`,
			"not a list": `{"id":"3"}`,
			"not json":   `[{"id":"secret"`,
			"scalars":    `["secret"]`,
		} {
			f := jsonForm(true).ForRecord(source.Record{"id": int64(12), "picks": stored})
			_, err := f.Envelope(productEnv(), "edit")
			if err == nil {
				t.Errorf("%s: no error", name)
				continue
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("%s: the stored value is echoed: %v", name, err)
			}
		}
		_, err := jsonForm(true).ForRecord(source.Record{"id": int64(12), "picks": `[{"id":"3"},{"id":"3"}]`}).Envelope(productEnv(), "edit")
		if err == nil || !strings.Contains(err.Error(), "Invalid stored picker selection identity.") {
			t.Errorf("duplicate: %v", err)
		}
	})

	t.Run("belongsTo", func(t *testing.T) {
		f := func() *Form {
			f := New("x")
			f.RelationPicker("owner", "Owner", products()).Multiple(false).BelongsTo("owner_id")
			return f
		}
		values, form := pickerValues(t, f(), source.Record{"id": int64(12), "owner_id": int64(7)})
		if !reflect.DeepEqual(values["owner"], map[string]any{"id": "7"}) {
			t.Errorf("owner = %#v", values["owner"])
		}
		contract.Assert(t, values["owner"], "RelationValue")
		rowFields, _ := json.Marshal(form["rowFields"])
		if string(rowFields) != `[{"fields":{},"row":[{"id":"7","key":"7","path":"owner"}]}]` {
			t.Errorf("rowFields %s", rowFields)
		}
		for _, stored := range []any{nil, ""} {
			values, _ = pickerValues(t, f(), source.Record{"id": int64(12), "owner_id": stored})
			if v, ok := values["owner"]; !ok || v != nil {
				t.Errorf("owner %#v = %#v", stored, v)
			}
		}
	})

	t.Run("pivot and direct read the store", func(t *testing.T) {
		store := &fakeChildren{rows: []source.Child{
			{ID: "9", Values: source.Record{"bundle_id": int64(12), "component_id": int64(9), "quantity": int64(1), "position": int64(0)}},
			{ID: "4", Values: source.Record{"bundle_id": int64(12), "component_id": int64(4), "quantity": int64(3), "position": int64(1)}},
		}}
		values, form := pickerValues(t, bundleForm(store), source.Record{"id": int64(12), "is_bundle": true})
		want := []any{map[string]any{"id": "9", "quantity": float64(1)}, map[string]any{"id": "4", "quantity": float64(3)}}
		if !reflect.DeepEqual(values["components"], want) {
			t.Errorf("components = %#v", values["components"])
		}
		contract.Assert(t, values["components"], "RelationValue")
		if !reflect.DeepEqual(store.calls, []string{"12|position"}) {
			t.Errorf("calls %v", store.calls)
		}
		if rf := form["rowFields"].([]any); len(rf) != 2 {
			t.Errorf("rowFields %v", rf)
		}

		members := &fakeChildren{rows: []source.Child{{ID: "5", Values: source.Record{"id": int64(5)}}}}
		f := New("x")
		f.RelationPicker("members", "Members", products()).Direct(members)
		values, _ = pickerValues(t, f, source.Record{"id": "12"})
		if !reflect.DeepEqual(values["members"], []any{map[string]any{"id": "5"}}) || !reflect.DeepEqual(members.calls, []string{"12|"}) {
			t.Errorf("members = %#v, calls %v", values["members"], members.calls)
		}

		// On create, the store is not read.
		store.calls = nil
		pg := envelopeJSON(t, bundleForm(store), productEnv(), "create")
		if !reflect.DeepEqual(pg["values"].(map[string]any)["components"], []any{}) || store.calls != nil {
			t.Errorf("create: %v %v", pg["values"], store.calls)
		}

		// A store that fails fails the page.
		failing := &fakeChildren{err: errors.New("db down")}
		if _, err := bundleForm(failing).ForRecord(source.Record{"id": int64(12)}).Envelope(productEnv(), "edit"); err == nil || !strings.Contains(err.Error(), "db down") {
			t.Errorf("failing store: %v", err)
		}
	})
}

// pickerOptions calls RemoteOptions with the raw query, the answer checked as a picker's.
func pickerOptions(t *testing.T, f *Form, rawQuery string) (map[string]any, error) {
	t.Helper()
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	body, err := f.RemoteOptions(context.Background(), productEnv(), q)
	if err != nil {
		return nil, err
	}
	contract.Assert(t, body, "PickerSearchResponse")
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out, nil
}

func TestPickerOptions(t *testing.T) {
	store := &fakeChildren{rows: []source.Child{{ID: "2", Values: source.Record{"quantity": int64(5), "position": int64(0)}}}}
	edit := func() *Form {
		f := bundleForm(store)
		return f.ForRecord(source.Record{"id": int64(12), "is_bundle": true})
	}

	t.Run("search", func(t *testing.T) {
		body, err := pickerOptions(t, edit(), "field=components&q=o")
		if err != nil {
			t.Fatal(err)
		}
		data := body["data"].([]any)
		if len(data) == 0 {
			t.Fatalf("no data: %v", body)
		}
		for _, item := range data {
			if _, ok := item.(map[string]any)["columns"]; !ok {
				t.Errorf("item without columns: %v", item)
			}
			if _, ok := item.(map[string]any)["authority"]; ok {
				t.Errorf("a search has no authority: %v", item)
			}
		}
		if !reflect.DeepEqual(body["columns"], []any{map[string]any{"key": "identifier", "label": "貨號"}}) {
			t.Errorf("columns %v", body["columns"])
		}
		full, err := pickerOptions(t, edit(), "field=components&q=DEMO-00")
		if err != nil {
			t.Fatal(err)
		}
		if got := full["data"].([]any)[0]; !reflect.DeepEqual(got, map[string]any{"value": "2", "label": "Bolt", "columns": map[string]any{"identifier": "DEMO-002"}}) {
			t.Errorf("first item %v", got)
		}
	})

	t.Run("lookup with authority", func(t *testing.T) {
		f := New("商品")
		f.RelationPicker("components", "組合內容", products()).Pivot(store).OrderColumn("position").
			Extra(func(e *Form) { e.Number("quantity", "數量").Default(1).Required() })
		f.ForRecord(source.Record{"id": int64(12)})
		body, err := pickerOptions(t, f, "field=components&value[]=2&value[]=3")
		if err != nil {
			t.Fatal(err)
		}
		data := body["data"].([]any)
		if len(data) != 2 {
			t.Fatalf("data %v", data)
		}
		rules := []any{map[string]any{"rule": "integer", "message": "數量 必須是整數。"}, map[string]any{"rule": "required", "message": "數量 為必填。"}}
		for i, want := range []map[string]any{
			{"values": map[string]any{"quantity": float64(5)}, "rowFields": []any{map[string]any{
				"row":    []any{map[string]any{"path": "components", "key": "2", "id": "2"}},
				"fields": map[string]any{"quantity": map[string]any{"readOnly": false, "rules": rules}},
			}}},
			{"values": map[string]any{"quantity": float64(1)}, "rowFields": []any{map[string]any{
				"row":    []any{map[string]any{"path": "components", "key": "3", "id": "3"}},
				"fields": map[string]any{"quantity": map[string]any{"readOnly": false, "rules": rules}},
			}}},
		} {
			item := data[i].(map[string]any)
			if !reflect.DeepEqual(item["authority"], any(want)) {
				got, _ := json.Marshal(item["authority"])
				t.Errorf("item %d authority %s", i, got)
			}
			if _, ok := item["columns"]; !ok {
				t.Errorf("item %d without columns", i)
			}
		}

		// On create every selection gets the defaults.
		f = New("商品")
		f.RelationPicker("components", "組合內容", products()).Pivot(store).
			Extra(func(e *Form) { e.Number("quantity", "數量").Default(1) })
		body, err = pickerOptions(t, f, "field=components&value[]=2")
		if err != nil {
			t.Fatal(err)
		}
		if got := body["data"].([]any)[0].(map[string]any)["authority"].(map[string]any)["values"]; !reflect.DeepEqual(got, map[string]any{"quantity": float64(1)}) {
			t.Errorf("create authority %v", got)
		}
	})

	t.Run("json picker authority", func(t *testing.T) {
		f := New("x")
		f.RelationPicker("picks", "Picks", products()).Extra(func(e *Form) { e.Number("quantity", "數量").Default(1) })
		f.ForRecord(source.Record{"id": int64(12), "picks": `[{"id":3,"quantity":2}]`})
		body, err := pickerOptions(t, f, "field=picks&value[]=3&value[]=4")
		if err != nil {
			t.Fatal(err)
		}
		data := body["data"].([]any)
		for i, want := range []any{map[string]any{"quantity": float64(2)}, map[string]any{"quantity": float64(1)}} {
			if got := data[i].(map[string]any)["authority"].(map[string]any)["values"]; !reflect.DeepEqual(got, want) {
				t.Errorf("item %d values %v", i, got)
			}
		}
	})

	t.Run("no extras, no authority; no Column, no columns", func(t *testing.T) {
		rows := memsource.New(source.Record{"id": int64(2), "name": "Bolt"})
		plain := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) { return rows, nil }, "name")
		f := New("x")
		f.RelationPicker("picks", "Picks", plain)
		for _, q := range []string{"field=picks&value[]=2", "field=picks"} {
			body, err := pickerOptions(t, f, q)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(body["data"], []any{map[string]any{"value": "2", "label": "Bolt"}}) {
				t.Errorf("%s: data %v", q, body["data"])
			}
			if _, ok := body["columns"]; ok {
				t.Errorf("%s: columns %v", q, body["columns"])
			}
		}
	})

	t.Run("section is refused", func(t *testing.T) {
		_, err := pickerOptions(t, edit(), "field=components&section=x")
		var verr *page.ValidationError
		if !errors.As(err, &verr) || !reflect.DeepEqual(verr.Errors, map[string][]string{"section": {"Invalid options parameter."}}) {
			t.Errorf("section: %v", err)
		}
	})

	t.Run("a remote select gets no columns", func(t *testing.T) {
		f := New("x")
		f.Select("c", "C").Remote(products(), nil)
		body, err := options(t, f, productEnv(), "field=c&value[]=2")
		if err != nil {
			t.Fatal(err)
		}
		if got := body["data"].([]map[string]any)[0]; !reflect.DeepEqual(got, map[string]any{"value": "2", "label": "Bolt"}) {
			t.Errorf("select item %v", got)
		}
	})
}

type writablePickerSource struct {
	source.DataSource
	changed map[string]source.Record
}

func (w *writablePickerSource) Update(ctx context.Context, id string, values source.Record) error {
	w.changed[id] = values
	return nil
}

func TestBelongsToWritableExtras(t *testing.T) {
	ds := &writablePickerSource{memsource.New(source.Record{"id": int64(2), "note": "old"}, source.Record{"id": int64(3), "note": "new"}), map[string]source.Record{}}
	f := New("Order")
	f.RelationPicker("owner", "Owner", products()).Multiple(false).BelongsTo("owner_id", ds).Extra(func(e *Form) { e.Text("note", "Note") })
	values, _ := pickerValues(t, f, source.Record{"id": int64(12), "owner_id": int64(2)})
	if values["owner"].(map[string]any)["note"] != "old" {
		t.Fatal(values)
	}
	clean, bad := validateSave(t, f, productEnv(), `{"owner":{"id":"3","note":"updated","other":"ignore"}}`)
	wantErrors(t, bad, nil)
	cols, err := f.Fill(clean)
	if err != nil || cols["owner_id"] != "3" {
		t.Fatal(cols, err)
	}
	ctx := context.Background()
	if err := f.SaveRelations(ctx, "12"); err != nil {
		t.Fatal(err)
	}
	if len(ds.changed) != 1 || ds.changed["3"]["note"] != "updated" || len(ds.changed["3"]) != 1 {
		t.Fatal(ds.changed)
	}
}
func TestPickerSections(t *testing.T) {
	var section string
	src := source.Options(func(_ context.Context, oc source.OptionContext) (source.DataSource, error) {
		section = oc.Section
		return memsource.New(source.Record{"id": int64(2), "name": "A"}), nil
	}, "name").Section("one", "One").Section("two", "Two")
	f := New("Order")
	f.RelationPicker("owner", "Owner", src)
	for query, want := range map[string]string{"": "one", "&section=two": "two", "&value[]=2": ""} {
		doc, err := options(t, f, productEnv(), "field=owner"+query)
		if err != nil || section != want {
			t.Fatal(doc, section, err)
		}
		contract.Assert(t, doc, "PickerSearchResponse")
	}
	if _, err := options(t, f, productEnv(), "field=owner&section=bad"); err == nil {
		t.Fatal("unknown section accepted")
	}
}

func TestBelongsToNestedPivot(t *testing.T) {
	ds := &writablePickerSource{memsource.New(source.Record{"id": int64(2), "name": "Bolt"}), map[string]source.Record{}}
	store := &trackedStore{}
	f := New("Orders")
	f.RelationPicker("owner", "Owner", products()).Multiple(false).BelongsTo("owner_id", ds).Extra(func(e *Form) {
		e.RelationPicker("gifts", "Gifts", products()).Pivot(store)
	})
	_, bad := validateSave(t, f, productEnv(), `{"owner":{"id":"2","gifts":[{"id":"3"}]}}`)
	wantErrors(t, bad, nil)
	if err := f.SaveRelations(context.Background(), "5"); err != nil {
		t.Fatal(err)
	}
	if len(store.saved) != 1 || store.parents[0] != "2" || store.saved[0].Rows[0].ID != "3" {
		t.Fatal(store.saved)
	}
}
