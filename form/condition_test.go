package form

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
)

func TestConditionShapes(t *testing.T) {
	kind := Root("kind")
	cases := map[string]Condition{
		`{"op":"eq","field":{"scope":"root","path":"kind"},"value":"company"}`:                        Eq(kind, "company"),
		`{"op":"ne","field":{"scope":"root","path":"kind"},"value":null}`:                             Ne(kind, nil),
		`{"op":"in","field":{"scope":"root","path":"kind"},"values":["a",2]}`:                         In(kind, "a", 2),
		`{"op":"empty","field":{"scope":"root","path":"kind"}}`:                                       Empty(kind),
		`{"op":"all","conditions":[{"op":"empty","field":{"scope":"root","path":"kind"}}]}`:           All(Empty(kind)),
		`{"op":"any","conditions":[]}`:                                                                Any(),
		`{"op":"not","condition":{"op":"eq","field":{"scope":"root","path":"meta.on"},"value":true}}`: Not(Eq(Root("meta.on"), true)),
	}
	for want, c := range cases {
		b, err := json.Marshal(c)
		if err != nil || string(b) != want {
			t.Errorf("got %s (%v), want %s", b, err, want)
		}
		contract.Assert(t, json.RawMessage(b), "Condition")
	}
}

func TestConditionPathRules(t *testing.T) {
	for _, bad := range []string{"", "a..b", "__proto__", "a.constructor", "_brume", "1a", "*", "a b"} {
		func() {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(r.(string), "Invalid condition path.") {
					t.Errorf("Root(%q): %v", bad, r)
				}
			}()
			Root(bad)
		}()
	}
	for _, good := range []string{"a", "a.0", "__protox", "$x-1", "_brumey"} {
		Root(good)
	}
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), "Conditions require scalar paths.") {
			t.Errorf("wildcard: %v", r)
		}
	}()
	Eq(Root("items.*"), 1)
}

func TestConditionsEnvelope(t *testing.T) {
	f := New("商品")
	f.Switch("is_preorder", "預購商品")
	f.Select("kind", "種類").Options(Option{Value: "company", Label: "公司"}, Option{Value: "person", Label: "個人"})
	preorder := Eq(Root("is_preorder"), true)
	company := Eq(Root("kind"), "company")
	f.Datetime("ships_at", "預計出貨時間").Required().ShowWhen(preorder)
	f.Section("公司資料", func(f *Form) {
		f.Text("tax_id", "統編")
		f.Text("title", "抬頭").ShowWhen(company)              // the same term: kept once, unwrapped
		f.Text("contact", "聯絡人").ShowWhen(preorder)          // All(section, own)
		f.Text("fax", "傳真").ShowWhen(All(company, preorder)) // one level is spliced, as in brume-laravel
		f.Row(func(f *Form) { f.Text("phone", "電話").ShowWhen(Not(preorder)) })
	}, SectionShowWhen(company))

	nodes := nodesJSON(t, f)
	for _, want := range []string{
		`"type":"datetime","name":"ships_at","label":"預計出貨時間","required":true,"showWhen":{"op":"eq","field":{"scope":"root","path":"is_preorder"},"value":true}}`,
		`{"type":"section","key":"section-1","title":"公司資料","showWhen":{"op":"eq","field":{"scope":"root","path":"kind"},"value":"company"},"children":`,
		`{"type":"text","name":"tax_id","label":"統編","showWhen":{"op":"eq","field":{"scope":"root","path":"kind"},"value":"company"}}`,
		`{"type":"text","name":"title","label":"抬頭","showWhen":{"op":"eq","field":{"scope":"root","path":"kind"},"value":"company"}}`,
		`{"type":"text","name":"contact","label":"聯絡人","showWhen":{"op":"all","conditions":[{"op":"eq","field":{"scope":"root","path":"kind"},"value":"company"},{"op":"eq","field":{"scope":"root","path":"is_preorder"},"value":true}]}}`,
		`{"type":"text","name":"fax","label":"傳真","showWhen":{"op":"all","conditions":[{"op":"eq","field":{"scope":"root","path":"kind"},"value":"company"},{"op":"all","conditions":[{"op":"eq","field":{"scope":"root","path":"kind"},"value":"company"},{"op":"eq","field":{"scope":"root","path":"is_preorder"},"value":true}]}]}}`,
		`{"type":"text","name":"phone","label":"電話","showWhen":{"op":"all","conditions":[{"op":"eq","field":{"scope":"root","path":"kind"},"value":"company"},{"op":"not","condition":{"op":"eq","field":{"scope":"root","path":"is_preorder"},"value":true}}]}}`,
	} {
		if !strings.Contains(nodes, want) {
			t.Errorf("missing %s\nin %s", want, nodes)
		}
	}
	f.check(false)
}

func TestConditionCyclePanics(t *testing.T) {
	expectPanic := func(want string, build func(f *Form)) {
		t.Helper()
		f := New("x")
		build(f)
		defer func() {
			if r := recover(); r == nil || r.(string) != want {
				t.Errorf("got %v, want %q", r, want)
			}
		}()
		f.check(false)
	}
	expectPanic("brume: Activity cycle at a", func(f *Form) {
		f.Text("a", "").ShowWhen(Eq(Root("b"), "1"))
		f.Text("b", "").ShowWhen(Eq(Root("a"), "1"))
	})
	expectPanic("brume: Activity cycle at self", func(f *Form) {
		f.Text("self", "").ShowWhen(Empty(Root("self")))
	})
	expectPanic("brume: Unknown declaration dependency: missing", func(f *Form) {
		f.Text("a", "").ShowWhen(Eq(Root("missing"), "1"))
	})
	expectPanic("brume: Unknown declaration dependency: kind", func(f *Form) {
		f.Section("s", func(f *Form) { f.Text("a", "") }, SectionShowWhen(Eq(Root("kind"), "x")))
	})
}

func TestConditionOperands(t *testing.T) {
	for name, fn := range map[string]func(){
		"slice": func() { Eq(Root("a"), []string{"x"}) },
		"map":   func() { In(Root("a"), map[string]any{}) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			fn()
		}()
	}
}

func TestSharedPromotions(t *testing.T) {
	data, err := os.ReadFile("testdata/promotions.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err = json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	q := Root("qty")
	for _, c := range []Condition{All(Gte(q, 2), Lt(q, 10), Contains(Root("tags"), "vip")), All(Gt(q, 1), Lte(q, 9), Contains(Root("tags"), "vip"))} {
		contract.Assert(t, c, "Condition")
		for _, r := range rows {
			if got := (&validation{}).eval(c, map[string]condValue{"qty": {v: r["qty"]}, "tags": {v: r["tags"]}}); got != r["want"] {
				t.Errorf("%v: %v", r, got)
			}
		}
	}
}
