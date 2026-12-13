package form

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// decodeValues decodes a JSON object as a request body is read (numbers as json.Number).
func decodeValues(t *testing.T, raw string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("bad test JSON %s: %v", raw, err)
	}
	return out
}

// validate runs f.Validate (the evaluation view) on raw (a JSON object) in locale and checks a
// refusal is a valid ErrorResponse. A non-validation error fails the test.
func validate(t *testing.T, f *Form, env Env, raw string) (map[string]any, *page.ValidationError) {
	t.Helper()
	return judged(t, f.Validate, env, raw)
}

// validateSave is validate through f.ValidateSave (a Resource save: the planner view).
func validateSave(t *testing.T, f *Form, env Env, raw string) (map[string]any, *page.ValidationError) {
	t.Helper()
	return judged(t, f.ValidateSave, env, raw)
}

func judged(t *testing.T, fn func(context.Context, Env, map[string]any) (map[string]any, error), env Env, raw string) (map[string]any, *page.ValidationError) {
	t.Helper()
	clean, err := fn(context.Background(), env, decodeValues(t, raw))
	if err == nil {
		return clean, nil
	}
	var verr *page.ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("Validate: %v", err)
	}
	if clean != nil {
		t.Errorf("clean values %v with a refusal", clean)
	}
	body, _ := json.Marshal(map[string]any{"message": verr.Error(), "errors": verr.Errors})
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	contract.Assert(t, decoded, "ErrorResponse")
	return nil, verr
}

func en() Env   { return Env{Locale: "en"} }
func zhTW() Env { return Env{Locale: "zh_TW"} }

func wantErrors(t *testing.T, verr *page.ValidationError, want map[string][]string) {
	t.Helper()
	var got map[string][]string
	if verr != nil {
		got = verr.Errors
	}
	if len(want) == 0 && len(got) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("errors\n got %#v\nwant %#v", got, want)
	}
}

func TestOnlyEditableActiveFieldsAreWritten(t *testing.T) {
	rec := source.Record{"id": int64(1), "name": "Old", "code": "C-1", "locked": "L", "off": "O", "kind": "person", "tax": "T", "note": "N"}
	f := New("訂單").ForRecord(rec)
	f.Text("name", "")
	f.Display("code", "")
	f.Text("locked", "").ReadOnly()
	f.Text("off", "").Disabled()
	f.Text("when_locked", "").ReadOnlyWhen(func(r source.Record) bool { return r != nil })
	f.Select("kind", "").Options(Option{Value: "person", Label: "P"}, Option{Value: "company", Label: "C"})
	f.Text("tax", "").ShowWhen(Eq(Root("kind"), "company"))
	f.Text("note", "")

	clean, verr := validate(t, f, en(), `{"name":"New","code":"X","locked":"X","off":"X","when_locked":"X",
		"kind":"person","tax":"forged","undeclared":"x","id":99}`)
	wantErrors(t, verr, nil)
	want := map[string]any{"name": "New", "kind": "person"}
	if !reflect.DeepEqual(clean, want) {
		t.Errorf("clean %#v, want %#v", clean, want)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(write, source.Record{"name": "New", "kind": "person"}) {
		t.Errorf("write %#v", write)
	}

	// The tax field is active once kind is company, and an absent note stays untouched.
	clean, verr = validate(t, f, en(), `{"kind":"company","tax":"T2"}`)
	wantErrors(t, verr, nil)
	if !reflect.DeepEqual(clean, map[string]any{"kind": "company", "tax": "T2"}) {
		t.Errorf("clean %#v", clean)
	}
}

func TestBlankPasswordNotWritten(t *testing.T) {
	calls := 0
	hash := func(s string) (string, error) { calls++; return "h:" + s, nil }
	for _, raw := range []string{`{"password":""}`, `{"password":"   "}`, `{"password":null}`, `{}`} {
		f := New("帳號").ForRecord(source.Record{"id": int64(1), "password": "old"})
		f.Password("password", "").Hash(hash)
		clean, verr := validate(t, f, en(), raw)
		wantErrors(t, verr, nil)
		write, err := f.Fill(clean)
		if err != nil {
			t.Fatal(err)
		}
		if len(write) != 0 {
			t.Errorf("%s: wrote %#v", raw, write)
		}
	}
	if calls != 0 {
		t.Errorf("hash called %d times", calls)
	}
	// A password is trimmed (G3-R5) and hashed.
	f := New("帳號")
	f.Password("password", "").Hash(hash)
	clean, _ := validate(t, f, en(), `{"password":"  secret  "}`)
	write, err := f.Fill(clean)
	if err != nil || !reflect.DeepEqual(write, source.Record{"password": "h:secret"}) {
		t.Errorf("write %#v %v", write, err)
	}
	// A failing hash is the caller's error.
	f = New("帳號")
	f.Password("password", "").Hash(func(string) (string, error) { return "", errors.New("boom") })
	clean, _ = validate(t, f, en(), `{"password":"x"}`)
	if _, err := f.Fill(clean); err == nil {
		t.Error("hash error swallowed")
	}
}

func TestRequiredSemantics(t *testing.T) {
	build := func() *Form {
		f := New("x")
		f.Switch("on", "").Required()
		f.Number("qty", "").Required()
		f.DateRange("period", "Period", "start_on", "end_on").Required()
		f.Text("name", "").Required()
		f.Tags("tags", "").Required()
		return f
	}
	_, verr := validate(t, build(), en(), `{"on":false,"qty":0,"period":{"start":null,"end":null},"name":"a","tags":["a"]}`)
	wantErrors(t, verr, nil)

	for _, name := range []string{`,"name":""`, `,"name":"  "`, `,"name":null`, ``} {
		_, verr = validate(t, build(), en(), `{"on":false,"qty":0,"period":{"start":null,"end":null},"tags":["a"]`+name+`}`)
		wantErrors(t, verr, map[string][]string{"name": {"The Name field is required."}})
	}
	_, verr = validate(t, build(), en(), `{"on":false,"qty":0,"period":{},"name":"a","tags":[]}`)
	wantErrors(t, verr, map[string][]string{
		"period": {"The Period field is required."},
		"tags":   {"The Tags field is required."},
	})
}

func TestNullableSkipsRules(t *testing.T) {
	f := New("x")
	f.Email("email", "").MaxLength(3)
	f.Number("qty", "").Min(1)
	f.Select("kind", "").Options(Option{Value: "a", Label: "A"})
	for _, raw := range []string{`{"email":"","qty":"","kind":""}`, `{"email":"  ","qty":null,"kind":" "}`} {
		clean, verr := validate(t, f, en(), raw)
		wantErrors(t, verr, nil)
		if !reflect.DeepEqual(clean, map[string]any{"email": nil, "qty": nil, "kind": nil}) {
			t.Errorf("clean %#v", clean)
		}
	}
}

func TestDecimalMustBeString(t *testing.T) {
	f := New("x")
	f.Decimal("price", "")
	f.Currency("total", "")
	_, verr := validate(t, f, en(), `{"price":1.5}`)
	wantErrors(t, verr, map[string][]string{"price": {"The Price field must be a string."}})
	_, verr = validate(t, f, zhTW(), `{"price":"1.555"}`)
	wantErrors(t, verr, map[string][]string{"price": {"Price 格式不正確。"}})
	_, verr = validate(t, f, en(), `{"price":"abc"}`)
	wantErrors(t, verr, map[string][]string{"price": {"The Price field must be a number.", "The Price field format is invalid."}})
	clean, verr := validate(t, f, en(), `{"price":"12.","total":"12."}`)
	wantErrors(t, verr, nil)
	if clean["price"] != "12." {
		t.Errorf("clean %#v", clean)
	}
	_, verr = validate(t, f, en(), `{"total":"12.5"}`)
	wantErrors(t, verr, map[string][]string{"total": {"The Total field format is invalid."}})

	// The strict pattern's (?![\s\S]): nothing may follow, not even a newline.
	for s, ok := range map[string]bool{"12": true, "+12.34": true, "-0.": true, "12.": true, "12.345": false, "12\n": false, "1e3": false, ".5": false, "": false, "١٢": false} {
		if got := strictDecimal(s, 2); got != ok {
			t.Errorf("strictDecimal(%q) = %v", s, got)
		}
	}
	// A declared pattern adds its own regex before the strict one.
	f = New("x")
	f.Decimal("rate", "").Pattern(`^[0-9]\.`, "Rate is one digit.")
	_, verr = validate(t, f, en(), `{"rate":"12.555"}`)
	wantErrors(t, verr, map[string][]string{"rate": {"Rate is one digit."}})
}

func TestDateRangeMessages(t *testing.T) {
	f := New("x")
	f.DateRange("period", "期間", "start_on", "end_on")
	f.DatetimeRange("slot", "時段", "slot_from", "slot_to")
	f.Date("day", "日期")
	f.Datetime("at", "時間")
	_, verr := validate(t, f, zhTW(), `{"period":{"start":"2026-12-10","end":"2026-12-01"}}`)
	wantErrors(t, verr, map[string][]string{"period.end": {"期間 必須晚於或等於 期間。"}})
	_, verr = validate(t, f, zhTW(), `{"period":{"start":"2026/12/10","end":"2026-12-01"},"slot":{"start":"2026-12-01 10:00"},"day":"2026-02-30","at":"2026-12-01T25:00"}`)
	wantErrors(t, verr, map[string][]string{
		"period.start": {"期間 必須符合 Y-m-d 格式。"},
		"period.end":   {"期間 必須晚於或等於 期間。"},
		"slot.start":   {`時段 必須符合 Y-m-d\TH:i 格式。`},
		"day":          {"日期 必須符合 Y-m-d 格式。"},
		"at":           {`時間 必須符合 Y-m-d\TH:i 格式。`},
	})
	_, verr = validate(t, f, en(), `{"period":{"start":null,"end":"2026-12-01"},"slot":{"start":"2026-12-01T10:00","end":"2026-12-01T10:00"}}`)
	wantErrors(t, verr, nil)
	_, verr = validate(t, f, en(), `{"period":"2026-12-01"}`)
	wantErrors(t, verr, map[string][]string{"period": {"The 期間 field must be an array."}})
	_, verr = validate(t, f, en(), `{"period":{"start":null,"until":"x"}}`)
	wantErrors(t, verr, map[string][]string{"period": {"The 期間 field must be an array."}})
}

func TestMultiValueErrorsKeyed(t *testing.T) {
	f := New("x")
	f.Text("name", "").Required()
	f.Tags("tags", "").MaxLength(3)
	f.Checkbox("choices", "").Options(Option{Value: "a", Label: "A"}, Option{Value: "1", Label: "One"})
	f.MultipleSelect("picks", "").Options(Option{Value: "1", Label: "One"})
	_, verr := validate(t, f, en(), `{"name":"","tags":["ok",5,"long one",""],"choices":["z","a"],"picks":["01"]}`)
	wantErrors(t, verr, map[string][]string{
		"name":      {"The Name field is required."},
		"tags":      {"The Tags field must be an array."},
		"tags.1":    {"The Tags field must be a string."},
		"tags.2":    {"The Tags field must not be greater than 3 characters."},
		"tags.3":    {"The Tags field must be a string."},
		"choices.0": {"The selected Choices is invalid."},
		"picks.0":   {"The selected Picks is invalid."},
	})
	// Plain keys first, then the item keys, then the after-hook keys ("01" fails picks.*'s strict in).
	wantOrder := []string{"name", "tags.1", "tags.2", "tags.3", "choices.0", "picks.0", "tags"}
	if got := verr.Order(); !reflect.DeepEqual(got, wantOrder) {
		t.Errorf("order %v, want %v", got, wantOrder)
	}
	_, verr = validate(t, f, en(), `{"name":"a","tags":"x","choices":{"a":"a"}}`)
	wantErrors(t, verr, map[string][]string{
		"tags":    {"The Tags field must be an array.", "The Tags field must be a list."},
		"choices": {"The Choices field must be a list.", "The Choices field must be an array."},
	})
}

func TestAllMessagesPerKey(t *testing.T) {
	f := New("x")
	f.Email("email", "").MaxLength(3)
	f.Number("qty", "").Min(5).Max(1)
	f.Text("code", "").MinLength(3).Pattern(`^[A-Z]+$`, "")
	_, verr := validate(t, f, en(), `{"email":"abcdef","qty":"3.5","code":"a"}`)
	wantErrors(t, verr, map[string][]string{
		"email": {"The Email field must be a valid email address.", "The Email field must not be greater than 3 characters."},
		"qty":   {"The Qty field must be an integer.", "The Qty field must be at least 5.", "The Qty field must not be greater than 1."},
		"code":  {"The Code field must be at least 3 characters.", "The Code field format is invalid."},
	})
	if got, want := verr.Error(), "The Email field must be a valid email address. (and 6 more errors)"; got != want {
		t.Errorf("summary %q", got)
	}
	// Custom messages and host rules, then unique last.
	f = New("x")
	f.Text("name", "名稱").Required().MaxLength(2).Messages(map[string]string{"max": ":attribute 太長（:max）"}).
		Rules(func(locale, attribute string, v any) string { return attribute + " host" })
	_, verr = validate(t, f, zhTW(), `{"name":"abc"}`)
	wantErrors(t, verr, map[string][]string{"name": {"名稱 太長（2）", "名稱 host"}})
	// A host rule does not run on a blank value (Laravel's closures are not implicit).
	_, verr = validate(t, f, zhTW(), `{"name":""}`)
	wantErrors(t, verr, map[string][]string{"name": {"名稱 為必填。"}})
}

func TestValidateRuleTable(t *testing.T) {
	f := New("x")
	f.URL("site", "")
	f.Email("mail", "")
	f.Number("n", "")
	f.Switch("on", "")
	f.Select("pick", "").Options(Option{Value: "1", Label: "One"}, Option{Value: "b", Label: "B"})
	cases := []struct {
		raw  string
		errs map[string][]string
	}{
		{`{"site":"https://example.com/a?b=1#c","mail":"a@b.co","n":"12","on":"1","pick":"b"}`, nil},
		{`{"site":"HTTP://localhost:8080","mail":"x.y+z@example.com","n":12,"on":0,"pick":"1"}`, nil},
		{`{"site":"ftp://example.com","mail":"a@","n":1.5,"on":2,"pick":1}`, map[string][]string{
			"site": {"The Site field must be a valid URL."},
			"mail": {"The Mail field must be a valid email address."},
			"n":    {"The N field must be an integer."},
			"on":   {"The On field must be true or false."},
			"pick": {"The Pick field must be a string."},
		}},
		{`{"site":"http://exa mple.com","mail":"a b@c.d","n":"012","on":"yes","pick":"c"}`, map[string][]string{
			"site": {"The Site field must be a valid URL."},
			"mail": {"The Mail field must be a valid email address."},
			"n":    {"The N field must be an integer."},
			"on":   {"The On field must be true or false."},
			"pick": {"The selected Pick is invalid."},
		}},
		// Rule::in is strict (laravel/framework 13, as locked): "01" is not the option "1".
		{`{"pick":"01","site":"http://[::1]:80/x","mail":"Name <a@b.c>"}`, map[string][]string{
			"mail": {"The Mail field must be a valid email address."},
			"pick": {"The selected Pick is invalid."},
		}},
		{`{"pick":["1"],"site":"https://例子.測試/路徑"}`, map[string][]string{
			"pick": {"The Pick field must be a string.", "The selected Pick is invalid."},
		}},
	}
	for _, c := range cases {
		_, verr := validate(t, f, en(), c.raw)
		wantErrors(t, verr, c.errs)
	}
}

func TestShowWhenFailOpen(t *testing.T) {
	build := func(rec source.Record) *Form {
		f := New("x").ForRecord(rec)
		f.Select("kind", "").Options(Option{Value: "person", Label: "P"}, Option{Value: "company", Label: "C"})
		f.Text("tax", "").Required().ShowWhen(Eq(Root("kind"), "company"))
		return f
	}
	taxRequired := []string{"The Tax field is required."}
	_, verr := validate(t, build(nil), en(), `{"kind":"person","tax":""}`)
	wantErrors(t, verr, nil)
	_, verr = validate(t, build(nil), en(), `{"kind":"company"}`)
	wantErrors(t, verr, map[string][]string{"tax": taxRequired})
	// A controller of the wrong shape, or one failing its own rules, leaves the field active.
	_, verr = validate(t, build(nil), en(), `{"kind":5}`)
	wantErrors(t, verr, map[string][]string{"kind": {"The Kind field must be a string.", "The selected Kind is invalid."}, "tax": taxRequired})
	_, verr = validate(t, build(nil), en(), `{"kind":"nope"}`)
	wantErrors(t, verr, map[string][]string{"kind": {"The selected Kind is invalid."}, "tax": taxRequired})
	// On a save, an absent controller counts with its stored value (its default on create).
	_, verr = validateSave(t, build(source.Record{"id": 1, "kind": "company"}), en(), `{}`)
	wantErrors(t, verr, map[string][]string{"tax": taxRequired})
	_, verr = validateSave(t, build(nil), en(), `{}`)
	wantErrors(t, verr, nil)

	// A read-only controller counts with its stored value, not the submitted one.
	f := New("x").ForRecord(source.Record{"id": 1, "kind": "company"})
	f.Select("kind", "").Options(Option{Value: "person", Label: "P"}, Option{Value: "company", Label: "C"}).ReadOnly()
	f.Text("tax", "").Required().ShowWhen(Eq(Root("kind"), "company"))
	_, verr = validate(t, f, en(), `{"kind":"person"}`)
	wantErrors(t, verr, map[string][]string{"tax": taxRequired})

	// Transitive on a save: an inactive controller contributes its stored value.
	f = New("x").ForRecord(source.Record{"id": 1, "a": true, "b": "yes"})
	f.Switch("a", "")
	f.Select("b", "").Options(Option{Value: "yes", Label: "Y"}, Option{Value: "no", Label: "N"}).ShowWhen(Eq(Root("a"), true))
	f.Text("c", "").Required().ShowWhen(Eq(Root("b"), "yes"))
	_, verr = validateSave(t, f, en(), `{"a":false,"b":"no"}`)
	wantErrors(t, verr, map[string][]string{"c": {"The C field is required."}})
	// The action-form view (Validate) reads the submitted "no" instead.
	_, verr = validate(t, f, en(), `{"a":false,"b":"no"}`)
	wantErrors(t, verr, nil)

	// A switch controlling a condition must be a real bool.
	f = New("x")
	f.Switch("vip", "")
	f.Text("note", "").Required().ShowWhen(Eq(Root("vip"), true))
	_, verr = validate(t, f, en(), `{"vip":"1"}`)
	wantErrors(t, verr, map[string][]string{"vip": {"The Vip field must be true or false."}, "note": {"The Note field is required."}})
	_, verr = validate(t, f, en(), `{"vip":false}`)
	wantErrors(t, verr, nil)

	// Decimal controllers compare canonically; numbers as numbers.
	f = New("x")
	f.Decimal("rate", "")
	f.Number("qty", "")
	f.Text("a", "").Required().ShowWhen(Eq(Root("rate"), "1.5"))
	f.Text("b", "").Required().ShowWhen(In(Root("qty"), 2, 3))
	f.Text("c", "").Required().ShowWhen(Not(Empty(Root("qty"))))
	_, verr = validate(t, f, en(), `{"rate":"1.50","qty":"3"}`)
	wantErrors(t, verr, map[string][]string{"a": {"The A field is required."}, "b": {"The B field is required."}, "c": {"The C field is required."}})
	_, verr = validate(t, f, en(), `{"rate":"1.49"}`)
	wantErrors(t, verr, nil)
}

// TestConditionsReadEvaluation: on Validate (a grid action form, upload extra children) showWhen
// and enableWhen read FormValidator's $evaluation (FormValidator.php l.68-112): an editable controller's submitted value, active or not, null
// when absent; a non-editable one's stored value. A controller failing its own rules, present or
// not, still leaves the fields it controls active.
func TestConditionsReadEvaluation(t *testing.T) {
	stored := source.Record{"id": int64(1), "kind": "company", "open": true, "lock": "on"}
	build := func(rec source.Record) *Form {
		f := New("x").ForRecord(rec)
		f.Select("kind", "").Options(Option{Value: "person", Label: "P"}, Option{Value: "company", Label: "C"})
		f.Switch("open", "")
		f.Text("lock", "").ReadOnly()
		f.Text("tax", "").Required().ShowWhen(Eq(Root("kind"), "company"))
		f.Text("memo", "").Required().EnableWhen(Eq(Root("open"), true))
		f.Text("seal", "").Required().ShowWhen(Eq(Root("lock"), "on"))
		return f
	}
	sealRequired := []string{"The Seal field is required."}
	cases := []struct {
		name string
		rec  source.Record
		raw  string
		errs map[string][]string
	}{
		// Absent editable controllers are null: tax and memo are inactive although the record
		// holds company and true; the read-only lock reads its stored "on".
		{"absent editable is null", stored, `{}`, map[string][]string{"seal": sealRequired}},
		{"submitted counts", stored, `{"kind":"company","open":true}`, map[string][]string{
			"tax": {"The Tax field is required."}, "memo": {"The Memo field is required."}, "seal": sealRequired}},
		// A forged value for a read-only controller is ignored: its stored value decides.
		{"read-only reads stored", stored, `{"lock":"off","seal":""}`, map[string][]string{"seal": sealRequired}},
		{"read-only on create is its default", nil, `{"lock":"on"}`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, verr := validate(t, build(c.rec), en(), c.raw)
			wantErrors(t, verr, c.errs)
		})
	}

	// A required controller that is not submitted fails its own rules, so the field it controls
	// fails open (Laravel validates every editable controller, present or not).
	f := New("x")
	f.Select("kind", "").Required().Options(Option{Value: "person", Label: "P"}, Option{Value: "company", Label: "C"})
	f.Text("tax", "").Required().ShowWhen(Eq(Root("kind"), "company"))
	_, verr := validate(t, f, en(), `{}`)
	wantErrors(t, verr, map[string][]string{"kind": {"The Kind field is required."}, "tax": {"The Tax field is required."}})

	// A controller inside an inactive branch still contributes its submitted value.
	g := New("x")
	g.Switch("a", "")
	g.Switch("b", "").ShowWhen(Eq(Root("a"), true))
	g.Text("c", "").Required().EnableWhen(Eq(Root("b"), true))
	_, verr = validate(t, g, en(), `{"a":false,"b":true}`)
	wantErrors(t, verr, map[string][]string{"c": {"The C field is required."}})
}

// TestConditionsReadPlannerView: a save (ValidateSave) reads RelationPlanner's view, the
// submitted value of an editable field only when it is taken (active by the planner's own
// activity) and submitted, else the stored one; FormValidator's rule failures still leave the
// fields a failing controller reads active (FormSaver passes the planner's evaluation as
// $rootValues, RelationPlanner.php l.69-71, l.571).
func TestConditionsReadPlannerView(t *testing.T) {
	build := func() *Form {
		f := New("x").ForRecord(source.Record{"id": int64(1), "a": false, "b": "no"})
		f.Switch("a", "")
		f.Select("b", "").Required().Options(Option{Value: "yes", Label: "Y"}, Option{Value: "no", Label: "N"}).ShowWhen(Eq(Root("a"), true))
		f.Text("c", "").Required().ShowWhen(Eq(Root("b"), "yes"))
		return f
	}
	// b is hidden, so its submitted "yes" is not taken: the stored "no" hides c.
	_, verr := validateSave(t, build(), en(), `{"a":false,"b":"yes"}`)
	wantErrors(t, verr, nil)
	// b shown and submitted: its value counts.
	_, verr = validateSave(t, build(), en(), `{"a":true,"b":"yes"}`)
	wantErrors(t, verr, map[string][]string{"c": {"The C field is required."}})
	// b hidden and not submitted fails its required rule: c fails open (FormValidator's
	// invalidPaths), while b itself, hidden, is not validated.
	_, verr = validateSave(t, build(), en(), `{"a":false}`)
	wantErrors(t, verr, map[string][]string{"c": {"The C field is required."}})

	// A remote select a failing controller leaves active is written only once eligible. Laravel's
	// RelationPlanner gates eligibility on its own activity, which ignores rule failures, so it
	// would write this id unchecked; Go checks every remote value it writes.
	f := build()
	f.Select("d", "").Remote(customersBy(customerRows(), nil), nil).ShowWhen(Eq(Root("b"), "yes"))
	_, verr = validateSave(t, f, remoteEnv(), `{"a":false,"c":"x","d":"99"}`)
	wantErrors(t, verr, map[string][]string{"d": {"Selection is not currently eligible."}})
	clean, verr := validateSave(t, f, remoteEnv(), `{"a":false,"c":"x","d":"2"}`)
	if verr != nil || clean["d"] != "2" {
		t.Errorf("eligible id: %v %v", clean, verr)
	}
}

func TestShowWhenEmptyAll(t *testing.T) {
	f := New("x")
	f.Text("a", "").Required().ShowWhen(All())
	_, verr := validate(t, f, en(), `{}`)
	wantErrors(t, verr, map[string][]string{"a": {"The A field is required."}})
	if _, err := f.Envelope(Env{SubmitURL: "/x"}, "create"); err != nil {
		t.Fatal(err)
	}
}

// uniqueSource is a DataSource that records its queries and answers rows.
type uniqueSource struct {
	source.DataSource
	queries []source.Query
	rows    []source.Record
	err     error
}

func (s *uniqueSource) Key() source.Key { return source.Key{Field: "id", Integer: true} }
func (s *uniqueSource) Query(_ context.Context, q source.Query) (source.Result, error) {
	s.queries = append(s.queries, q)
	return source.Result{Rows: s.rows}, s.err
}

func TestUniqueIgnoresSelf(t *testing.T) {
	src := &uniqueSource{}
	env := Env{Locale: "zh_TW", Source: src}
	f := New("x").ForRecord(source.Record{"id": int64(7), "mail": "a@x.tw"})
	f.Email("email", "電子郵件").Column("mail").Unique()
	if _, verr := validate(t, f, env, `{"email":"b@x.tw"}`); verr != nil {
		t.Fatal(verr)
	}
	want := source.Query{
		Conditions: []source.Condition{{Field: "mail", Op: source.Eq, Value: "b@x.tw"}, {Field: "id", Op: source.Ne, Value: int64(7)}},
		Limit:      1,
		NoCount:    true,
	}
	if len(src.queries) != 1 || !reflect.DeepEqual(src.queries[0], want) {
		t.Errorf("queries %#v", src.queries)
	}

	src.rows = []source.Record{{"id": int64(8)}}
	_, verr := validate(t, f, env, `{"email":"b@x.tw"}`)
	wantErrors(t, verr, map[string][]string{"email": {"電子郵件 已經存在。"}})

	// On create nothing is excluded; a null value or another failure is not looked up.
	src.queries = nil
	f = New("x")
	f.Email("email", "").Unique()
	validate(t, f, env, `{"email":"c@x.tw"}`)
	validate(t, f, env, `{"email":""}`)
	if len(src.queries) != 1 || len(src.queries[0].Conditions) != 1 {
		t.Errorf("queries %#v", src.queries)
	}

	// A source error is returned, not a refusal.
	src.err = errors.New("db down")
	_, err := f.Validate(context.Background(), env, map[string]any{"email": "d@x.tw"})
	var verr2 *page.ValidationError
	if err == nil || errors.As(err, &verr2) {
		t.Errorf("err %v", err)
	}
}
