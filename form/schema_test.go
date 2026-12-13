package form

import (
	"encoding/json"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
)

const zh = "zh_TW"

// fieldJSON is fld's FieldDef on a create page, encoded.
func fieldJSON(t *testing.T, fld *Field) string {
	t.Helper()
	def, err := fld.schemaFor(render{locale: zh})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFieldSchemasMatchDigest(t *testing.T) {
	images := `"accept":["image/jpeg","image/png","image/webp","image/gif"],"maxSize":10485760`
	decimalPattern := `^[+-]?[0-9]+(?:\\.[0-9]{0,2})?$(?![\\s\\S])`
	currencyPattern := `^[+-]?[0-9]+(?:\\.[0-9]{0,0})?$(?![\\s\\S])`
	cases := []struct {
		name  string
		build func(f *Form) *Field
		want  string
	}{
		{"text", func(f *Form) *Field { return f.Text("title", "標題") }, `{"type":"text","name":"title","label":"標題"}`},
		{"textarea", func(f *Form) *Field { return f.Textarea("note", "備註") }, `{"type":"textarea","name":"note","label":"備註"}`},
		{"email", func(f *Form) *Field { return f.Email("email", "電子郵件") },
			`{"rules":[{"rule":"email","message":"電子郵件 必須是有效的電子郵件地址。"}],"type":"email","name":"email","label":"電子郵件"}`},
		{"url", func(f *Form) *Field { return f.URL("site", "網站") },
			`{"rules":[{"rule":"url","message":"網站 必須是有效的網址。"}],"type":"url","name":"site","label":"網站"}`},
		{"password", func(f *Form) *Field { return f.Password("password", "密碼") }, `{"defaultValue":"","type":"password","name":"password","label":"密碼"}`},
		{"hidden", func(f *Form) *Field { return f.Hidden("token", "") }, `{"type":"hidden","name":"token","label":"Token"}`},
		{"display", func(f *Form) *Field { return f.Display("sold_count", "已售出") }, `{"type":"display","name":"sold_count","label":"已售出"}`},
		{"idField", func(f *Form) *Field { return f.IDField("", "") }, `{"type":"display","name":"id","label":"ID"}`},
		{"number", func(f *Form) *Field { return f.Number("stock", "庫存") },
			`{"rules":[{"rule":"integer","message":"庫存 必須是整數。"}],"type":"number","name":"stock","label":"庫存"}`},
		{"decimal", func(f *Form) *Field { return f.Decimal("price", "單價") },
			`{"rules":[{"rule":"numeric","message":"單價 必須是數字。"},{"rule":"pattern","pattern":"` + decimalPattern + `","message":"單價 格式不正確。"}],"type":"decimal","name":"price","label":"單價","decimals":2}`},
		{"currency", func(f *Form) *Field { return f.Currency("amount", "金額") },
			`{"rules":[{"rule":"numeric","message":"金額 必須是數字。"},{"rule":"pattern","pattern":"` + currencyPattern + `","message":"金額 格式不正確。"}],"type":"currency","name":"amount","label":"金額","decimals":0,"symbol":"NT$"}`},
		{"date", func(f *Form) *Field { return f.Date("born", "生日") }, `{"type":"date","name":"born","label":"生日"}`},
		{"datetime", func(f *Form) *Field { return f.Datetime("ships_at", "出貨時間") }, `{"type":"datetime","name":"ships_at","label":"出貨時間"}`},
		{"dateRange", func(f *Form) *Field { return f.DateRange("period", "期間", "starts_on", "ends_on") },
			`{"defaultValue":{"start":null,"end":null},"type":"dateRange","name":"period","label":"期間"}`},
		{"datetimeRange", func(f *Form) *Field { return f.DatetimeRange("window", "時段", "starts_at", "ends_at") },
			`{"defaultValue":{"start":null,"end":null},"type":"datetimeRange","name":"window","label":"時段"}`},
		{"select", func(f *Form) *Field { return f.Select("status", "狀態").Options(Option{Value: "a", Label: "甲"}) },
			`{"type":"select","name":"status","label":"狀態","options":[{"value":"a","label":"甲"}]}`},
		{"multipleSelect", func(f *Form) *Field { return f.MultipleSelect("roles", "角色") }, `{"defaultValue":[],"type":"multipleSelect","name":"roles","label":"角色","options":[]}`},
		{"radio", func(f *Form) *Field { return f.Radio("size", "尺寸") }, `{"type":"radio","name":"size","label":"尺寸","options":[]}`},
		{"checkbox", func(f *Form) *Field { return f.Checkbox("days", "日子") }, `{"defaultValue":[],"type":"checkbox","name":"days","label":"日子","options":[]}`},
		{"switch", func(f *Form) *Field { return f.Switch("is_published", "上架") }, `{"defaultValue":false,"type":"switch","name":"is_published","label":"上架"}`},
		{"tags", func(f *Form) *Field { return f.Tags("tags", "標籤") }, `{"defaultValue":[],"type":"tags","name":"tags","label":"標籤"}`},
		{"image", func(f *Form) *Field { return f.Image("cover", "封面") },
			`{"type":"upload","name":"cover","label":"封面","kind":"image","multiple":false,` + images + `}`},
		{"file", func(f *Form) *Field { return f.File("doc", "文件") },
			`{"type":"upload","name":"doc","label":"文件","kind":"file","multiple":false,"accept":[],"maxSize":10485760}`},
		{"multipleImage", func(f *Form) *Field { return f.MultipleImage("gallery", "相簿") },
			`{"defaultValue":[],"type":"upload","name":"gallery","label":"相簿","kind":"image","multiple":true,` + images + `}`},
		{"multipleFile", func(f *Form) *Field {
			return f.MultipleFile("files", "附件").MaxFiles(3).Sortable(true).MaxSize(2048).Accept("application/pdf")
		},
			`{"defaultValue":[],"rules":[{"rule":"maxFiles","value":3,"message":"附件 不得超過 3 個項目。"}],"type":"upload","name":"files","label":"附件","kind":"file","multiple":true,"accept":["application/pdf"],"maxSize":2097152,"maxFiles":3,"sortable":true}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fld := c.build(New("x"))
			got := fieldJSON(t, fld)
			if got != c.want {
				t.Errorf("\n got %s\nwant %s", got, c.want)
			}
			contract.Assert(t, json.RawMessage(got), "FieldDef")
		})
	}
}

func TestClientRules(t *testing.T) {
	f := New("x")
	cases := []struct {
		fld  *Field
		want string
	}{
		{f.Text("name", "名稱").Required().MaxLength(20),
			`[{"rule":"required","message":"名稱 為必填。"},{"rule":"maxLength","value":20,"message":"名稱 不得超過 20 個字元。"}]`},
		{f.Email("mail", "電子郵件").Required(),
			`[{"rule":"email","message":"電子郵件 必須是有效的電子郵件地址。"},{"rule":"required","message":"電子郵件 為必填。"}]`},
		{f.Number("qty", "數量").Min(1),
			`[{"rule":"integer","message":"數量 必須是整數。"},{"rule":"min","value":1,"message":"數量 至少 1。"}]`},
	}
	for _, c := range cases {
		b, _ := json.Marshal(c.fld.clientRules(zh))
		if string(b) != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.fld.name, b, c.want)
		}
	}
}

func TestClientRulesEdgeCases(t *testing.T) {
	f := New("x")
	cases := []struct {
		fld  *Field
		want string
	}{
		// Only the rule: the v0 schema has no minLength key on text.
		{f.Text("code", "代碼").MinLength(3), `[{"rule":"minLength","value":3,"message":"代碼 至少 3 個字元。"}]`},
		{f.Decimal("rate", "費率").Min(0.5).Max(9.75),
			`[{"rule":"numeric","message":"費率 必須是數字。"},{"rule":"min","value":0.5,"message":"費率 至少 0.5。"},{"rule":"max","value":9.75,"message":"費率 不得超過 9.75。"},{"rule":"pattern","pattern":"^[+-]?[0-9]+(?:\\.[0-9]{0,2})?$(?![\\s\\S])","message":"費率 格式不正確。"}]`},
		// A custom pattern comes first, then the strict one.
		{f.Currency("fee", "手續費").Pattern(`^[0-9]+$`, "請輸入整數"),
			`[{"rule":"numeric","message":"手續費 必須是數字。"},{"rule":"pattern","pattern":"^[0-9]+$","message":"請輸入整數"},{"rule":"pattern","pattern":"^[+-]?[0-9]+(?:\\.[0-9]{0,0})?$(?![\\s\\S])","message":"請輸入整數"}]`},
		// Array fields have no client size rules; tags max stays server-side.
		{f.Tags("labels", "標籤").MaxItems(5).MaxLength(10).Required(), `[{"rule":"required","message":"標籤 為必填。"}]`},
		{f.Image("cover", "封面").MaxFiles(2), `null`},
		{f.Text("nick", "暱稱").MaxLength(5).Messages(map[string]string{"max": ":attribute 最多 :max 字"}),
			`[{"rule":"maxLength","value":5,"message":"暱稱 最多 5 字"}]`},
	}
	for _, c := range cases {
		b, _ := json.Marshal(c.fld.clientRules(zh))
		if string(b) != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.fld.name, b, c.want)
		}
	}
	// No rules on a field the user cannot edit.
	ro := f.Text("locked", "鎖定").Required().ReadOnly()
	if got := fieldJSON(t, ro); got != `{"type":"text","name":"locked","label":"鎖定","required":true,"readOnly":true}` {
		t.Errorf("readOnly: %s", got)
	}
	// maxLength is kept only where the v0 schema has the key.
	em := f.Email("contact", "聯絡信箱").MaxLength(80)
	got := fieldJSON(t, em)
	contract.Assert(t, json.RawMessage(got), "FieldDef")
	if want := `{"rules":[{"rule":"email","message":"聯絡信箱 必須是有效的電子郵件地址。"},{"rule":"maxLength","value":80,"message":"聯絡信箱 不得超過 80 個字元。"}],"type":"email","name":"contact","label":"聯絡信箱"}`; got != want {
		t.Errorf("email maxLength:\n got %s\nwant %s", got, want)
	}
}

func TestKeyOrder(t *testing.T) {
	f := New("x")
	text := f.Text("name", "名稱").Default("x").Required().MaxLength(20).Help("說明")
	want := `{"defaultValue":"x","rules":[{"rule":"required","message":"名稱 為必填。"},{"rule":"maxLength","value":20,"message":"名稱 不得超過 20 個字元。"}],"type":"text","name":"name","label":"名稱","required":true,"maxLength":20,"help":"說明"}`
	if got := fieldJSON(t, text); got != want {
		t.Errorf("text:\n got %s\nwant %s", got, want)
	}
	depth := 1
	sel := f.Select("status", "狀態").Options(Option{Value: "pending", Label: "待付款"}, Option{Value: "paid", Label: "已付款", Depth: &depth}).
		Required().Default("pending").Clearable()
	want = `{"defaultValue":"pending","rules":[{"rule":"required","message":"狀態 為必填。"}],"type":"select","name":"status","label":"狀態","options":[{"value":"pending","label":"待付款"},{"value":"paid","label":"已付款","depth":1}],"required":true,"clearable":true}`
	if got := fieldJSON(t, sel); got != want {
		t.Errorf("select:\n got %s\nwant %s", got, want)
	}
	contract.Assert(t, json.RawMessage(want), "FieldDef")
}

func TestHeadlineLabels(t *testing.T) {
	for in, want := range map[string]string{"first_name": "First Name", "firstName": "First Name", "id": "Id", "is-published": "Is Published"} {
		if got := headline(in); got != want {
			t.Errorf("headline(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFieldMethodGuards(t *testing.T) {
	f := New("x")
	for name, fn := range map[string]func(){
		"min on text":          func() { f.Text("a", "").Min(1) },
		"clearable multiple":   func() { f.MultipleSelect("b", "").Clearable() },
		"options on text":      func() { f.Text("c", "").Options() },
		"width 13":             func() { f.Text("d", "").Width(13) },
		"unsafe path":          func() { f.Text("__proto__", "") },
		"duplicate path":       func() { f.Text("e", ""); f.Text("e", "") },
		"conflicting path":     func() { f.Text("g", ""); f.Text("g.h", "") },
		"step zero":            func() { f.Number("i", "").Step(0) },
		"accept on text":       func() { f.Text("j", "").Accept("image/png") },
		"range without label":  func() { f.DateRange("k", "", "a", "b") },
		"invalid presentation": func() { f.Presentation("drawer") },
		"after default absent": func() { f.After([]string{"list"}, "edit") },
		"after view":           func() { f.After([]string{"view"}, "view") },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			fn()
		})
	}
}
