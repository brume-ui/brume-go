package form

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/internal/memsource"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// customerRows are the rows the remote tests choose from.
func customerRows() *memsource.Source {
	return memsource.New(
		source.Record{"id": int64(1), "name": "Bob", "email": "bob@x.test", "region": "n"},
		source.Record{"id": int64(2), "name": "Ann", "email": "ann@y.test", "region": "s"},
		source.Record{"id": int64(3), "name": "Ann", "email": "ann2@x.test", "region": "n"},
		source.Record{"id": int64(4), "name": "Cid", "email": "cid@y.test", "region": "s"},
	)
}

// customersBy is an option source over rows that keeps only the chosen region when the
// dependency is set; seen gets every OptionContext.
func customersBy(rows *memsource.Source, seen *[]source.OptionContext) *source.OptionSource {
	return source.Options(func(_ context.Context, oc source.OptionContext) (source.DataSource, error) {
		if seen != nil {
			*seen = append(*seen, oc)
		}
		if r, ok := oc.Depends["region"].(string); ok && r != "" {
			var kept []source.Record
			for _, row := range rows.Rows {
				if row["region"] == r {
					kept = append(kept, row)
				}
			}
			return &memsource.Source{Rows: kept}, nil
		}
		return rows, nil
	}, "name").Search("name", "email")
}

const optionsURL = "/admin/orders/_brume/form-options"

func remoteEnv() Env { return Env{Locale: zh, SubmitURL: "/admin/orders", OptionsURL: optionsURL} }

// remoteForm has a static region select and a customer select that depends on it.
func remoteForm(seen *[]source.OptionContext) *Form {
	f := New("訂單")
	f.Select("region", "地區").Options(Option{Value: "n", Label: "北"}, Option{Value: "s", Label: "南"})
	f.Select("customer_id", "客戶").Remote(customersBy(customerRows(), seen), map[string]string{"region": "region"}).Required()
	f.MultipleSelect("watchers", "關注").Remote(customersBy(customerRows(), nil), nil)
	f.Tags("labels", "標籤").Remote(customersBy(customerRows(), nil), nil)
	return f
}

func fieldDef(t *testing.T, page map[string]any, name string) string {
	t.Helper()
	nodes := page["form"].(map[string]any)["nodes"].([]any)
	for _, n := range nodes {
		b, err := json.Marshal(n)
		if err != nil {
			t.Fatal(err)
		}
		var probe struct {
			Field json.RawMessage `json:"field"`
		}
		_ = json.Unmarshal(b, &probe)
		var named struct{ Name string }
		_ = json.Unmarshal(probe.Field, &named)
		if named.Name == name {
			return string(probe.Field)
		}
	}
	t.Fatalf("no field %s", name)
	return ""
}

func TestRemoteSchema(t *testing.T) {
	pg, err := remoteForm(nil).Envelope(remoteEnv(), "create")
	if err != nil {
		t.Fatal(err)
	}
	assertPage(t, pg)
	got := fieldDef(t, pg, "customer_id")
	want := `{"remote":{"url":"/admin/orders/_brume/form-options?field=customer_id","dependsOn":{"region":{"scope":"root","path":"region"}}},` +
		`"rules":[{"rule":"required","message":"客戶 為必填。"}],"type":"select","name":"customer_id","label":"客戶","required":true}`
	if got != want {
		t.Errorf("customer_id\n got %s\nwant %s", got, want)
	}
	if got := fieldDef(t, pg, "watchers"); !strings.HasPrefix(got, `{"remote":{"url":"/admin/orders/_brume/form-options?field=watchers"},"defaultValue":[]`) || strings.Contains(got, `"options":`) {
		t.Errorf("watchers %s", got)
	}

	// Inside a section too.
	f := New("x")
	f.Section("s", func(f *Form) { f.Select("c", "C").Remote(customersBy(customerRows(), nil), nil) })
	if b, err := json.Marshal(mustEnvelope(t, f, remoteEnv())); err != nil || !strings.Contains(string(b), `"remote":{"url":"/admin/orders/_brume/form-options?field=c"}`) {
		t.Errorf("section: %s %v", b, err)
	}

	// The field path is rawurlencoded, after & when the URL has a query already.
	f = New("x")
	f.Select("c$1", "C").Remote(customersBy(customerRows(), nil), nil)
	env := remoteEnv()
	env.OptionsURL = "/o?a=1"
	pg, err = f.Envelope(env, "create")
	if err != nil {
		t.Fatal(err)
	}
	if got := fieldDef(t, pg, "c$1"); !strings.HasPrefix(got, `{"remote":{"url":"/o?a=1\u0026field=c%241"}`) {
		t.Errorf("escaped %s", got)
	}

	// Without an options URL the envelope cannot be made.
	env.OptionsURL = ""
	if _, err := f.Envelope(env, "create"); err == nil {
		t.Error("no OptionsURL: no error")
	}
}

func mustEnvelope(t *testing.T, f *Form, env Env) map[string]any {
	t.Helper()
	pg, err := f.Envelope(env, "create")
	if err != nil {
		t.Fatal(err)
	}
	assertPage(t, pg)
	return pg
}

func TestRemoteSelectHasNoInRule(t *testing.T) {
	f := remoteForm(nil)
	clean, verr := validate(t, f, remoteEnv(), `{"customer_id":"999","watchers":["7","8"],"labels":["new"]}`)
	wantErrors(t, verr, nil)
	if clean["customer_id"] != "999" {
		t.Errorf("clean %v", clean)
	}
	_, verr = validate(t, f, en(), `{"customer_id":5,"watchers":[1]}`)
	wantErrors(t, verr, map[string][]string{
		"customer_id": {"The 客戶 field must be a string."},
		"watchers.0":  {"The 關注 field must be a string."},
		"watchers":    {"The 關注 field must be an array."},
	})
}

func TestRemoteDeclarationPanics(t *testing.T) {
	src := customersBy(customerRows(), nil)
	for name, fn := range map[string]func(f *Form){
		"radio":         func(f *Form) { f.Radio("a", "").Remote(src, nil) },
		"checkbox":      func(f *Form) { f.Checkbox("a", "").Remote(src, nil) },
		"text":          func(f *Form) { f.Text("a", "").Remote(src, nil) },
		"nil source":    func(f *Form) { f.Select("a", "").Remote(nil, nil) },
		"options after": func(f *Form) { f.Select("a", "").Remote(src, nil).Options(Option{Value: "x", Label: "x"}) },
		"wildcard path": func(f *Form) { f.Select("a", "").Remote(src, map[string]string{"r": "rows.*.x"}) },
		"bad path":      func(f *Form) { f.Select("a", "").Remote(src, map[string]string{"r": "__proto__"}) },
		"empty name":    func(f *Form) { f.Select("a", "").Remote(src, map[string]string{"": "b"}) },
		"unknown target": func(f *Form) {
			f.Select("a", "").Remote(src, map[string]string{"r": "nope"})
			f.Envelope(remoteEnv(), "create")
		},
		"plain fields":     func(f *Form) { f.Select("a", "").Remote(src, nil); f.PlainFields(Env{}) },
		"plain fields tag": func(f *Form) { f.Tags("a", "").Remote(src, nil); f.PlainFields(Env{}) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			fn(New("x"))
		})
	}
}

// options calls RemoteOptions with the raw query.
func options(t *testing.T, f *Form, env Env, rawQuery string) (map[string]any, error) {
	t.Helper()
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	body, err := f.RemoteOptions(context.Background(), env, q)
	if err == nil {
		contract.Assert(t, body, "OptionsResponse")
	}
	return body, err
}

func TestFormOptionsStrictParams(t *testing.T) {
	const param, ctx = "Invalid options parameter.", "Invalid options context."
	long := strings.Repeat("x", 1001)
	bigDepends := url.QueryEscape(`{"region":"` + strings.Repeat("n", 65536) + `"}`)
	var hundredOne []string
	for i := 1; i <= 101; i++ {
		hundredOne = append(hundredOne, "value[]="+strconv.Itoa(i))
	}
	for _, c := range []struct{ query, key, msg string }{
		{"field=customer_id&page=0", "page", param},
		{"field=customer_id&page=1000000", "page", param},
		{"field=customer_id&page=01", "page", param},
		{"field=customer_id&page=", "page", param},
		{"field=customer_id&page[]=1", "page", param},
		{"field=customer_id&per_page=51", "per_page", param},
		{"field=customer_id&per_page=x", "per_page", param},
		{"field=customer_id&q=" + long, "q", param},
		{"field=customer_id&q[]=a", "q", param},
		{"field=customer_id&section=a", "section", param},
		{"field=customer_id&value=1", "value", param},
		{"field=customer_id&value[]=x", "value", param},
		{"field=customer_id&value[]=", "value", param},
		{"field=customer_id&value[]=1&value[]=01", "value", param},
		{"field=customer_id&value[a]=1", "value", param},
		{"field=customer_id&" + strings.Join(hundredOne, "&"), "value", param},
		{"field=labels&value[]=a&value[]=a", "value", param},
		{"field=customer_id&depends=" + bigDepends, "depends", ctx},
		{"field=customer_id&depends=nope", "depends", ctx},
		{"field=customer_id&depends=[]", "depends", ctx},
		{"field=customer_id&depends=" + url.QueryEscape(`{"other":"x"}`), "depends", ctx},
		{"field=customer_id&depends=" + url.QueryEscape(`{"region":5}`), "depends.region", ctx},
		{"field=customer_id&dependencyContexts=[]", "depends", ctx},
		{"field=customer_id&dependencyContexts=" + url.QueryEscape(`{"other":[]}`), "depends", ctx},
		{"field=customer_id&dependencyContexts=" + url.QueryEscape(`{"region":[{"path":"x","key":"a"}]}`), "rowContext", ctx},
		{"field=customer_id&rowContext=" + url.QueryEscape(`[{"path":"x","key":"a"}]`), "rowContext", ctx},
		{"field=customer_id&rowContext={}", "rowContext", ctx},
		{"field=customer_id&ancestorSources=" + url.QueryEscape(`[{"path":"x"}]`), "ancestorSources", ctx},
		{"field=customer_id&ancestorSources={}", "ancestorSources", ctx},
		// The context is read before the paging parameters.
		{"field=customer_id&page=0&depends=nope", "depends", ctx},
	} {
		t.Run(c.query[:min(len(c.query), 60)], func(t *testing.T) {
			_, err := options(t, remoteForm(nil), remoteEnv(), c.query)
			var verr *page.ValidationError
			if !errors.As(err, &verr) {
				t.Fatalf("err %v", err)
			}
			wantErrors(t, verr, map[string][]string{c.key: {c.msg}})
		})
	}
	for _, q := range []string{"", "field=nope", "field=region", "field[]=customer_id"} {
		if _, err := options(t, remoteForm(nil), remoteEnv(), q); !errors.Is(err, ErrUnknownOptionSource) {
			t.Errorf("%q: err %v", q, err)
		}
	}
	// The limits themselves pass.
	for _, q := range []string{
		"field=customer_id&page=999999&per_page=50&q=" + strings.Repeat("x", 1000),
		"field=customer_id&rowContext=[]&ancestorSources=[]&dependencyContexts=" + url.QueryEscape(`{"region":[]}`),
		"field=customer_id&depends={}&q=%20",
	} {
		if _, err := options(t, remoteForm(nil), remoteEnv(), q); err != nil {
			t.Errorf("%q: %v", q, err)
		}
	}
}

func TestFormOptionsSearchAndLookup(t *testing.T) {
	f := remoteForm(nil)
	item := func(v, l string) map[string]any { return map[string]any{"value": v, "label": l} }
	for _, c := range []struct {
		query string
		want  map[string]any
	}{
		{"field=customer_id", map[string]any{
			"data":       []any{item("2", "Ann"), item("3", "Ann"), item("1", "Bob"), item("4", "Cid")},
			"pagination": map[string]any{"page": 1, "perPage": 20, "hasMore": false}}},
		{"field=customer_id&per_page=1&page=2", map[string]any{
			"data":       []any{item("3", "Ann")},
			"pagination": map[string]any{"page": 2, "perPage": 1, "hasMore": true}}},
		// q is trimmed; the search fields are name and email.
		{"field=customer_id&q=%20Y.TEST%E3%80%80", map[string]any{
			"data":       []any{item("2", "Ann"), item("4", "Cid")},
			"pagination": map[string]any{"page": 1, "perPage": 20, "hasMore": false}}},
		// A lookup answers in the requested order, normalized, the missing left out.
		{"field=customer_id&value[]=4&value[]=9&value[]=01&q=zzz", map[string]any{
			"data":       []any{item("4", "Cid"), item("1", "Bob")},
			"pagination": map[string]any{"page": 1, "perPage": 3, "hasMore": false}}},
		{"field=watchers&value[]=3", map[string]any{
			"data":       []any{item("3", "Ann")},
			"pagination": map[string]any{"page": 1, "perPage": 1, "hasMore": false}}},
		// Tags keep a string no choice has as a literal.
		{"field=labels&value[]=1&value[]=new&value[]=01", map[string]any{
			"data":       []any{item("1", "Bob"), item("new", "new"), item("01", "01")},
			"pagination": map[string]any{"page": 1, "perPage": 3, "hasMore": false}}},
	} {
		got, err := options(t, f, remoteEnv(), c.query)
		if err != nil {
			t.Fatalf("%s: %v", c.query, err)
		}
		if !reflect.DeepEqual(plainJSON(t, got), plainJSON(t, c.want)) {
			t.Errorf("%s\n got %v\nwant %v", c.query, got, c.want)
		}
	}
}

// plainJSON is v through JSON, for comparing.
func plainJSON(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

func TestDependsValidated(t *testing.T) {
	var seen []source.OptionContext
	f := remoteForm(&seen)
	f.root().fields[0].Required()
	got, err := options(t, f, remoteEnv(), "field=customer_id&depends="+url.QueryEscape(`{"region":"n"}`))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got["data"].([]map[string]any)); n != 2 {
		t.Errorf("region n: %d choices", n)
	}
	if last := seen[len(seen)-1]; !reflect.DeepEqual(last.Depends, map[string]any{"region": "n"}) || last.Record != nil {
		t.Errorf("context %+v", last)
	}

	// The dependency's own rules, with "value" as the attribute.
	for raw, msg := range map[string]string{
		`{"region":"x"}`: i18n.T(zh, "validation.in", map[string]string{"attribute": "value"}),
		`{}`:             i18n.T(zh, "validation.required", map[string]string{"attribute": "value"}),
	} {
		_, err := options(t, f, remoteEnv(), "field=customer_id&depends="+url.QueryEscape(raw))
		var verr *page.ValidationError
		if !errors.As(err, &verr) {
			t.Fatalf("%s: err %v", raw, err)
		}
		wantErrors(t, verr, map[string][]string{"depends.region": {msg}})
	}

	// A dependency the user cannot edit reads the stored value, not the submitted one.
	seen = nil
	f = remoteForm(&seen).ForRecord(source.Record{"id": int64(7), "region": "s"})
	f.root().fields[0].ReadOnly()
	if _, err := options(t, f, remoteEnv(), "field=customer_id&depends="+url.QueryEscape(`{"region":"n"}`)); err != nil {
		t.Fatal(err)
	}
	if last := seen[len(seen)-1]; last.Depends["region"] != "s" || last.Record["id"] != int64(7) {
		t.Errorf("read-only dependency: %+v", last)
	}
}

func TestOptionsOrderKeepsSourceSort(t *testing.T) {
	cats := memsource.New(
		source.Record{"id": int64(1), "name": "家居", "path": "000002/", "depth": int64(0)},
		source.Record{"id": int64(2), "name": "服飾", "path": "000001/", "depth": int64(0)},
		source.Record{"id": int64(3), "name": "外套", "path": "000001/000003/", "depth": int64(1)},
		source.Record{"id": int64(4), "name": "上衣", "path": "000001/000004/", "depth": int64(1)},
	)
	src := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) { return cats, nil }, "name").
		Depth("depth").Sort(source.Order{Field: "path"})
	f := New("商品")
	f.Select("category_id", "分類").Remote(src, nil)
	got, err := options(t, f, remoteEnv(), "field=category_id")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"data":[{"depth":0,"label":"服飾","value":"2"},{"depth":1,"label":"外套","value":"3"},` +
		`{"depth":1,"label":"上衣","value":"4"},{"depth":0,"label":"家居","value":"1"}],"pagination":{"hasMore":false,"page":1,"perPage":20}}`
	if b, _ := json.Marshal(plainJSON(t, got)); string(b) != want {
		t.Errorf("\n got %s\nwant %s", b, want)
	}
}

func TestCheckEligibility(t *testing.T) {
	ctx := context.Background()
	check := func(f *Form, raw string) error {
		t.Helper()
		clean, verr := validate(t, f, remoteEnv(), raw)
		if verr != nil {
			t.Fatalf("validate %s: %v", raw, verr)
		}
		return f.CheckEligibility(ctx, remoteEnv(), clean)
	}
	for raw, want := range map[string]map[string][]string{
		`{"customer_id":"3","watchers":["1","2"],"labels":["anything"]}`: nil,
		`{"customer_id":"2","watchers":null}`:                            nil,
		`{"region":"n","customer_id":"1"}`:                               nil,
		`{"region":"s","customer_id":"1"}`:                               {"customer_id": {"Selection is not currently eligible."}},
		`{"customer_id":"9"}`:                                            {"customer_id": {"Selection is not currently eligible."}},
		`{"customer_id":"01"}`:                                           {"customer_id": {"Invalid relation graph."}},
		`{"customer_id":"x"}`:                                            {"customer_id": {"Invalid relation graph."}},
		`{"customer_id":"2","watchers":["1","1"]}`:                       {"watchers": {"Invalid relation graph."}},
		`{"customer_id":"2","watchers":["2","9"]}`:                       {"watchers": {"Selection is not currently eligible."}},
	} {
		err := check(remoteForm(nil), raw)
		var verr *page.ValidationError
		if want == nil {
			if err != nil {
				t.Errorf("%s: %v", raw, err)
			}
			continue
		}
		if !errors.As(err, &verr) {
			t.Fatalf("%s: err %v", raw, err)
		}
		wantErrors(t, verr, want)
	}

	// An inactive or read-only remote select is not checked.
	f := remoteForm(nil).ForRecord(source.Record{"id": int64(1), "customer_id": "99"})
	f.root().fields[1].ReadOnly()
	if err := f.CheckEligibility(ctx, remoteEnv(), map[string]any{"customer_id": "99"}); err != nil {
		t.Errorf("read-only: %v", err)
	}
	f = remoteForm(nil)
	f.root().fields[1].ShowWhen(Eq(Root("region"), "s"))
	if err := f.CheckEligibility(ctx, remoteEnv(), map[string]any{"region": "n", "customer_id": "99"}); err != nil {
		t.Errorf("inactive: %v", err)
	}
}
