package form

import (
	"encoding/json"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
)

// nodesJSON is the form's FormNode list on a create page, encoded.
func nodesJSON(t *testing.T, f *Form) string {
	t.Helper()
	nodes, err := nodesSchema(f.nodes, zh, nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		contract.Assert(t, n, "FormNode")
	}
	b, err := json.Marshal(nodes)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLayoutNodes(t *testing.T) {
	f := New("訂單")
	f.Section("基本資料", func(f *Form) {
		f.Text("a", "甲")
		f.Section("內層", func(f *Form) { f.Text("b", "乙") })
	}, SectionDescription("說明"))
	f.Fieldset("更多", func(f *Form) { f.Text("c", "丙") }).Collapsed()
	f.Fieldset("其他", func(f *Form) { f.Text("d", "丁") })
	f.Row(func(f *Form) {
		f.Text("e", "戊").Width(6)
		f.Text("g", "己").Width(6)
	})
	f.Columns(func(c *Columns) {
		c.Column(8, func(f *Form) { f.Text("h", "庚") })
		c.Column(4, func(f *Form) { f.Divider("") })
	})
	f.Divider("或")
	f.Divider("")
	field := func(name, label string, extra string) string {
		return `{"type":"field","field":{"type":"text","name":"` + name + `","label":"` + label + `"` + extra + `}}`
	}
	// The inner section is numbered first: its declaration finishes first (as in brume-laravel).
	want := `[` +
		`{"type":"section","key":"section-2","title":"基本資料","description":"說明","children":[` + field("a", "甲", "") +
		`,{"type":"section","key":"section-1","title":"內層","children":[` + field("b", "乙", "") + `]}]},` +
		`{"type":"fieldset","key":"fieldset-1","title":"更多","collapsed":true,"children":[` + field("c", "丙", "") + `]},` +
		`{"type":"fieldset","key":"fieldset-2","title":"其他","children":[` + field("d", "丁", "") + `]},` +
		`{"type":"row","children":[` + field("e", "戊", `,"width":6`) + `,` + field("g", "己", `,"width":6`) + `]},` +
		`{"type":"columns","columns":[{"width":8,"children":[` + field("h", "庚", "") + `]},{"width":4,"children":[{"type":"divider"}]}]},` +
		`{"type":"divider","label":"或"},{"type":"divider"}]`
	if got := nodesJSON(t, f); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}

func TestLayoutGuards(t *testing.T) {
	for name, fn := range map[string]func(){
		"section in row":  func() { New("x").Row(func(f *Form) { f.Section("s", nil) }) },
		"columns in row":  func() { New("x").Row(func(f *Form) { f.Columns(nil) }) },
		"divider in row":  func() { New("x").Row(func(f *Form) { f.Divider("") }) },
		"column width 0":  func() { New("x").Columns(func(c *Columns) { c.Column(0, nil) }) },
		"fieldset in row": func() { New("x").Row(func(f *Form) { f.Fieldset("t", nil) }) },
		"row in row":      func() { New("x").Row(func(f *Form) { f.Row(nil) }) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("no panic")
				}
			}()
			fn()
		})
	}
}
