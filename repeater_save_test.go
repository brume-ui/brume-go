package brume

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/internal/contract"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// TestRepeaterResourceSave saves a JSON repeater through a Resource: the rows are matched with
// the locked record's stored rows by key and merged into them.
func TestRepeaterResourceSave(t *testing.T) {
	const stored = `[{"_brume":{"key":"A"},"sku":"a","x":"keep"},{"_brume":{"key":"B"},"sku":"b"},` +
		`{"_brume":{"key":"C"},"qty":3,"sku":"c","lines":[{"_brume":{"key":"L"},"note":"n","u":1}]}]`
	newResource := func(items string) (*memSource, *ordersResource) {
		src := newMemSource(source.Record{"customer": "Ann", "items": items})
		res := &ordersResource{src: src}
		res.hooks = func(f *form.Form) {
			f.Repeater("items", "明細", func(r *form.Form) {
				r.Text("sku", "料號").Required()
				r.Number("qty", "數量").Min(1)
				r.Repeater("lines", "備註", func(l *form.Form) { l.Text("note", "備註") })
			})
			// Saving changes the record and the values; the rows still match the locked record.
			f.Saving(func(_ context.Context, rec source.Record, values map[string]any) (*bpage.Feedback, error) {
				rec["items"] = `[{"_brume":{"key":"A"},"sku":"from saving"}]`
				return nil, nil
			})
		}
		return src, res
	}

	t.Run("saved by key", func(t *testing.T) {
		src, res := newResource(stored)
		a := resourceAdmin(t, admin, everything, res)
		w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{
			"customer": "Ann",
			"items": []any{
				map[string]any{"_brume": map[string]any{"key": "C"}, "sku": "c2", "lines": []any{
					map[string]any{"_brume": map[string]any{"key": "L"}, "note": "n2"},
					map[string]any{"_brume": map[string]any{"key": "M"}, "note": "m"},
				}},
				map[string]any{"_brume": map[string]any{"key": "A"}, "sku": "a", "qty": 2},
			},
		}), formHdr)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		contract.Assert(t, jsonBody(t, w), "FormSubmitResponse")
		want := `[{"_brume":{"key":"C"},"qty":3,"sku":"c2","lines":[{"_brume":{"key":"L"},"note":"n2","u":1},{"_brume":{"key":"M"},"note":"m"}]},` +
			`{"_brume":{"key":"A"},"sku":"a","x":"keep","qty":2}]`
		if got := src.row(1)["items"]; got != want {
			t.Errorf("stored\n%v\nwant\n%s", got, want)
		}
	})

	t.Run("untouched rows write nothing", func(t *testing.T) {
		spaced := `[ {"_brume": {"key": "A"}, "sku": "a"}, {"_brume": {"key": "B"}, "sku": "b"} ]`
		src, res := newResource(spaced)
		res.hooks = func(f *form.Form) {
			f.Repeater("items", "明細", func(r *form.Form) {
				r.Text("sku", "料號").Required()
			})
		}
		a := resourceAdmin(t, admin, everything, res)
		src.log = nil
		w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{
			"customer": "Ann",
			"items": []any{
				map[string]any{"_brume": map[string]any{"key": "A"}, "sku": "a"},
				map[string]any{"_brume": map[string]any{"key": "B"}, "sku": "b"},
			},
		}), formHdr)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		contract.Assert(t, jsonBody(t, w), "FormSubmitResponse")
		if src.row(1)["items"] != spaced {
			t.Errorf("stored %v", src.row(1)["items"])
		}
	})

	t.Run("a refusal writes nothing", func(t *testing.T) {
		for name, items := range map[string]any{
			"row error":    []any{map[string]any{"_brume": map[string]any{"key": "A"}, "sku": "a", "qty": 0}},
			"bad identity": []any{map[string]any{"_brume": map[string]any{"key": "A", "id": "1"}, "sku": "a"}},
		} {
			src, res := newResource(stored)
			a := resourceAdmin(t, admin, everything, res)
			src.log = nil
			w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "Bob", "items": items}), formHdr)
			if w.Code != 422 {
				t.Fatalf("%s: %d %s", name, w.Code, w.Body)
			}
			body := jsonBody(t, w)
			contract.Assert(t, body, "ErrorResponse")
			wantErrs := map[string]any{"items.0.qty": []any{"數量 至少 1。"}}
			if name == "bad identity" {
				wantErrs = map[string]any{"items.0": []any{"Invalid relation graph."}}
			}
			if !reflect.DeepEqual(body["errors"], wantErrs) {
				t.Errorf("%s: errors %v", name, body["errors"])
			}
			if slices.Contains(src.log, "update 1(tx)") || src.row(1)["items"] != stored || src.row(1)["customer"] != "Ann" {
				t.Errorf("%s: log %v, row %v", name, src.log, src.row(1))
			}
		}
	})
}
