package form

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// categoryTree is ShowcaseItem::CATEGORY_TREE (L:workbench/app/Models/ShowcaseItem.php:47-58).
func categoryTree() []map[string]any {
	return []map[string]any{
		{"id": 1, "name": "廚房用品", "parent_id": 0},
		{"id": 2, "name": "餐具", "parent_id": 1},
		{"id": 3, "name": "杯盤", "parent_id": 2},
		{"id": 4, "name": "刀叉匙", "parent_id": 2},
		{"id": 5, "name": "烹調器具", "parent_id": 1},
		{"id": 6, "name": "居家布品", "parent_id": 0},
		{"id": 7, "name": "桌巾與餐墊", "parent_id": 6},
		{"id": 8, "name": "抱枕與毯子", "parent_id": 6},
		{"id": 9, "name": "文具", "parent_id": 0},
		{"id": 10, "name": "燈具", "parent_id": 0},
	}
}

// categoryOptions is the options list Laravel emits for categoryTree.
const categoryOptions = `[{"value":"1","label":"廚房用品","depth":0},{"value":"2","label":"餐具","depth":1},` +
	`{"value":"3","label":"杯盤","depth":2},{"value":"4","label":"刀叉匙","depth":2},{"value":"5","label":"烹調器具","depth":1},` +
	`{"value":"6","label":"居家布品","depth":0},{"value":"7","label":"桌巾與餐墊","depth":1},{"value":"8","label":"抱枕與毯子","depth":1},` +
	`{"value":"9","label":"文具","depth":0},{"value":"10","label":"燈具","depth":0}]`

// chRows are StructuralChoiceFieldsTest's rows: A(A1, A2), B(B1).
func chRows() []map[string]any {
	return []map[string]any{
		{"id": 1, "name": "A", "parent_id": 0},
		{"id": 2, "name": "A1", "parent_id": 1},
		{"id": 3, "name": "A2", "parent_id": 1},
		{"id": 4, "name": "B", "parent_id": 0},
		{"id": 5, "name": "B1", "parent_id": 4},
	}
}

// chTree is a form with the chRows tree "perms" in mode, over rec (nil on create).
func chTree(mode string, rec source.Record) *Form {
	f := New("x").ForRecord(rec)
	t := f.Tree("perms", "Permissions").Nodes(chRows())
	switch mode {
	case "all":
		t.WithParents()
	case "independent":
		t.Independent()
	}
	return f
}

func TestTreeCanonicalFixture(t *testing.T) {
	raw, err := os.ReadFile("../testdata/laravel/tree-canonical.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name    string `json:"name"`
			Mode    string `json:"mode"`
			Options []struct {
				Value    string `json:"value"`
				Label    string `json:"label"`
				Depth    int    `json:"depth"`
				Disabled bool   `json:"disabled"`
			} `json:"options"`
			Value    []any    `json:"value"`
			Expected []string `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) != 38 {
		t.Fatalf("%d cases, want 38", len(fixture.Cases))
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			options := make([]treeOption, len(c.Options))
			for i, o := range c.Options {
				options[i] = treeOption{value: o.Value, label: o.Label, depth: o.Depth, disabled: o.Disabled}
			}
			if err := assertTreeOptions(options); err != nil {
				t.Fatal(err)
			}
			got := treeCanonical(options, c.Value, c.Mode)
			if !reflect.DeepEqual(got, c.Expected) && !(len(got) == 0 && len(c.Expected) == 0) {
				t.Errorf("got %q, want %q", got, c.Expected)
			}
		})
	}
}

func TestTreeOptions(t *testing.T) {
	t.Run("category tree", func(t *testing.T) {
		// GridShowcaseController.php:223.
		fld := New("x").Tree("related_categories", "相關分類").Nodes(categoryTree()).Expand(false)
		got := fieldJSON(t, fld)
		want := `{"defaultValue":[],"type":"tree","name":"related_categories","label":"相關分類","mode":"leaves","expanded":false,"options":` + categoryOptions + `}`
		if got != want {
			t.Errorf("\n got %s\nwant %s", got, want)
		}
		contract.Assert(t, json.RawMessage(got), "FieldDef")
	})

	t.Run("settings and modes", func(t *testing.T) {
		f := New("x")
		f.Tree("perms", "Permissions").Nodes(chRows()).Help("Pick").Required()
		f.Tree("all", "All").Nodes(chRows()).WithParents().Expand(false).ReadOnly()
		f.Tree("solo", "Solo").Nodes(chRows()).Independent()
		opts := `[{"value":"1","label":"A","depth":0},{"value":"2","label":"A1","depth":1},{"value":"3","label":"A2","depth":1},{"value":"4","label":"B","depth":0},{"value":"5","label":"B1","depth":1}]`
		for i, want := range []string{
			`{"defaultValue":[],"rules":[{"rule":"required","message":"Permissions 為必填。"}],"type":"tree","name":"perms","label":"Permissions","mode":"leaves","expanded":true,"help":"Pick","required":true,"options":` + opts + `}`,
			`{"defaultValue":[],"type":"tree","name":"all","label":"All","mode":"all","expanded":false,"readOnly":true,"options":` + opts + `}`,
			`{"defaultValue":[],"type":"tree","name":"solo","label":"Solo","mode":"independent","expanded":true,"options":` + opts + `}`,
		} {
			if got := fieldJSON(t, f.fields[i]); got != want {
				t.Errorf("\n got %s\nwant %s", got, want)
			}
		}
		page, err := f.Envelope(Env{Locale: zh, SubmitURL: "/x"}, "create")
		if err != nil {
			t.Fatal(err)
		}
		assertPage(t, page)
		if !f.fields[0].isLong() || !f.fields[0].isStructural() {
			t.Error("a tree is a long structural field")
		}
		if got := f.fields[0].impliedRules(); !reflect.DeepEqual(got, []ruleSpec{{name: "required"}, {name: "array"}, {name: "list"}}) {
			t.Errorf("rules %v", got)
		}
	})

	optionsOf := func(t *testing.T, fld *Field) string {
		t.Helper()
		opts, err := fld.treeOptions()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(opts)
		return string(b)
	}

	t.Run("columns", func(t *testing.T) {
		fld := New("x").Tree("t", "T").Nodes([]map[string]any{
			{"code": "x", "label": "X", "up": nil},
			{"code": "y", "label": "Y", "up": "x", "off": true},
			{"code": "z", "label": "Z", "up": "y"},
		}).IDColumn("code").TitleColumn("label").ParentColumn("up").RootParentID(nil).DisabledColumn("off")
		want := `[{"value":"x","label":"X","depth":0},{"value":"y","label":"Y","depth":1,"disabled":true},{"value":"z","label":"Z","depth":2}]`
		if got := optionsOf(t, fld); got != want {
			t.Errorf("got %s", got)
		}
		// Dotted columns read nested maps (data_get).
		fld = New("x").Tree("t", "T").Nodes([]map[string]any{
			{"k": map[string]any{"id": "a"}, "n": map[string]any{"t": "A"}},
			{"k": map[string]any{"id": "b"}, "n": map[string]any{"t": "B"}, "p": map[string]any{"id": "a"}},
		}).IDColumn("k.id").TitleColumn("n.t").ParentColumn("p.id")
		if got := optionsOf(t, fld); got != `[{"value":"a","label":"A","depth":0},{"value":"b","label":"B","depth":1}]` {
			t.Errorf("dotted: %s", got)
		}
	})

	t.Run("roots and order", func(t *testing.T) {
		fld := New("x").Tree("t", "T").Nodes([]map[string]any{
			{"id": "c", "name": "C", "parent_id": "a"},
			{"id": "a", "name": "A", "parent_id": nil},
			{"id": "b", "name": "B", "parent_id": ""},
			{"id": "d", "name": "D", "parent_id": "a"},
			{"id": "e", "name": "E", "parent_id": 0},
			{"id": "", "name": "skipped", "parent_id": 0},
			{"name": "no id"},
		})
		if got := optionsOf(t, fld); got != `[{"value":"a","label":"A","depth":0},{"value":"c","label":"C","depth":1},{"value":"d","label":"D","depth":1},{"value":"b","label":"B","depth":0},{"value":"e","label":"E","depth":0}]` {
			t.Errorf("got %s", got)
		}
		// Orphans are roots, with their children below them.
		fld = New("x").Tree("t", "T").Nodes([]map[string]any{
			{"id": 1, "name": "A", "parent_id": 0},
			{"id": 2, "name": "Lost", "parent_id": 99},
			{"id": 3, "name": "Child of lost", "parent_id": 2},
		})
		if got := optionsOf(t, fld); got != `[{"value":"1","label":"A","depth":0},{"value":"2","label":"Lost","depth":0},{"value":"3","label":"Child of lost","depth":1}]` {
			t.Errorf("orphans %s", got)
		}
	})

	t.Run("refused rows answer 500", func(t *testing.T) {
		seq := func(n int, parent func(i int) int) []map[string]any {
			rows := make([]map[string]any, n)
			for i := range rows {
				rows[i] = map[string]any{"id": i + 1, "name": "n", "parent_id": parent(i + 1)}
			}
			return rows
		}
		for name, c := range map[string]struct {
			rows []map[string]any
			want string
		}{
			"two nodes": {[]map[string]any{{"id": 1, "name": "a", "parent_id": 2}, {"id": 2, "name": "b", "parent_id": 1}, {"id": 3, "name": "c", "parent_id": 0}},
				"Tree rows form a cycle: 1, 2"},
			"self parent": {[]map[string]any{{"id": 7, "name": "a", "parent_id": 7}}, "Tree rows form a cycle: 7"},
			"three under a root": {[]map[string]any{{"id": 1, "name": "r", "parent_id": 0}, {"id": "x", "name": "a", "parent_id": "z"}, {"id": "y", "name": "b", "parent_id": "x"}, {"id": "z", "name": "c", "parent_id": "y"}},
				"Tree rows form a cycle: x, z, y"},
			"duplicate id":  {[]map[string]any{{"id": 1, "name": "a", "parent_id": 0}, {"id": "1", "name": "b", "parent_id": 0}}, "Duplicate tree node id: 1"},
			"2001 nodes":    {seq(2001, func(int) int { return 0 }), "A tree holds at most 2000 nodes."},
			"depth 21":      {seq(22, func(i int) int { return i - 1 }), "Tree node 21 needs a string value and a depth from 0 to 20."},
			"non-scalar id": {[]map[string]any{{"id": []any{1}, "name": "a"}}, "Tree ids must be strings or numbers."},
		} {
			t.Run(name, func(t *testing.T) {
				f := New("x")
				f.Tree("t", "T").Nodes(c.rows)
				_, err := f.Envelope(Env{SubmitURL: "/x"}, "create")
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Errorf("envelope error %v, want %q", err, c.want)
				}
				g := New("x")
				g.Tree("t", "T").Nodes(c.rows)
				_, err = g.ValidateSave(context.Background(), Env{}, map[string]any{"t": []any{}})
				var verr interface{ Order() []string }
				if err == nil || errors.As(err, &verr) || !strings.Contains(err.Error(), c.want) {
					t.Errorf("validate error %v, want %q", err, c.want)
				}
			})
		}
	})

	t.Run("2000 nodes and depth 20", func(t *testing.T) {
		wide := make([]map[string]any, 2000)
		deep := make([]map[string]any, 21)
		for i := range wide {
			wide[i] = map[string]any{"id": i + 1, "name": "n", "parent_id": 0}
		}
		for i := range deep {
			deep[i] = map[string]any{"id": i + 1, "name": "n", "parent_id": i}
		}
		w, err := New("x").Tree("t", "T").Nodes(wide).treeOptions()
		if err != nil || len(w) != 2000 {
			t.Errorf("wide: %d %v", len(w), err)
		}
		d, err := New("x").Tree("u", "U").Nodes(deep).treeOptions()
		if err != nil || d[len(d)-1].depth != 20 {
			t.Errorf("deep: %v", err)
		}
	})

	t.Run("option list invariants", func(t *testing.T) {
		o := func(v string, depth int) treeOption { return treeOption{value: v, label: v, depth: depth} }
		deep := make([]treeOption, 22)
		wide := make([]treeOption, 2001)
		for i := range deep {
			deep[i] = o("n"+strconv.Itoa(i), i)
		}
		for i := range wide {
			wide[i] = o("n"+strconv.Itoa(i), 0)
		}
		for name, opts := range map[string][]treeOption{
			"first depth not 0": {o("a", 1)},
			"step of 2":         {o("a", 0), o("b", 2)},
			"depth 21":          deep,
			"negative depth":    {o("a", 0), o("b", -1)},
			"duplicate value":   {o("a", 0), o("a", 0)},
			"2001 options":      wide,
		} {
			if assertTreeOptions(opts) == nil {
				t.Errorf("%s accepted", name)
			}
		}
		if err := assertTreeOptions(nil); err != nil {
			t.Error(err)
		}
		if err := assertTreeOptions([]treeOption{o("a", 0), o("b", 1), o("c", 0)}); err != nil {
			t.Error(err)
		}
	})

	t.Run("NodesFunc runs once per request", func(t *testing.T) {
		calls := 0
		var seen context.Context
		type ctxKey struct{}
		ctx := context.WithValue(context.Background(), ctxKey{}, "req")
		f := New("x").ForRecord(source.Record{"id": 1, "perms": `["1"]`})
		f.Tree("perms", "P").NodesFunc(func(ctx context.Context) ([]map[string]any, error) {
			calls++
			seen = ctx
			return chRows(), nil
		})
		if calls != 0 {
			t.Fatal("called while declaring")
		}
		page, err := f.Envelope(Env{SubmitURL: "/x", Context: ctx}, "edit")
		if err != nil {
			t.Fatal(err)
		}
		if got := page["values"].(map[string]any)["perms"]; !reflect.DeepEqual(got, []string{"2", "3"}) {
			t.Errorf("values %#v", got)
		}
		if _, err := f.ValidateSave(context.Background(), Env{}, map[string]any{"perms": []any{"4"}}); err != nil {
			t.Fatal(err)
		}
		if calls != 1 || seen.Value(ctxKey{}) != "req" {
			t.Errorf("calls %d, ctx %v", calls, seen)
		}
		// Validation alone passes its own context.
		seen = nil
		g := New("x")
		g.Tree("perms", "P").NodesFunc(func(ctx context.Context) ([]map[string]any, error) {
			seen = ctx
			return chRows(), nil
		})
		if _, err := g.Validate(ctx, Env{}, map[string]any{"perms": []any{"2"}}); err != nil || seen == nil || seen.Value(ctxKey{}) != "req" {
			t.Errorf("validate: %v", err)
		}
	})

	t.Run("NodesFunc error answers 500", func(t *testing.T) {
		boom := errors.New("db down")
		calls := 0
		f := New("x")
		f.Tree("t", "T").NodesFunc(func(context.Context) ([]map[string]any, error) {
			calls++
			return nil, boom
		})
		if _, err := f.Envelope(Env{SubmitURL: "/x"}, "create"); !errors.Is(err, boom) {
			t.Errorf("envelope %v", err)
		}
		if _, err := f.ValidateSave(context.Background(), Env{}, map[string]any{}); !errors.Is(err, boom) {
			t.Errorf("validate %v", err)
		}
		if calls != 1 {
			t.Errorf("calls %d", calls)
		}
	})
}

func TestTreeDeclarationPanics(t *testing.T) {
	for name, c := range map[string]struct {
		fn   func(f *Form)
		want string
	}{
		"minLength":        {func(f *Form) { f.Tree("t", "").MinLength(1) }, "brume: A tree has no minimum length."},
		"maxLength":        {func(f *Form) { f.Tree("t", "").MaxLength(1) }, "brume: A tree has no maximum length."},
		"column":           {func(f *Form) { f.Tree("t", "").IDColumn("1id") }, "brume: Tree columns must be attribute names."},
		"disabled column":  {func(f *Form) { f.Tree("t", "").DisabledColumn("off flag") }, "brume: Tree columns must be attribute names."},
		"root parent":      {func(f *Form) { f.Tree("t", "").RootParentID(1.5) }, "brume: RootParentID takes a string, an integer or nil."},
		"nodes on a text":  {func(f *Form) { f.Text("t", "").Nodes(nil) }, "brume: Nodes does not apply to a text field (t)"},
		"nodes func nil":   {func(f *Form) { f.Tree("t", "").NodesFunc(nil) }, "brume: NodesFunc needs a func"},
		"mode on a select": {func(f *Form) { f.Select("s", "").WithParents() }, "brume: WithParents does not apply to a select field (s)"},
		"eq on tree": {func(f *Form) {
			f.Tree("t", "").Nodes(chRows())
			f.Text("x", "").ShowWhen(Eq(Root("t"), "1"))
			f.Envelope(Env{SubmitURL: "/x"}, "create")
		}, "brume: Only an empty condition can test a tree field: t"},
		"plain fields": {func(f *Form) {
			f.Tree("t", "").Nodes(chRows())
			f.PlainFields(Env{})
		}, "brume: action and quick-create forms take flat fields only (no layout, upload, listbox, keyValue, list, dotted name, remote options, ExcludeSelectedIn, relation picker or repeater)"},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != c.want {
					t.Errorf("panic %v, want %q", r, c.want)
				}
			}()
			c.fn(New("x"))
		})
	}
}

func TestTreeValues(t *testing.T) {
	showcase := func(rec source.Record) *Form {
		f := New("商品").ForRecord(rec)
		f.Text("title", "名稱")
		f.Tree("related_categories", "相關分類").Nodes(categoryTree()).Expand(false)
		return f
	}

	t.Run("saved canonical", func(t *testing.T) {
		for in, want := range map[string]string{
			`["2"]`:                 `["3","4"]`,
			`["10","3","1","6"]`:    `["3","4","5","7","8","10"]`,
			`[]`:                    `[]`,
			`null`:                  `[]`,
			`["9","9","4","3"]`:     `["3","4","9"]`,
			`["1","2","5","3","4"]`: `["3","4","5"]`,
		} {
			out := fillSave(t, showcase(nil), zhTW(), `{"title":"a","related_categories":`+in+`}`)
			if out["related_categories"] != want {
				t.Errorf("%s wrote %#v, want %s", in, out["related_categories"], want)
			}
		}
	})

	t.Run("unknown id refused on the tree only", func(t *testing.T) {
		_, verr := validateSave(t, showcase(nil), zhTW(), `{"title":"a","related_categories":["99"]}`)
		wantErrors(t, verr, map[string][]string{"related_categories": {"只能選擇樹中的項目"}})
		_, verr = validateSave(t, showcase(nil), en(), `{"related_categories":["3","ghost"]}`)
		wantErrors(t, verr, map[string][]string{"related_categories": {"Choose only items from the tree"}})
		zhCN := Env{Locale: "zh_CN"}
		_, verr = validateSave(t, showcase(nil), zhCN, `{"related_categories":["ghost"]}`)
		wantErrors(t, verr, map[string][]string{"related_categories": {"只能选择树中的项目"}})
	})

	t.Run("unknown id before required, in every mode", func(t *testing.T) {
		for _, mode := range []string{"leaves", "all", "independent"} {
			_, verr := validate(t, chTree(mode, nil), en(), `{"perms":["1","ghost"]}`)
			wantErrors(t, verr, map[string][]string{"perms": {"Choose only items from the tree"}})
		}
		f := New("x")
		f.Tree("perms", "P").Nodes(chRows()).Required()
		_, verr := validate(t, f, en(), `{"perms":["ghost"]}`)
		wantErrors(t, verr, map[string][]string{"perms": {"Choose only items from the tree"}})
		for _, empty := range []string{`null`, `[]`} {
			_, verr = validate(t, f, en(), `{"perms":`+empty+`}`)
			if verr == nil || len(verr.Errors["perms"]) != 1 || verr.Errors["perms"][0] == "Choose only items from the tree" {
				t.Errorf("%s: %v", empty, verr)
			}
		}
		if _, verr := validate(t, f, en(), `{"perms":["2"]}`); verr != nil {
			t.Error(verr.Errors)
		}
		for _, empty := range []string{`null`, `[]`} {
			if _, verr := validate(t, chTree("leaves", nil), en(), `{"perms":`+empty+`}`); verr != nil {
				t.Errorf("%s: %v", empty, verr.Errors)
			}
		}
	})

	t.Run("wrong shapes", func(t *testing.T) {
		for _, body := range []string{`"1,2"`, `5`, `{"a":"1"}`, `[1,2]`, `[["1"]]`, `{"x":"1"}`, `[null]`} {
			_, verr := validate(t, chTree("leaves", nil), zhTW(), `{"perms":`+body+`}`)
			// Only the field's own key, with validation.array among its messages (as keyValue and list).
			if verr == nil || !reflect.DeepEqual(verr.Order(), []string{"perms"}) || !slices.Contains(verr.Errors["perms"], "Permissions 必須是陣列。") {
				t.Errorf("%s: %v", body, verr)
			}
		}
	})

	t.Run("modes", func(t *testing.T) {
		for _, c := range []struct{ mode, in, want string }{
			{"leaves", `["4","1"]`, `["2","3","5"]`},
			{"leaves", `["5","3"]`, `["3","5"]`},
			{"all", `["2","3","5"]`, `["1","2","3","4","5"]`},
			{"all", `["4"]`, `["4","5"]`},
			{"all", `["2","3"]`, `["1","2","3"]`},
			{"independent", `["5","1","5"]`, `["1","5"]`},
		} {
			if out := fillSave(t, chTree(c.mode, nil), en(), `{"perms":`+c.in+`}`); out["perms"] != c.want {
				t.Errorf("%s %s wrote %#v, want %s", c.mode, c.in, out["perms"], c.want)
			}
		}
	})

	t.Run("stored values read canonical", func(t *testing.T) {
		for _, c := range []struct {
			name, mode string
			stored     any
			want       []string
		}{
			{"leaves: stored parent id", "leaves", []any{"1"}, []string{"2", "3"}},
			{"leaves: a vanished id", "leaves", []any{"2", "gone"}, []string{"2"}},
			{"leaves: only vanished ids", "leaves", []any{"gone"}, []string{}},
			{"leaves: unordered", "leaves", []any{"5", "2"}, []string{"2", "5"}},
			{"all: parents added", "all", []any{"2", "3"}, []string{"1", "2", "3"}},
			{"all: a parent id expands", "all", []any{"4"}, []string{"4", "5"}},
			{"independent: kept as is", "independent", []any{"5", "1", "gone"}, []string{"1", "5"}},
			{"integer ids become strings", "leaves", []any{2, int64(5)}, []string{"2", "5"}},
			{"null", "leaves", nil, []string{}},
			{"comma", "leaves", "3,5", []string{"3", "5"}},
			{"comma with spaces and blanks", "leaves", " 3 , ,5,", []string{"3", "5"}},
			{"comma with a parent", "leaves", "4", []string{"5"}},
			{"json list", "leaves", `["2","3"]`, []string{"2", "3"}},
			{"json ints", "leaves", `[2,3]`, []string{"2", "3"}},
			{"json bytes", "leaves", []byte(`["3","5"]`), []string{"3", "5"}},
			{"strings", "leaves", []string{"5"}, []string{"5"}},
			{"decoded numbers", "leaves", []any{float64(2), json.Number("5"), 2.5, true}, []string{"2", "5"}},
			{"empty", "leaves", "", []string{}},
		} {
			t.Run(c.name, func(t *testing.T) {
				f := chTree(c.mode, source.Record{"id": 1, "perms": c.stored})
				page, err := f.Envelope(Env{SubmitURL: "/x"}, "edit")
				if err != nil {
					t.Fatal(err)
				}
				assertPage(t, page)
				if got := page["values"].(map[string]any)["perms"]; !reflect.DeepEqual(got, c.want) {
					t.Errorf("got %#v, want %#v", got, c.want)
				}
			})
		}
		// The showcase: "3,4" (Dcat) reads as ['3','4'].
		page, err := showcase(source.Record{"id": 1, "related_categories": "3,4"}).Envelope(Env{SubmitURL: "/x"}, "edit")
		if err != nil {
			t.Fatal(err)
		}
		if got := page["values"].(map[string]any)["related_categories"]; !reflect.DeepEqual(got, []string{"3", "4"}) {
			t.Errorf("showcase %#v", got)
		}
	})

	t.Run("a node whose children were removed is a leaf", func(t *testing.T) {
		f := New("x").ForRecord(source.Record{"id": 1, "perms": `["1"]`})
		f.Tree("perms", "P").Nodes([]map[string]any{{"id": 1, "name": "A", "parent_id": 0}})
		page, err := f.Envelope(Env{SubmitURL: "/x"}, "edit")
		if err != nil {
			t.Fatal(err)
		}
		if got := page["values"].(map[string]any)["perms"]; !reflect.DeepEqual(got, []string{"1"}) {
			t.Errorf("got %#v", got)
		}
	})

	t.Run("a hidden tree is ignored", func(t *testing.T) {
		rec := source.Record{"id": 1, "title": "off", "perms": `["2"]`}
		form := func() *Form {
			f := New("x").ForRecord(rec)
			f.Text("title", "")
			f.Tree("perms", "P").Nodes(chRows()).Required().ShowWhen(Eq(Root("title"), "on"))
			return f
		}
		for _, body := range []string{`{"title":"off","perms":["ghost"]}`, `{"title":"off","perms":["5"]}`} {
			if out := fillSave(t, form(), en(), body); out["perms"] != nil {
				t.Errorf("%s wrote %#v", body, out["perms"])
			}
		}
		_, verr := validateSave(t, form(), en(), `{"title":"on","perms":[]}`)
		if verr == nil || verr.Errors["perms"] == nil {
			t.Errorf("shown tree not required: %v", verr)
		}
	})

	t.Run("empty condition reads the canonical value", func(t *testing.T) {
		f := New("x")
		f.Tree("perms", "P").Nodes([]map[string]any{{"id": 1, "name": "A", "parent_id": 0, "off": true}, {"id": 2, "name": "A1", "parent_id": 1}}).DisabledColumn("off")
		f.Text("why", "Why").Required().ShowWhen(Empty(Root("perms")))
		// "1" is a disabled parent: it expands to nothing, so the tree is empty.
		for body, shown := range map[string]bool{`{}`: true, `{"perms":["1"]}`: true, `{"perms":["2"]}`: false} {
			_, verr := validate(t, f, en(), body)
			if got := verr != nil && verr.Errors["why"] != nil; got != shown {
				t.Errorf("%s: shown %v", body, got)
			}
		}
	})

	t.Run("in repeater rows", func(t *testing.T) {
		declare := func(f *Form) {
			f.Repeater("blocks", "Blocks", func(r *Form) {
				r.Text("name", "")
				r.Tree("perms", "P").Nodes(chRows())
				r.Tree("all", "All").Nodes(chRows()).WithParents()
			})
		}
		f := New("x").ForRecord(source.Record{"id": 1})
		declare(f)
		out := fillSave(t, f, rowEnv(), `{"blocks":[`+
			`{"_brume":{"key":"a"},"name":"one","perms":["1"],"all":["2","3"]},`+
			`{"_brume":{"key":"b"},"name":"two","perms":[],"all":[]}]}`)
		want := `[{"_brume":{"key":"a"},"name":"one","perms":["2","3"],"all":["1","2","3"]},{"_brume":{"key":"b"},"name":"two","perms":[],"all":[]}]`
		if out["blocks"] != want {
			t.Errorf("wrote %v\nwant  %s", out["blocks"], want)
		}
		g := New("x").ForRecord(source.Record{"id": 1, "blocks": want})
		declare(g)
		page, err := g.Envelope(Env{SubmitURL: "/x", RecordKey: "1"}, "edit")
		if err != nil {
			t.Fatal(err)
		}
		assertPage(t, page)
		rows := page["values"].(map[string]any)["blocks"].([]any)
		if got := rows[0].(*obj).vals["perms"]; !reflect.DeepEqual(got, []string{"2", "3"}) {
			t.Errorf("row perms %#v", got)
		}
		_, verr := validateSave(t, g, en(), `{"blocks":[{"_brume":{"key":"a"},"name":"one","perms":["ghost"],"all":[]}]}`)
		wantErrors(t, verr, map[string][]string{"blocks.0.perms": {"Choose only items from the tree"}})
	})

	t.Run("in embeds", func(t *testing.T) {
		declare := func(f *Form) {
			f.Embeds("meta", "Meta", func(e *Form) {
				e.Tree("cats", "Cats").Nodes(categoryTree())
			})
		}
		f := New("x").ForRecord(source.Record{"id": 1, "meta": `{"color":"teal","cats":"6"}`})
		declare(f)
		page, err := f.Envelope(Env{SubmitURL: "/x"}, "edit")
		if err != nil {
			t.Fatal(err)
		}
		assertPage(t, page)
		meta := page["values"].(map[string]any)["meta"].(map[string]any)
		if !reflect.DeepEqual(meta["cats"], []string{"7", "8"}) {
			t.Errorf("meta %#v", meta)
		}
		out := fillSave(t, f, en(), `{"meta":{"cats":["2"]}}`)
		if out["meta"] != `{"color":"teal","cats":["3","4"]}` {
			t.Errorf("wrote %#v", out["meta"])
		}
		_, verr := validateSave(t, f, en(), `{"meta":{"cats":["99"]}}`)
		wantErrors(t, verr, map[string][]string{"meta.cats": {"Choose only items from the tree"}})
	})
}

// A tree's nodes load when the request first needs them (G5a-R5): a remote select that does not
// read the tree, or an unknown field, never calls NodesFunc; when it is needed, its failure is
// the request's error, and it is called at most once.
func TestTreeNodesLazy(t *testing.T) {
	boom := errors.New("db down")
	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "req")
	build := func(calls *int, fail bool) *Form {
		f := New("訂單")
		f.Select("region", "地區").Options(Option{Value: "n", Label: "北"}, Option{Value: "s", Label: "南"})
		f.Select("customer_id", "客戶").Remote(customersBy(customerRows(), nil), map[string]string{"region": "region"})
		f.Tree("perms", "P").NodesFunc(func(c context.Context) ([]map[string]any, error) {
			*calls++
			if c.Value(ctxKey{}) != "req" {
				t.Errorf("ctx %v", c)
			}
			if fail {
				return nil, boom
			}
			return chRows(), nil
		})
		return f
	}
	q := func(s string) map[string][]string {
		v, _ := url.ParseQuery(s)
		return v
	}

	calls := 0
	f := build(&calls, true)
	if _, err := f.RemoteOptions(ctx, remoteEnv(), q("field=nope")); !errors.Is(err, ErrUnknownOptionSource) {
		t.Errorf("unknown field: %v", err)
	}
	if _, err := f.RemoteOptions(ctx, remoteEnv(), q("field=customer_id")); err != nil {
		t.Errorf("remote select: %v", err)
	}
	if calls != 0 {
		t.Errorf("NodesFunc called %d times for options", calls)
	}
	if _, err := f.Validate(ctx, remoteEnv(), map[string]any{"region": "n"}); err != nil {
		t.Errorf("validate without the tree: %v", err)
	}
	if calls != 0 {
		t.Errorf("NodesFunc called %d times for a validation without the tree", calls)
	}
	if _, err := f.Validate(ctx, remoteEnv(), map[string]any{"perms": []any{"2"}}); !errors.Is(err, boom) {
		t.Errorf("validate with the tree: %v", err)
	}
	if _, err := f.Envelope(Env{SubmitURL: "/x", Context: ctx}, "create"); !errors.Is(err, boom) {
		t.Errorf("envelope: %v", err)
	}
	if calls != 1 {
		t.Errorf("calls %d", calls)
	}

	// A tree a condition reads is needed: its failure is the request's error, not a 422.
	calls = 0
	g := build(&calls, true)
	g.Text("note", "N").ShowWhen(Not(Empty(Root("perms"))))
	if _, err := g.ValidateSave(ctx, remoteEnv(), map[string]any{"note": "x"}); !errors.Is(err, boom) {
		t.Errorf("condition: %v", err)
	}

	// Saving a tree value loads it once, Fill included.
	calls = 0
	h := build(&calls, false).ForRecord(source.Record{"id": 1, "perms": `["2"]`})
	clean, err := h.ValidateSave(ctx, remoteEnv(), map[string]any{"perms": []any{"1"}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := h.Fill(clean)
	if err != nil || out["perms"] != `["2","3"]` {
		t.Errorf("fill %v %v", out, err)
	}
	if calls != 1 {
		t.Errorf("calls %d", calls)
	}
}

// A host DataSource may hand a tree any slice of ids: strings, integers of any width (finding 6).
func TestTreeValueSlices(t *testing.T) {
	for _, stored := range []any{
		[]any{2, "3"}, []string{"2", "3"}, []int{2, 3}, []int64{2, 3}, []int32{2, 3},
		[]uint{2, 3}, []uint64{2, 3}, []uint16{2, 3}, []byte(`[2,"3"]`),
	} {
		f := chTree("independent", source.Record{"id": 1, "perms": stored})
		page, err := f.Envelope(Env{SubmitURL: "/x"}, "edit")
		if err != nil {
			t.Fatal(err)
		}
		if got := page["values"].(map[string]any)["perms"]; !reflect.DeepEqual(got, []string{"2", "3"}) {
			t.Errorf("%T: %#v", stored, got)
		}
	}
}

// The read-only remote tree (UI alpha.53) asks for page 1 without a page parameter, then
// ?page=2, 3, … until every selected id has a label or hasMore is false (50 pages at most).
// Each page holds whole branches, so walking them yields every node exactly once.
func TestTreePageWalksEveryBranch(t *testing.T) {
	for _, size := range []int{1, 2, 3, 100} {
		seen := []string{}
		pages := 0
		for page := 0; ; page++ { // 0 is the absent parameter: Atoi("") on the host
			if page == 1 {
				continue
			}
			if pages++; pages > 50 {
				t.Fatalf("size %d: more than 50 pages", size)
			}
			out, err := New("Categories").Tree("categories", "分類").Nodes(categoryTree()).TreePage(context.Background(), "", page, size)
			if err != nil {
				t.Fatal(err)
			}
			opts := out["options"].([]treeOption)
			if len(opts) == 0 || opts[0].depth != 0 {
				t.Fatalf("size %d page %d: a page starts at a top-level node: %+v", size, page, opts)
			}
			for _, o := range opts {
				seen = append(seen, o.value)
			}
			if more, ok := out["hasMore"].(bool); !ok {
				t.Fatalf("size %d page %d: hasMore is %T", size, page, out["hasMore"])
			} else if !more {
				break
			}
		}
		if want := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}; !slices.Equal(seen, want) {
			t.Errorf("size %d: walked %v, want %v", size, seen, want)
		}
	}
	// Past the end: an empty page that ends the walk.
	out, err := New("Categories").Tree("categories", "分類").Nodes(categoryTree()).TreePage(context.Background(), "", 9, 2)
	if err != nil || len(out["options"].([]treeOption)) != 0 || out["hasMore"] != false {
		t.Errorf("past the end: %+v %v", out, err)
	}
}
