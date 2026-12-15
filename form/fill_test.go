package form

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

func TestFillPerType(t *testing.T) {
	f := New("x")
	f.Text("name", "").Column("full_name")
	f.Textarea("memo", "")
	f.Email("email", "")
	f.Hidden("ref", "")
	f.Number("qty", "")
	f.Decimal("price", "")
	f.Currency("total", "")
	f.Date("day", "")
	f.Datetime("at", "")
	f.DateRange("period", "Period", "start_on", "end_on")
	f.DatetimeRange("slot", "Slot", "slot_from", "slot_to")
	f.Select("kind", "").Options(Option{Value: "a", Label: "A"})
	f.MultipleSelect("picks", "").Options(Option{Value: "a", Label: "A"}, Option{Value: "b", Label: "B"})
	f.Checkbox("boxes", "").Options(Option{Value: "a", Label: "A"})
	f.Tags("tags", "")
	f.Switch("on", "")
	f.Switch("off", "")
	f.Switch("one", "")
	f.Display("shown", "")
	f.Password("password", "").Hash(func(s string) (string, error) { return "h:" + s, nil })

	clean, verr := validate(t, f, en(), `{"name":"Ann","memo":"m","email":null,"ref":"r","qty":3,"price":"1.5","total":"-0",
		"day":"2026-12-12","at":"2026-12-12T09:30","period":{"start":"2026-01-01","end":null},
		"slot":{"start":"2026-01-01T08:00","end":"2026-01-02T17:45"},"kind":"a","picks":["b","a"],"boxes":[],"tags":["x","y"],
		"on":true,"off":"0","one":1,"shown":"forged","password":"pw"}`)
	if verr != nil {
		t.Fatal(verr)
	}
	write, err := f.Fill(clean)
	if err != nil {
		t.Fatal(err)
	}
	want := source.Record{
		"full_name": "Ann", "memo": "m", "email": nil, "ref": "r", "qty": int64(3),
		"price": "1.50", "total": "0",
		"day": "2026-12-12", "at": "2026-12-12 09:30:00",
		"start_on": "2026-01-01", "end_on": nil,
		"slot_from": "2026-01-01 08:00:00", "slot_to": "2026-01-02 17:45:00",
		"kind": "a", "picks": `["b","a"]`, "boxes": `[]`, "tags": `["x","y"]`,
		"on": true, "off": false, "one": true,
		"password": "h:pw",
	}
	if !reflect.DeepEqual(write, want) {
		for k := range want {
			if !reflect.DeepEqual(write[k], want[k]) {
				t.Errorf("%s: %#v, want %#v", k, write[k], want[k])
			}
		}
		for k := range write {
			if _, ok := want[k]; !ok {
				t.Errorf("unexpected %s: %#v", k, write[k])
			}
		}
	}

	// Null values: a range nulls both columns, a list and a decimal write null.
	write, err = f.Fill(map[string]any{"period": nil, "picks": nil, "price": nil, "at": nil, "on": nil})
	if err != nil {
		t.Fatal(err)
	}
	want = source.Record{"start_on": nil, "end_on": nil, "picks": nil, "price": nil, "at": nil, "on": nil}
	if !reflect.DeepEqual(write, want) {
		t.Errorf("nulls %#v", write)
	}

	// Decimal rounding is half up on the digits, never through a float (a value with more digits
	// than declared reaches Fill only from a Saving hook or an action handler).
	for in, out := range map[string]string{"1.005": "1.01", "-1.005": "-1.01", "0.994": "0.99", "12.": "12.00", "+3": "3.00", "999.995": "1000.00", "1280.5": "1280.50"} {
		write, _ := f.Fill(map[string]any{"price": in})
		if write["price"] != out {
			t.Errorf("price %s: %#v, want %s", in, write["price"], out)
		}
	}
}

// A dotted column is set in the JSON object of its first segment, as an embeds child is
// (Field::fill's embedded writer).
func TestFillDottedPathMerges(t *testing.T) {
	f := New("x")
	f.Text("meta.color", "")
	out, err := f.Fill(map[string]any{"meta": map[string]any{"color": "red"}})
	if err != nil || out["meta"] != `{"color":"red"}` {
		t.Errorf("%#v, %v", out, err)
	}
	f = New("x")
	f.Text("meta", "")
	f.Text("other.color", "").Column("meta.color")
	if _, err := f.Fill(map[string]any{"meta": "m", "other": map[string]any{"color": "red"}}); err == nil {
		t.Error("a column written whole and through a dotted path")
	}
}

func TestTrimAndBlankToNull(t *testing.T) {
	in := map[string]any{
		"a":    "  x ",
		"b":    "   ",
		"c":    []any{"", " y", map[string]any{"d": "\u3000", "e": []any{"\t z\n", ""}}},
		"n":    json.Number("5"),
		"big":  json.Number("12345678901234567890"),
		"f":    json.Number("1.5"),
		"g":    json.Number("1e2"),
		"zw":   "\u200b\u00a0x\ufeff",
		"t":    true,
		"null": nil,
		"goi":  -3, // a Saving hook's Go numbers
		"gou":  uint8(7),
		"gof":  float32(0.5),
	}
	got := Normalize(in)
	want := map[string]any{
		"a":    "x",
		"b":    nil,
		"c":    []any{nil, "y", map[string]any{"d": nil, "e": []any{"z", nil}}},
		"n":    int64(5),
		"big":  1.2345678901234567e19,
		"f":    1.5,
		"g":    100.0,
		"zw":   "x",
		"t":    true,
		"null": nil,
		"goi":  int64(-3),
		"gou":  int64(7),
		"gof":  0.5,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %#v\nwant %#v", got, want)
	}
	if in["a"] != "  x " {
		t.Error("Normalize changed its input")
	}
}

func TestHooks(t *testing.T) {
	ctx := context.Background()
	f := New("x")
	if fb, err := f.FireSubmitted(ctx, nil); fb != nil || err != nil {
		t.Error("no hook must be a no-op")
	}
	if err := f.FireDeleted(ctx, nil); err != nil {
		t.Error(err)
	}
	var order []string
	refusal := page.Invalid("note", "庫存不足")
	f.Submitted(func(_ context.Context, raw map[string]any) (*page.Feedback, error) {
		order = append(order, "submitted")
		return nil, nil
	}).Saving(func(_ context.Context, rec source.Record, values map[string]any) (*page.Feedback, error) {
		order = append(order, "saving")
		values["name"] = "changed"
		return page.Toast("info", "stop"), nil
	}).Saved(func(_ context.Context, rec source.Record) (*page.Feedback, error) {
		order = append(order, "saved")
		return nil, refusal
	}).Deleting(func(_ context.Context, rec source.Record) (*page.Feedback, error) {
		order = append(order, "deleting")
		return nil, nil
	}).Deleted(func(_ context.Context, rec source.Record) error {
		order = append(order, "deleted")
		return nil
	})
	values := map[string]any{"name": "a"}
	f.FireSubmitted(ctx, values)
	if fb, _ := f.FireSaving(ctx, source.Record{}, values); fb == nil || values["name"] != "changed" {
		t.Error("saving: feedback or mutation lost")
	}
	_, err := f.FireSaved(ctx, source.Record{})
	var verr *page.ValidationError
	if !errors.As(err, &verr) || verr != refusal {
		t.Errorf("saved error %v", err)
	}
	f.FireDeleting(ctx, source.Record{})
	f.FireDeleted(ctx, source.Record{})
	if want := []string{"submitted", "saving", "saved", "deleting", "deleted"}; !reflect.DeepEqual(order, want) {
		t.Errorf("order %v", order)
	}
	// Hooks set in a nested scope belong to the root form.
	f = New("x")
	f.Section("s", func(s *Form) {
		s.Submitted(func(context.Context, map[string]any) (*page.Feedback, error) { return page.Toast("info", "x"), nil })
	})
	if fb, _ := f.FireSubmitted(ctx, nil); fb == nil {
		t.Error("nested hook lost")
	}
}
