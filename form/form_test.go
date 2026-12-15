package form

import (
	"fmt"
	"reflect"
	"testing"
)

func texts(f *Form, n int) {
	for i := range n {
		f.Text(fmt.Sprintf("f%d", i), "")
	}
}

func TestPresentationAuto(t *testing.T) {
	cases := []struct {
		name               string
		build              func(f *Form)
		presentation, size string
	}{
		{"3 sections", func(f *Form) {
			for i := range 3 {
				f.Section(fmt.Sprint(i), func(f *Form) { f.Text(fmt.Sprintf("s%d", i), "") })
			}
		}, "page", "sm"},
		{"2 sections", func(f *Form) {
			f.Section("a", func(f *Form) { f.Text("a", "") })
			f.Section("b", func(f *Form) { f.Text("b", "") })
		}, "modal", "sm"},
		{"17 fields", func(f *Form) { texts(f, 17) }, "page", "lg"},
		{"16 fields", func(f *Form) { texts(f, 16) }, "modal", "lg"},
		{"5 fields", func(f *Form) { texts(f, 5) }, "modal", "md"},
		{"3 fields", func(f *Form) { texts(f, 3) }, "modal", "sm"},
		{"3 fields, one long", func(f *Form) { texts(f, 2); f.Textarea("t", "") }, "modal", "md"},
		{"3 fields, one full", func(f *Form) { texts(f, 2); f.Text("t", "").Span("full") }, "modal", "md"},
		{"9 fields", func(f *Form) { texts(f, 9) }, "modal", "lg"},
		{"8 fields", func(f *Form) { texts(f, 8) }, "modal", "md"},
		{"horizontal", func(f *Form) { texts(f, 1); f.Layout("horizontal") }, "modal", "lg"},
		{"nested sections count fields, not sections", func(f *Form) {
			f.Section("a", func(f *Form) {
				f.Section("b", func(f *Form) { f.Text("b", "") })
				f.Section("c", func(f *Form) { f.Text("c", "") })
			})
		}, "modal", "sm"},
		{"declared", func(f *Form) { texts(f, 20); f.Presentation("modal").Size("sm") }, "modal", "sm"},
		{"display fields count", func(f *Form) { texts(f, 2); f.Display("d", ""); f.Display("e", "") }, "modal", "md"},
	}
	for _, c := range cases {
		f := New("x")
		c.build(f)
		if p, s := f.resolvedPresentation(), f.resolvedSize(); p != c.presentation || s != c.size {
			t.Errorf("%s: %s/%s, want %s/%s", c.name, p, s, c.presentation, c.size)
		}
	}
}

func TestAfterOptions(t *testing.T) {
	deny := func(abilities ...string) func(string) bool {
		return func(a string) bool {
			for _, d := range abilities {
				if a == d {
					return false
				}
			}
			return true
		}
	}
	cases := []struct {
		name  string
		after []string
		def   string
		env   Env
		want  map[string]any
	}{
		{"all allowed", nil, "", Env{Creatable: true}, map[string]any{"options": []string{"list", "edit", "create"}, "default": "list"}},
		{"no update", nil, "", Env{Creatable: true, Can: deny("update")}, map[string]any{"options": []string{"list", "create"}, "default": "list"}},
		{"no create", nil, "", Env{Creatable: true, Can: deny("create")}, map[string]any{"options": []string{"list", "edit"}, "default": "list"}},
		{"not creatable", nil, "", Env{}, map[string]any{"options": []string{"list", "edit"}, "default": "list"}},
		{"default dropped", []string{"edit", "create"}, "edit", Env{Creatable: true, Can: deny("update")}, map[string]any{"options": []string{"create"}, "default": "create"}},
		{"nothing left", []string{"edit", "create"}, "create", Env{Can: deny("update")}, map[string]any{"options": []string{"list"}, "default": "list"}},
		{"declared", []string{"create", "list", "create"}, "create", Env{Creatable: true}, map[string]any{"options": []string{"create", "list"}, "default": "create"}},
	}
	for _, c := range cases {
		f := New("x")
		if c.after != nil {
			f.After(c.after, c.def)
		}
		if got := f.afterSchema(c.env); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSettingsOnNestedScopeReachRoot(t *testing.T) {
	f := New("x")
	f.Section("s", func(s *Form) {
		s.Text("a", "")
		s.Presentation("page").Tabs()
		if s.Record() != nil {
			t.Error("record")
		}
	})
	if f.presentation != "page" || !f.tabs {
		t.Errorf("settings stayed in the section scope")
	}
}

func TestSetDefault(t *testing.T) {
	f := New("選單")
	f.Text("name", "名稱")
	f.Embeds("meta", "Meta", func(e *Form) { e.Number("parent_id", "上層") })
	f.Repeater("items", "Items", func(r *Form) { r.Number("sku", "SKU") })
	if !f.SetDefault("name", "x") || f.root().fields[0].def != "x" {
		t.Error("root field")
	}
	if !f.SetDefault("meta.parent_id", int64(2)) {
		t.Error("a field in embeds is at the form's root")
	}
	for _, path := range []string{"sku", "items.*.sku", "items.sku", "missing", "meta"} {
		if f.SetDefault(path, 1) {
			t.Errorf("%q: set", path)
		}
	}
}
