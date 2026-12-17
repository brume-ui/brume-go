package form

import (
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/page"
	"testing"
)

func TestDisplayWidgets(t *testing.T) {
	f := New("widgets")
	f.Widget(page.Alert("info", "Hello", "World")).Widget(page.Callout("warning", "", "Wait")).Widget(page.Code("1", "go")).Widget(page.Markdown("**text**")).Widget(page.Table(nil, nil))
	nodes, err := nodesSchema(f.nodes, render{})
	if err != nil || len(nodes) != 5 {
		t.Fatal(err)
	}
	for _, n := range nodes {
		contract.Assert(t, n, "FormNode")
	}
	if panicOf(func() { f.Widget(page.Button("x", "/")) }) == nil {
		t.Fatal("accepted interactive widget")
	}
}
func TestComponentField(t *testing.T) {
	f := New("Custom")
	f.Component("code", "Code", "CodeField", map[string]any{"length": 3}, func(_, _ string, v any) string {
		if s, ok := v.(string); !ok || len(s) != 3 {
			return "Invalid code"
		}
		return ""
	}).Required()
	env := Env{Locale: "en", SubmitURL: "/codes"}
	p, err := f.Envelope(env, "create")
	if err != nil {
		t.Fatal(err)
	}
	contract.Assert(t, page.Form(p, false), "PageNode")
	_, bad := validateSave(t, f, env, `{"code":"a"}`)
	if bad == nil {
		t.Fatal("custom rule ignored")
	}
}
