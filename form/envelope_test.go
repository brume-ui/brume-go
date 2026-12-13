package form

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// orderForm is brume-laravel's workbench 訂單 form (D§1.1).
func orderForm(rec source.Record) *Form {
	f := New("訂單").ForRecord(rec)
	f.Presentation("modal").RecordLabel(func(r source.Record) string { return r["number"].(string) })
	f.Text("customer", "客戶").Required().MaxLength(50)
	f.Currency("amount", "金額").Required().Min(0).Default(nil)
	f.Select("status", "狀態").Options(
		Option{Value: "pending", Label: "待付款"}, Option{Value: "paid", Label: "已付款"}, Option{Value: "shipped", Label: "已出貨"},
		Option{Value: "completed", Label: "已完成"}, Option{Value: "cancelled", Label: "已取消"},
	).Required().Default("pending")
	var cats []Option
	for _, c := range []string{"服飾", "家居", "3C 周邊", "美妝", "食品", "運動"} {
		cats = append(cats, Option{Value: c, Label: c})
	}
	f.Select("category", "分類").Options(cats...).Required().Default("家居")
	f.Textarea("note", "備註").MaxLength(1000)
	return f
}

func orderEnv(edit bool) Env {
	env := Env{Locale: zh, ListURL: "/admin/orders", UploadURL: "/admin/orders/_brume/upload", FormID: "brume.orders", Creatable: true, SubmitURL: "/admin/orders"}
	if edit {
		env.SubmitURL, env.UploadURL = "/admin/orders/12", "/admin/orders/12/_brume/upload"
	}
	return env
}

func assertPage(t *testing.T, page map[string]any) {
	t.Helper()
	contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": page}, "PageEnvelope")
}

func TestFormPageEnvelope(t *testing.T) {
	page, err := orderForm(nil).Envelope(orderEnv(false), "create")
	if err != nil {
		t.Fatal(err)
	}
	assertPage(t, page)
	for k, want := range map[string]any{
		"type": "form", "title": "新增訂單", "formId": "brume.orders", "name": "訂單", "mode": "create",
		"presentation": "modal", "size": "md", "uploadUrl": "/admin/orders/_brume/upload", "listUrl": "/admin/orders",
		"submit": map[string]any{"method": "post", "url": "/admin/orders", "label": "儲存"},
		"after":  map[string]any{"options": []string{"list", "edit", "create"}, "default": "list"},
		"values": map[string]any{"customer": nil, "amount": nil, "status": "pending", "category": "家居", "note": nil},
	} {
		if !reflect.DeepEqual(page[k], want) {
			t.Errorf("create %s = %#v, want %#v", k, page[k], want)
		}
	}
	if _, ok := page["record"]; ok {
		t.Error("create page has a record")
	}
	b, _ := json.Marshal(page["form"])
	if !strings.HasPrefix(string(b), `{"layout":"stacked","nodes":[{"type":"field","field":{"rules":[{"rule":"required","message":"客戶 為必填。"},{"rule":"maxLength","value":50,"message":"客戶 不得超過 50 個字元。"}],"type":"text","name":"customer","label":"客戶","required":true,"maxLength":50}},`) {
		t.Errorf("form: %s", b)
	}
	if !strings.Contains(string(b), `{"rules":[{"rule":"numeric","message":"金額 必須是數字。"},{"rule":"required","message":"金額 為必填。"},{"rule":"min","value":0,"message":"金額 至少 0。"},{"rule":"pattern","pattern":"^[+-]?[0-9]+(?:\\.[0-9]{0,0})?$(?![\\s\\S])","message":"金額 格式不正確。"}],"type":"currency","name":"amount","label":"金額","decimals":0,"symbol":"NT$","required":true,"min":0}`) {
		t.Errorf("currency: %s", b)
	}

	rec := source.Record{"id": int64(12), "number": "BR-20260903-042", "customer": "王小明", "amount": int64(1280), "status": "paid", "category": "家居", "note": nil}
	page, err = orderForm(rec).Envelope(orderEnv(true), "edit")
	if err != nil {
		t.Fatal(err)
	}
	assertPage(t, page)
	for k, want := range map[string]any{
		"title": "編輯訂單", "mode": "edit", "formId": "brume.orders",
		"submit": map[string]any{"method": "put", "url": "/admin/orders/12", "label": "儲存"},
		"record": map[string]any{"id": int64(12), "label": "BR-20260903-042"},
		"values": map[string]any{"customer": "王小明", "amount": "1280", "status": "paid", "category": "家居", "note": nil},
	} {
		if !reflect.DeepEqual(page[k], want) {
			t.Errorf("edit %s = %#v, want %#v", k, page[k], want)
		}
	}
}

func TestEnvelopeSettings(t *testing.T) {
	f := New("商品").Title("自訂標題").Description("說明").Tabs()
	f.Section("基本", func(f *Form) { f.Text("name", "名稱") })
	f.IDField("", "")
	page, err := f.Envelope(Env{Locale: "en", SubmitURL: "/p", SubmitMethod: "POST"}, "create")
	if err != nil {
		t.Fatal(err)
	}
	assertPage(t, page)
	form := page["form"].(map[string]any)
	if page["title"] != "自訂標題" || page["description"] != "說明" || form["sections"] != "tabs" || page["formId"] != "/p" {
		t.Errorf("settings: %v", page)
	}
	if b, _ := json.Marshal(form["nodes"]); strings.Contains(string(b), `"name":"id"`) {
		t.Errorf("IDField on a create page: %s", b)
	}
	if v := page["values"].(map[string]any); !reflect.DeepEqual(v, map[string]any{"name": nil, "id": nil}) {
		t.Errorf("values: %v", v)
	}
	if _, ok := page["uploadUrl"]; ok {
		t.Error("uploadUrl without Env.UploadURL")
	}

	page, err = f.ForRecord(source.Record{"id": "abc", "name": "n"}).Envelope(Env{Locale: "en", SubmitURL: "/p/abc"}, "edit")
	if err != nil {
		t.Fatal(err)
	}
	assertPage(t, page)
	if b, _ := json.Marshal(page["form"]); !strings.Contains(string(b), `{"type":"field","field":{"type":"display","name":"id","label":"ID"}}`) {
		t.Errorf("IDField on an edit page: %s", b)
	}
	if page["title"] != "自訂標題" || !reflect.DeepEqual(page["record"], map[string]any{"id": "abc"}) {
		t.Errorf("edit: %v", page)
	}
	if New("Order").ForRecord(nil).title != "" {
		t.Error("title")
	}
	page, _ = New("Order").Envelope(Env{Locale: "en", SubmitURL: "/o"}, "create")
	if page["title"] != "Create Order" {
		t.Errorf("en title %v", page["title"])
	}
	if b, _ := json.Marshal(page["values"]); string(b) != "{}" {
		t.Errorf("empty values %s", b)
	}
}

func TestEnvelopeErrors(t *testing.T) {
	if _, err := New("x").Envelope(Env{SubmitURL: "/x"}, "edit"); err == nil {
		t.Error("edit without a record")
	}
	if _, err := New("x").Envelope(Env{}, "create"); err == nil {
		t.Error("no submit URL")
	}
	f := New("x").ForRecord(source.Record{"id": 1, "born": "12/01/2026"})
	f.Date("born", "")
	if _, err := f.Envelope(Env{SubmitURL: "/x"}, "edit"); err == nil || !strings.Contains(err.Error(), "born") {
		t.Errorf("unreadable date: %v", err)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("uploads without FormID")
			}
		}()
		g := New("x")
		g.Image("cover", "")
		_, _ = g.Envelope(Env{SubmitURL: "/x"}, "create")
	}()
	func() {
		defer func() {
			if recover() == nil {
				t.Error("password without Hash")
			}
		}()
		g := New("x")
		g.Password("password", "")
		_, _ = g.Envelope(Env{SubmitURL: "/x"}, "create")
	}()
}

func TestValuesHydration(t *testing.T) {
	taipei := time.FixedZone("Asia/Taipei", 8*3600)
	rec := source.Record{
		"id": int64(7), "born": time.Date(2026, 12, 1, 23, 30, 0, 0, taipei), "ships_at": "2026-12-15 10:00:00",
		"starts_on": "2026-12-01", "ends_on": nil, "window_start": "2026-12-15T10:00", "window_end": "2026-12-16T09:30:00+08:00",
		"qty": "12", "ratio": "1.50", "price": 1280.5, "status": int64(3), "roles": `["a","b"]`, "days": []any{"mon", float64(2)},
		"tags": []string{"x"}, "is_published": int64(0), "is_bundle": "1", "secret": "hash", "made": time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		"meta": map[string]any{"color": "red"}, "nick": "nick-in-column",
	}
	f := New("x").ForRecord(rec)
	f.Date("born", "")
	f.Datetime("ships_at", "")
	f.DateRange("period", "期間", "starts_on", "ends_on")
	f.DatetimeRange("window", "時段", "window_start", "window_end")
	f.Number("qty", "")
	f.Number("ratio", "")
	f.Decimal("price", "")
	f.Select("status", "")
	f.MultipleSelect("roles", "")
	f.Checkbox("days", "")
	f.Tags("tags", "")
	f.Switch("is_published", "")
	f.Switch("is_bundle", "")
	f.Password("secret", "").Hash(func(s string) (string, error) { return s, nil })
	f.Display("made", "")
	f.Text("meta.color", "")
	f.Text("nickname", "").Column("nick")
	f.Display("computed", "").Value(func(r source.Record) any { return r["id"].(int64) * 2 })
	f.Image("cover", "")
	f.MultipleFile("files", "")
	got, err := f.values(rec, Env{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"born": "2026-12-01", "ships_at": "2026-12-15T10:00",
		"period": map[string]any{"start": "2026-12-01", "end": nil},
		"window": map[string]any{"start": "2026-12-15T10:00", "end": "2026-12-16T09:30"},
		"qty":    int64(12), "ratio": 1.5, "price": "1280.50", "status": "3",
		"roles": []string{"a", "b"}, "days": []string{"mon", "2"}, "tags": []string{"x"},
		"is_published": false, "is_bundle": true, "secret": "", "made": "2026-01-02T03:04:05+00:00",
		"meta": map[string]any{"color": "red"}, "nickname": "nick-in-column", "computed": int64(14),
		"cover": nil, "files": []any{},
	}
	for k, w := range want {
		if !reflect.DeepEqual(got[k], w) {
			t.Errorf("%s = %#v, want %#v", k, got[k], w)
		}
	}
	// Create: the defaults, normalized; a Value closure is not called.
	g := New("x")
	g.Date("d", "").Default(time.Date(2026, 5, 6, 0, 0, 0, 0, time.UTC))
	g.Display("c", "").Value(func(source.Record) any { t.Error("Value called on create"); return nil })
	g.Tags("t", "").Default([]string{"a"})
	g.Switch("s", "").Default(true)
	g.DateRange("r", "R", "a", "b").Default(map[string]any{"start": "2026-01-01 00:00:00"})
	got, err = g.values(nil, Env{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[string]any{"d": "2026-05-06", "c": nil, "t": []string{"a"}, "s": true, "r": map[string]any{"start": "2026-01-01", "end": nil}}) {
		t.Errorf("create values %#v", got)
	}
	for name, v := range map[string]any{"list from a non-JSON string": "a,b", "list from a number": int64(1)} {
		h := New("x").ForRecord(source.Record{"l": v})
		h.Tags("l", "")
		if _, err := h.values(h.Record(), Env{}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestPasswordEditHelp(t *testing.T) {
	hash := func(s string) (string, error) { return s, nil }
	f := New("帳號")
	pw := f.Password("password", "密碼").Hash(hash)
	other := f.Password("pin", "PIN").Hash(hash).Help("四位數")
	def, _ := pw.schemaFor(render{locale: zh, rec: source.Record{"id": 1}, edit: true})
	b, _ := json.Marshal(def)
	if string(b) != `{"defaultValue":"","type":"password","name":"password","label":"密碼","help":"留空表示不修改"}` {
		t.Errorf("edit: %s", b)
	}
	def, _ = other.schemaFor(render{locale: zh, rec: source.Record{"id": 1}, edit: true})
	if b, _ = json.Marshal(def); !strings.Contains(string(b), `"help":"四位數"`) || strings.Contains(string(b), "留空") {
		t.Errorf("own help: %s", b)
	}
	if got := fieldJSON(t, pw); strings.Contains(got, "help") {
		t.Errorf("create: %s", got)
	}
	page, err := f.ForRecord(source.Record{"id": 1, "password": "stored-hash"}).Envelope(Env{Locale: zh, SubmitURL: "/u/1"}, "edit")
	if err != nil {
		t.Fatal(err)
	}
	assertPage(t, page)
	if v := page["values"].(map[string]any); v["password"] != "" {
		t.Errorf("password value %#v", v["password"])
	}
}

func TestPlainFields(t *testing.T) {
	f := New("")
	f.Textarea("reason", "取消原因").Required().MaxLength(200)
	f.Switch("notify", "通知客戶")
	got := f.PlainFields(Env{Locale: zh})
	want := []map[string]any{
		{"rules": []any{
			map[string]any{"rule": "required", "message": "取消原因 為必填。"},
			map[string]any{"rule": "maxLength", "value": 200, "message": "取消原因 不得超過 200 個字元。"},
		}, "type": "textarea", "name": "reason", "label": "取消原因", "required": true, "maxLength": 200},
		{"defaultValue": false, "type": "switch", "name": "notify", "label": "通知客戶"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("\n got %#v\nwant %#v", got, want)
	}
	for _, def := range got {
		contract.Assert(t, def, "PlainFieldDef")
	}
}

func TestPlainFieldsRejectsUploadDottedAndRemote(t *testing.T) {
	for name, build := range map[string]func(f *Form){
		"upload":  func(f *Form) { f.Image("cover", "") },
		"dotted":  func(f *Form) { f.Text("meta.note", "") },
		"section": func(f *Form) { f.Section("s", func(f *Form) { f.Text("a", "") }) },
		"divider": func(f *Form) { f.Divider("") },
		"remote": func(f *Form) {
			f.Select("customer_id", "").Remote(customersBy(customerRows(), nil), nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := New("")
			build(f)
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			f.PlainFields(Env{})
		})
	}
}
