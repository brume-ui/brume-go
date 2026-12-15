package form

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

const testCaptchaURL = "/admin/_brume/captcha"

func captchaJSON(t *testing.T, fld *Field, locale string) string {
	t.Helper()
	def, err := fld.schemaFor(render{locale: locale, captchaURL: testCaptchaURL})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCaptchaSchema(t *testing.T) {
	cases := []struct {
		name   string
		locale string
		build  func(f *Form) *Field
		want   string
	}{
		{"default", zh, func(f *Form) *Field { return f.Captcha("") },
			`{"src":"/admin/_brume/captcha","rules":[{"rule":"required","message":"驗證碼 為必填。"}],"type":"captcha","name":"__captcha__","label":"驗證碼","required":true}`},
		{"math", zh, func(f *Form) *Field { return f.Captcha("").CaptchaConfig("math") },
			`{"src":"/admin/_brume/captcha/math","rules":[{"rule":"required","message":"驗證碼 為必填。"}],"type":"captcha","name":"__captcha__","label":"驗證碼","required":true}`},
		{"config default", zh, func(f *Form) *Field { return f.Captcha("").CaptchaConfig("math").CaptchaConfig("default") },
			`{"src":"/admin/_brume/captcha","rules":[{"rule":"required","message":"驗證碼 為必填。"}],"type":"captcha","name":"__captcha__","label":"驗證碼","required":true}`},
		{"en", "en", func(f *Form) *Field { return f.Captcha("") },
			`{"src":"/admin/_brume/captcha","rules":[{"rule":"required","message":"The Captcha field is required."}],"type":"captcha","name":"__captcha__","label":"Captcha","required":true}`},
		{"zh_CN", "zh_CN", func(f *Form) *Field { return f.Captcha("") },
			`{"src":"/admin/_brume/captcha","rules":[{"rule":"required","message":"验证码 为必填。"}],"type":"captcha","name":"__captcha__","label":"验证码","required":true}`},
		{"label, help, message", zh, func(f *Form) *Field {
			return f.Captcha("圖形碼").Help("看不清楚請點圖片").Messages(map[string]string{"required": "請輸入:attribute"})
		},
			`{"src":"/admin/_brume/captcha","rules":[{"rule":"required","message":"請輸入圖形碼"}],"type":"captcha","name":"__captcha__","label":"圖形碼","required":true,"help":"看不清楚請點圖片"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := captchaJSON(t, c.build(New("x")), c.locale)
			if got != c.want {
				t.Errorf("\n got %s\nwant %s", got, c.want)
			}
			contract.Assert(t, json.RawMessage(got), "FieldDef")
		})
	}

	t.Run("envelope", func(t *testing.T) {
		f := New("留言")
		f.Text("a", "")
		f.Text("b", "")
		f.Text("c", "")
		f.Captcha("")
		env := Env{Locale: zh, SubmitURL: "/admin/notes", CaptchaURL: testCaptchaURL}
		pg, err := f.Envelope(env, "create")
		if err != nil {
			t.Fatal(err)
		}
		contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": pg}, "PageEnvelope")
		if _, ok := pg["values"].(map[string]any)[CaptchaName]; ok {
			t.Errorf("captcha in values: %v", pg["values"])
		}
		// Four fields: the captcha counts for size (Form.php:1223), so the dialog is md, not sm.
		if pg["size"] != "md" {
			t.Errorf("size %v", pg["size"])
		}
		nodes := pg["form"].(map[string]any)["nodes"].([]any)
		b, _ := json.Marshal(nodes[3])
		if !strings.Contains(string(b), `"src":"/admin/_brume/captcha"`) {
			t.Errorf("captcha node %s", b)
		}

		// Not filled, not validated as a value.
		cols, err := f.Fill(map[string]any{"a": "1", CaptchaName: "7777"})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := cols[CaptchaName]; ok {
			t.Errorf("captcha filled: %v", cols)
		}
	})

	t.Run("needs a provider", func(t *testing.T) {
		f := New("x")
		f.Captcha("")
		_, err := f.Envelope(Env{Locale: zh, SubmitURL: "/admin/x"}, "create")
		if !errors.Is(err, errNoCaptcha) || err.Error() != "brume: Captcha fields need Config.Captcha" {
			t.Errorf("err %v", err)
		}
		err = f.CheckCaptcha(Env{Locale: zh}, map[string]any{}, func(string, string, bool) bool { return true })
		if !errors.Is(err, errNoCaptcha) {
			t.Errorf("check err %v", err)
		}
	})
}

func TestCaptchaCheck(t *testing.T) {
	env := Env{Locale: zh, CaptchaURL: testCaptchaURL}
	type call struct {
		config, answer string
		answered       bool
	}
	cases := []struct {
		name     string
		value    any
		missing  bool
		verified bool
		want     string // "" passes
		call     call
	}{
		{"right", " 7777 ", false, true, "", call{"default", "7777", true}},
		{"wrong", "1234", false, false, "驗證碼 不正確。", call{"default", "1234", true}},
		{"missing", nil, true, true, "驗證碼 為必填。", call{"default", "", false}},
		{"blank", " \t\n", false, true, "驗證碼 為必填。", call{"default", "", false}},
		{"null", nil, false, true, "驗證碼 為必填。", call{"default", "", false}},
		{"empty list", []any{}, false, true, "驗證碼 為必填。", call{"default", "", false}},
		{"number", float64(7777), false, true, "驗證碼 必須是字串。", call{"default", "", false}},
		{"bool", false, false, true, "驗證碼 必須是字串。", call{"default", "", false}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := New("x")
			f.Text("title", "").Required()
			f.Captcha("")
			values := map[string]any{"title": ""}
			if !c.missing {
				values[CaptchaName] = c.value
			}
			var calls []call
			err := f.CheckCaptcha(env, values, func(config, answer string, answered bool) bool {
				calls = append(calls, call{config, answer, answered})
				return c.verified
			})
			if len(calls) != 1 || calls[0] != c.call {
				t.Errorf("verify calls %+v, want one %+v", calls, c.call)
			}
			if c.want == "" {
				if err != nil {
					t.Errorf("err %v", err)
				}
				return
			}
			var v *page.ValidationError
			if !errors.As(err, &v) {
				t.Fatalf("err %v", err)
			}
			if got := v.Order(); len(got) != 1 || got[0] != CaptchaName {
				t.Errorf("keys %v", got)
			}
			if v.Errors[CaptchaName][0] != c.want {
				t.Errorf("message %q, want %q", v.Errors[CaptchaName][0], c.want)
			}
		})
	}

	t.Run("messages", func(t *testing.T) {
		f := New("x")
		f.Captcha("").CaptchaConfig("math").Messages(map[string]string{"captcha": ":attribute 錯了"})
		var config string
		err := f.CheckCaptcha(env, map[string]any{CaptchaName: "1"}, func(c, _ string, _ bool) bool { config = c; return false })
		var v *page.ValidationError
		if !errors.As(err, &v) || v.Errors[CaptchaName][0] != "驗證碼 錯了" || config != "math" {
			t.Errorf("err %v config %q", err, config)
		}
	})

	t.Run("no captcha", func(t *testing.T) {
		f := New("x")
		f.Text("a", "")
		if err := f.CheckCaptcha(Env{}, map[string]any{}, func(string, string, bool) bool { panic("called") }); err != nil {
			t.Error(err)
		}
	})
}

func TestCaptchaPanics(t *testing.T) {
	cases := map[string]struct {
		fn   func(f *Form)
		want string
	}{
		"required":  {func(f *Form) { f.Captcha("").Required() }, "brume: A captcha is always required."},
		"read-only": {func(f *Form) { f.Captcha("").ReadOnly() }, "brume: A captcha cannot be read-only."},
		"read-only when": {func(f *Form) { f.Captcha("").ReadOnlyWhen(func(source.Record) bool { return true }) },
			"brume: A captcha cannot be read-only."},
		"disabled":    {func(f *Form) { f.Captcha("").Disabled() }, "brume: A captcha cannot be disabled."},
		"show when":   {func(f *Form) { f.Captcha("").ShowWhen(Eq(Root("a"), "1")) }, "brume: A captcha is always shown."},
		"enable when": {func(f *Form) { f.Captcha("").EnableWhen(Eq(Root("a"), "1")) }, "brume: A captcha is always enabled."},
		"in a when branch": {func(f *Form) {
			f.Select("kind", "").Options(Option{Value: "a", Label: "A"}).When("a", func(f *Form) { f.Captcha("") })
		}, "brume: A captcha is always shown and cannot be declared inside a when() branch."},
		"bad config":     {func(f *Form) { f.Captcha("").CaptchaConfig("a-b") }, "brume: Invalid captcha config name."},
		"empty config":   {func(f *Form) { f.Captcha("").CaptchaConfig("") }, "brume: Invalid captcha config name."},
		"long config":    {func(f *Form) { f.Captcha("").CaptchaConfig(strings.Repeat("a", 33)) }, "brume: Invalid captcha config name."},
		"newline config": {func(f *Form) { f.Captcha("").CaptchaConfig("math\n") }, "brume: Invalid captcha config name."},
		"config on text": {func(f *Form) { f.Text("a", "").CaptchaConfig("math") },
			"brume: CaptchaConfig does not apply to a text field (a)"},
		"twice":      {func(f *Form) { f.Captcha(""); f.Captcha("") }, "brume: Duplicate or conflicting form field path: __captcha__"},
		"name taken": {func(f *Form) { f.Text(CaptchaName, ""); f.Captcha("") }, "brume: Duplicate or conflicting form field path: __captcha__"},
		"then named": {func(f *Form) { f.Captcha(""); f.Text(CaptchaName, "") }, "brume: Duplicate or conflicting form field path: __captcha__"},
		"plain form": {func(f *Form) { f.Captcha(""); f.PlainFields(Env{}) },
			"brume: action and quick-create forms take flat fields only (no layout, upload, listbox, keyValue, list, dotted name, remote options, ExcludeSelectedIn, relation picker or repeater)"},
		"upload extra": {func(f *Form) { f.File("doc", "").Extra(func(e *Form) { e.Captcha("") }) },
			"brume: Upload extras must be flat non-upload fields."},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != c.want {
					t.Errorf("panic %v, want %q", r, c.want)
				}
			}()
			c.fn(New("x"))
		})
	}

	// A failed when() leaves the form as it was.
	f := New("x")
	func() {
		defer func() { _ = recover() }()
		f.Select("kind", "").Options(Option{Value: "a", Label: "A"}).When("a", func(f *Form) { f.Captcha("") })
	}()
	if f.captcha != nil {
		t.Error("captcha kept after a refused when()")
	}
	// A section's condition gates the captcha as it gates any field (Field::gatedBy).
	g := New("x")
	g.Text("a", "")
	g.Section("s", func(s *Form) { s.Captcha("") }, SectionShowWhen(Eq(Root("a"), "1")))
	if !g.captcha.schema.has("showWhen") {
		t.Error("section gate not applied")
	}
}
