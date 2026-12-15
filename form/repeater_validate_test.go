package form

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// writeSource is a DataSource (integer key "id") over one stored record that records every write.
type writeSource struct {
	rec    source.Record
	writes []string
}

func (s *writeSource) Key() source.Key { return source.Key{Field: "id", Integer: true} }
func (s *writeSource) Query(context.Context, source.Query) (source.Result, error) {
	return source.Result{}, nil
}
func (s *writeSource) Find(context.Context, string) (source.Record, error) {
	return maps.Clone(s.rec), nil
}
func (s *writeSource) Create(_ context.Context, values source.Record) (string, error) {
	s.writes = append(s.writes, fmt.Sprint("create ", values))
	return "1", nil
}
func (s *writeSource) Update(_ context.Context, key string, values source.Record) error {
	s.writes = append(s.writes, fmt.Sprint("update ", key, " ", values))
	return nil
}
func (s *writeSource) Delete(_ context.Context, keys []string) (int, error) {
	s.writes = append(s.writes, fmt.Sprint("delete ", keys))
	return len(keys), nil
}

// persistRows saves raw as a Resource does, up to the write: the form is declared for the record
// src finds, ValidateSave judges raw, Fill makes the columns and src.Update writes them. It
// returns the refusal, or the error that is not one (a 500).
func persistRows(t *testing.T, build func(*Form), src *writeSource, raw string) (*page.ValidationError, error) {
	t.Helper()
	rec, _ := src.Find(context.Background(), "1")
	f := New("x").ForRecord(rec)
	build(f)
	env := Env{Locale: zh, Source: src, RecordKey: "1"}
	clean, err := f.ValidateSave(context.Background(), env, decodeValues(t, raw))
	if err != nil {
		var verr *page.ValidationError
		if errors.As(err, &verr) {
			return verr, nil
		}
		return nil, err
	}
	columns, err := f.Fill(clean)
	if err != nil {
		return nil, err
	}
	if len(columns) > 0 {
		return nil, src.Update(context.Background(), "1", columns)
	}
	return nil, nil
}

// sizeChart is brume-laravel's 欄位示範 尺寸表 (GridShowcaseController).
func sizeChart(f *Form) {
	f.Table("size_chart", "尺寸表", func(r *Form) {
		r.Text("size", "尺寸").Required().MaxLength(10)
		r.Number("chest", "胸圍").Min(0)
		r.Number("length", "衣長").Min(0)
		r.Number("shoulder", "肩寬").Min(0)
		r.Select("fit", "版型").Options(Option{Value: "regular", Label: "標準"}, Option{Value: "loose", Label: "寬鬆"}).Default("regular").
			When("loose", func(r *Form) { r.Text("ease", "寬鬆說明").Required().MaxLength(30) })
	}).Max(8)
}

func rowsOf(t *testing.T, clean map[string]any, path string) []any {
	t.Helper()
	v, ok := lookup(clean, path)
	if !ok {
		t.Fatalf("clean values %v have no %s", clean, path)
	}
	rows, ok := v.([]any)
	if !ok {
		t.Fatalf("%s = %#v", path, v)
	}
	return rows
}

func TestRepeaterBranchesPerRow(t *testing.T) {
	stored := source.Record{"id": int64(1), "size_chart": `[` +
		`{"_brume":{"key":"r1"},"size":"S","chest":92,"fit":"regular","ease":"stored ease"},` +
		`{"_brume":{"key":"r2"},"size":"M","chest":98,"fit":"regular"}]`}
	build := func() *Form {
		f := New("x").ForRecord(stored)
		sizeChart(f)
		return f
	}

	t.Run("a forged hidden cell keeps the stored one", func(t *testing.T) {
		clean, verr := validateSave(t, build(), zhTW(), `{"size_chart":[`+
			`{"_brume":{"key":"r1"},"size":"S","chest":90,"fit":"regular","ease":"forged"},`+
			`{"_brume":{"key":"r2"},"size":"M","fit":"regular","ease":"forged too"},`+
			`{"_brume":{"key":"new"},"size":"L","fit":"regular","ease":"forged new"}]}`)
		wantErrors(t, verr, nil)
		rows := rowsOf(t, clean, "size_chart")
		if len(rows) != 3 {
			t.Fatalf("rows %v", rows)
		}
		if got := rows[0].(map[string]any); got["ease"] != "stored ease" || got["chest"] != int64(90) {
			t.Errorf("row r1 = %v", got)
		}
		for _, i := range []int{1, 2} {
			if got, ok := rows[i].(map[string]any)["ease"]; ok {
				t.Errorf("row %d has ease %v", i, got)
			}
		}
		if fmt.Sprint(rows[2].(map[string]any)["_brume"]) != "map[key:new]" {
			t.Errorf("row 3 identity %v", rows[2])
		}
		// A Resource judges the clean values again after Saving: the same rows come back.
		f := build()
		again, err := f.ValidateSave(context.Background(), zhTW(), clean)
		if err != nil || !reflect.DeepEqual(again, clean) {
			t.Errorf("second run %v, %v; want %v", again, err, clean)
		}
		if f.root().rowPlan["size_chart.0"].stored["ease"] != "stored ease" {
			t.Errorf("second plan %+v", f.root().rowPlan["size_chart.0"])
		}
	})

	t.Run("a loose row without ease is required, per row", func(t *testing.T) {
		_, verr := validateSave(t, build(), zhTW(), `{"size_chart":[`+
			`{"_brume":{"key":"r1"},"size":"S","fit":"regular"},`+
			`{"_brume":{"key":"r2"},"size":"M","fit":"loose"}]}`)
		wantErrors(t, verr, map[string][]string{"size_chart.1.ease": {"寬鬆說明 為必填。"}})
	})

	t.Run("a loose row keeps its ease; an omitted fit reads the stored one", func(t *testing.T) {
		clean, verr := validateSave(t, build(), zhTW(), `{"size_chart":[`+
			`{"_brume":{"key":"r2"},"size":"M","fit":"loose","ease":"寬"},`+
			`{"_brume":{"key":"r1"},"size":"S","ease":"forged"}]}`)
		wantErrors(t, verr, nil)
		rows := rowsOf(t, clean, "size_chart")
		if got := rows[0].(map[string]any); got["ease"] != "寬" || got["fit"] != "loose" {
			t.Errorf("row r2 = %v", got)
		}
		if got := rows[1].(map[string]any); got["ease"] != "stored ease" {
			t.Errorf("row r1 = %v", got)
		}
	})

	t.Run("a new row without fit takes the default branch", func(t *testing.T) {
		clean, verr := validateSave(t, build(), zhTW(), `{"size_chart":[{"_brume":{"key":"n"},"size":"XL","ease":"x"}]}`)
		wantErrors(t, verr, nil)
		if row := rowsOf(t, clean, "size_chart")[0].(map[string]any); fmt.Sprint(row) != "map[_brume:map[key:n] size:XL]" {
			t.Errorf("row = %v", row)
		}
	})

	t.Run("10 000 rows over max", func(t *testing.T) {
		rows := make([]string, 10000)
		for i := range rows {
			rows[i] = fmt.Sprintf(`{"_brume":{"key":"k%d"},"size":"S","fit":"loose"}`, i)
		}
		_, verr := validateSave(t, build(), zhTW(), `{"size_chart":[`+strings.Join(rows, ",")+`]}`)
		wantErrors(t, verr, map[string][]string{"size_chart": {"尺寸表 不得超過 8 個項目。"}})
	})

	t.Run("the row plan matches stored rows by key", func(t *testing.T) {
		f := build()
		_, verr := validateSave(t, f, zhTW(), `{"size_chart":[{"_brume":{"key":"r2"},"size":"M"},{"_brume":{"key":"r1"},"size":"S"},{"_brume":{"key":"n"},"size":"L"}]}`)
		wantErrors(t, verr, nil)
		plan := f.root().rowPlan
		for path, want := range map[string]string{"size_chart.0": "r2", "size_chart.1": "r1", "size_chart.2": "n"} {
			row := plan[path]
			if row == nil || row.key != want || row.template != "size_chart" || row.path != path {
				t.Fatalf("plan %s = %+v", path, row)
			}
			if !reflect.DeepEqual(row.chain, []rowRef{{Path: "size_chart", Key: want}}) {
				t.Errorf("chain %v", row.chain)
			}
		}
		if plan["size_chart.0"].stored["size"] != "M" || plan["size_chart.1"].stored["ease"] != "stored ease" || len(plan["size_chart.2"].stored) != 0 {
			t.Errorf("stored rows %v / %v / %v", plan["size_chart.0"].stored, plan["size_chart.1"].stored, plan["size_chart.2"].stored)
		}
		if plan["size_chart.1"].submitted["size"] != "S" || plan["size_chart.1"].submitted["_brume"] != nil {
			t.Errorf("submitted %v", plan["size_chart.1"].submitted)
		}
	})
}

func TestRepeaterLegacyRowMatchesItsRenderedKey(t *testing.T) {
	stored := source.Record{"id": int64(7), "lines": `[{"sku":"A","note":"legacy note"}]`}
	build := func() *Form {
		f := New("訂單").ForRecord(stored)
		f.Repeater("lines", "Lines", func(r *Form) {
			r.Text("sku", "Sku").Required()
			r.Text("note", "Note").ReadOnly()
		})
		return f
	}
	// The key render gives the legacy row, without Env.RecordKey: from the source's key field.
	env := Env{Locale: zh, SubmitURL: "/admin/orders/7", Source: &writeSource{}}
	pg := envelopeJSON(t, build(), env, "edit")
	key := pg["values"].(map[string]any)["lines"].([]any)[0].(map[string]any)["_brume"].(map[string]any)["key"].(string)
	if !strings.HasPrefix(key, "legacy:") {
		t.Fatalf("key %q", key)
	}
	f := build()
	clean, verr := validateSave(t, f, env, `{"lines":[{"_brume":{"key":"`+key+`"},"sku":"B","note":"forged"}]}`)
	wantErrors(t, verr, nil)
	if row := rowsOf(t, clean, "lines")[0].(map[string]any); row["note"] != "legacy note" || row["sku"] != "B" {
		t.Errorf("row %v", row)
	}
	if got := f.root().rowPlan["lines.0"]; got == nil || got.stored["note"] != "legacy note" {
		t.Errorf("plan %+v", got)
	}
}

func TestRepeaterShapes(t *testing.T) {
	build := func(f *Form) {
		f.Repeater("items", "項目", func(r *Form) { r.Text("name", "名稱") }).Max(2)
	}
	stored := source.Record{"id": int64(1), "items": `[{"_brume":{"key":"s"},"name":"kept"}]`}
	many := make([]string, 10000)
	for i := range many {
		many[i] = fmt.Sprintf(`{"_brume":{"key":"k%d"}}`, i)
	}
	long := strings.Repeat("a", 513)
	cases := map[string]struct {
		raw  string
		want map[string][]string
	}{
		"non-list":       {`{"items":{"a":{"_brume":{"key":"a"}}}}`, map[string][]string{"items": {"項目 必須是清單。", "項目 必須是陣列。"}}},
		"scalar":         {`{"items":"x"}`, map[string][]string{"items": {"項目 必須是陣列。", "項目 必須是清單。"}}},
		"scalar row":     {`{"items":[{"_brume":{"key":"a"}},5]}`, map[string][]string{"items": {"項目 必須是陣列。"}}},
		"list row":       {`{"items":[[1]]}`, map[string][]string{"items": {"項目 必須是陣列。"}}},
		"identity id":    {`{"items":[{"_brume":{"key":"a","id":"1"}}]}`, map[string][]string{"items.0": {"Invalid relation graph."}}},
		"no identity":    {`{"items":[{"_brume":{"key":"a"}},{"name":"x"}]}`, map[string][]string{"items.1": {"Invalid relation graph."}}},
		"empty key":      {`{"items":[{"_brume":{"key":""}}]}`, map[string][]string{"items.0": {"Invalid relation graph."}}},
		"number key":     {`{"items":[{"_brume":{"key":1}}]}`, map[string][]string{"items.0": {"Invalid relation graph."}}},
		"identity list":  {`{"items":[{"_brume":["a"]}]}`, map[string][]string{"items.0": {"Invalid relation graph."}}},
		"513-byte key":   {`{"items":[{"_brume":{"key":"` + long + `"}}]}`, map[string][]string{"items.0": {"Invalid relation graph."}}},
		"duplicate keys": {`{"items":[{"_brume":{"key":"a"}},{"_brume":{"key":"a"}}]}`, map[string][]string{"items.1": {"Invalid relation graph."}}},
		"last bad row":   {`{"items":[{"_brume":{"key":""}},{"_brume":{"key":"b"}}]}`, map[string][]string{"items.0": {"Invalid relation graph."}}},
		"over max":       {`{"items":[` + strings.Join(many, ",") + `]}`, map[string][]string{"items": {"項目 不得超過 2 個項目。"}}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			src := &writeSource{rec: stored}
			verr, err := persistRows(t, build, src, c.raw)
			if err != nil {
				t.Fatal(err)
			}
			wantErrors(t, verr, c.want)
			if verr == nil {
				t.Error("no refusal")
			}
			if len(src.writes) > 0 {
				t.Errorf("written %v", src.writes)
			}
		})
	}

	t.Run("a 512-byte key is accepted", func(t *testing.T) {
		clean, verr := validateSave(t, declare(stored, build), zhTW(), `{"items":[{"_brume":{"key":"`+long[:512]+`"}}]}`)
		wantErrors(t, verr, nil)
		if len(rowsOf(t, clean, "items")) != 1 {
			t.Errorf("clean %v", clean)
		}
	})

	t.Run("the last malformed row is the one reported", func(t *testing.T) {
		_, verr := validateSave(t, declare(stored, build), zhTW(), `{"items":[{"_brume":{"key":""}},{"_brume":{"key":"b","id":"1"}}]}`)
		wantErrors(t, verr, map[string][]string{"items.1": {"Invalid relation graph."}})
	})

	t.Run("nested shapes", func(t *testing.T) {
		nested := func(f *Form) {
			f.Repeater("items", "項目", func(r *Form) {
				r.Repeater("lines", "明細", func(r *Form) { r.Number("qty", "數量").Min(1) })
			})
		}
		for raw, want := range map[string]map[string][]string{
			`{"items":[{"_brume":{"key":"a"},"lines":[{"_brume":{"key":"x"},"qty":1},{"_brume":{"key":"x"}}]}]}`: {"items.0.lines.1": {"Invalid relation graph."}},
			`{"items":[{"_brume":{"key":"a"},"lines":[5]}]}`:                                                     {"items.0.lines": {"明細 必須是陣列。"}},
			`{"items":[{"_brume":{"key":"a"}},{"_brume":{"key":"b"},"lines":[{"_brume":{"key":"x"},"qty":0}]}]}`: {"items.1.lines.0.qty": {"數量 至少 1。"}},
		} {
			src := &writeSource{rec: source.Record{"id": int64(1)}}
			verr, err := persistRows(t, nested, src, raw)
			if err != nil {
				t.Fatal(err)
			}
			wantErrors(t, verr, want)
			if len(src.writes) > 0 {
				t.Errorf("written %v", src.writes)
			}
		}
	})

	t.Run("broken storage is a 500 without the stored text", func(t *testing.T) {
		for _, bad := range []any{`[{"_brume":{"key":"secret-1"},`, `["secret-2"]`, `[{"_brume":{"key":"secret-3"}},5]`, `[{"_brume":{"key":"secret-4","id":"9"}}]`} {
			src := &writeSource{rec: source.Record{"id": int64(1), "items": bad}}
			verr, err := persistRows(t, build, src, `{"items":[]}`)
			if err == nil || verr != nil {
				t.Fatalf("stored %v: refusal %v, error %v", bad, verr, err)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("the error echoes the stored text: %v", err)
			}
			if len(src.writes) > 0 {
				t.Errorf("written %v", src.writes)
			}
		}
		// Not submitted: still read, as Laravel's planner reads every collection.
		src := &writeSource{rec: source.Record{"id": int64(1), "items": `{`}}
		if _, err := persistRows(t, build, src, `{}`); err == nil {
			t.Error("no error for an unsubmitted repeater over broken storage")
		}
	})
}

func TestRepeaterFirstFailingRow(t *testing.T) {
	build := func() *Form {
		f := New("x")
		f.Text("title", "標題").Required()
		f.Repeater("items", "項目", func(r *Form) {
			r.Text("name", "名稱").Required()
			r.Number("qty", "數量").Min(1)
		})
		return f
	}
	rows := `[{"_brume":{"key":"a"},"name":"ok"},{"_brume":{"key":"b"},"qty":0},{"_brume":{"key":"c"},"name":"ok"},{"_brume":{"key":"d"},"qty":-1}]`

	_, verr := validateSave(t, build(), zhTW(), `{"title":"t","items":`+rows+`}`)
	wantErrors(t, verr, map[string][]string{"items.1.name": {"名稱 為必填。"}, "items.1.qty": {"數量 至少 1。"}})

	_, verr = validateSave(t, build(), zhTW(), `{"items":`+rows+`}`)
	wantErrors(t, verr, map[string][]string{"title": {"標題 為必填。"}})

	t.Run("nested rows chain their paths", func(t *testing.T) {
		f := New("x")
		f.Repeater("items", "項目", func(r *Form) {
			r.Text("name", "名稱")
			r.Repeater("lines", "明細", func(r *Form) { r.Number("qty", "數量").Required() })
		})
		_, verr := validateSave(t, f, zhTW(), `{"items":[{"_brume":{"key":"a"},"lines":[]},{"_brume":{"key":"b"},"lines":[{"_brume":{"key":"x"},"qty":1},{"_brume":{"key":"y"},"qty":2},{"_brume":{"key":"z"}}]}]}`)
		wantErrors(t, verr, map[string][]string{"items.1.lines.2.qty": {"數量 為必填。"}})
	})

	t.Run("a row's own after hooks", func(t *testing.T) {
		f := New("x")
		f.Repeater("items", "項目", func(r *Form) {
			r.Tags("tags", "標籤").MaxLength(2)
		})
		_, verr := validateSave(t, f, en(), `{"items":[{"_brume":{"key":"a"},"tags":["ok","long"]}]}`)
		wantErrors(t, verr, map[string][]string{"items.0.tags.1": {"The 標籤 field must not be greater than 2 characters."}})
	})
}

func TestRepeaterDistinct(t *testing.T) {
	build := func() *Form {
		f := New("x")
		f.Repeater("size_chart", "尺寸表", func(r *Form) {
			r.Text("size", "尺寸")
			r.Embeds("meta", "附加", func(e *Form) { e.Text("code", "代碼") })
		}).Distinct("size").Distinct("meta.code")
		return f
	}
	row := func(key, size string) string {
		return `{"_brume":{"key":"` + key + `"},"size":` + size + `}`
	}
	_, verr := validateSave(t, build(), zhTW(), `{"size_chart":[`+row("a", `"S"`)+`,`+row("b", `"M"`)+`,`+row("c", `"S"`)+`]}`)
	wantErrors(t, verr, map[string][]string{"size_chart.2.size": {"Invalid relation graph."}})

	clean, verr := validateSave(t, build(), zhTW(), `{"size_chart":[`+row("a", `""`)+`,`+row("b", `""`)+`,`+row("c", `null`)+`,{"_brume":{"key":"d"}}]}`)
	wantErrors(t, verr, nil)
	if len(rowsOf(t, clean, "size_chart")) != 4 {
		t.Errorf("clean %v", clean)
	}

	_, verr = validateSave(t, build(), zhTW(), `{"size_chart":[{"_brume":{"key":"a"},"meta":{"code":"X"}},{"_brume":{"key":"b"},"meta":{"code":"X"}}]}`)
	wantErrors(t, verr, map[string][]string{"size_chart.1.meta.code": {"Invalid relation graph."}})

	t.Run("a row error comes before a duplicate", func(t *testing.T) {
		f := New("x")
		f.Repeater("items", "項目", func(r *Form) { r.Text("size", "尺寸").MaxLength(1) }).Distinct("size")
		_, verr := validateSave(t, f, zhTW(), `{"items":[{"_brume":{"key":"a"},"size":"S"},{"_brume":{"key":"b"},"size":"S"},{"_brume":{"key":"c"},"size":"XL"}]}`)
		wantErrors(t, verr, map[string][]string{"items.2.size": {"尺寸 不得超過 1 個字元。"}})
	})
}

func TestRepeaterCounts(t *testing.T) {
	f := New("x")
	f.Repeater("items", "項目", func(r *Form) { r.Text("name", "名稱") }).Min(1)
	_, verr := validateSave(t, f, zhTW(), `{"items":[]}`)
	wantErrors(t, verr, map[string][]string{"items": {"項目 至少 1 個項目。"}})

	f = New("x")
	f.Repeater("items", "項目", func(r *Form) { r.Text("name", "名稱") }).Max(2)
	_, verr = validateSave(t, f, zhTW(), `{"items":[{"_brume":{"key":"a"}},{"_brume":{"key":"b"}},{"_brume":{"key":"c"}}]}`)
	wantErrors(t, verr, map[string][]string{"items": {"項目 不得超過 2 個項目。"}})

	t.Run("an absent repeater is not judged", func(t *testing.T) {
		f := New("x")
		f.Repeater("items", "項目", func(r *Form) { r.Text("name", "名稱") }).Min(1)
		clean, verr := validateSave(t, f, zhTW(), `{}`)
		wantErrors(t, verr, nil)
		if _, ok := clean["items"]; ok {
			t.Errorf("clean %v", clean)
		}
	})

	t.Run("required", func(t *testing.T) {
		f := New("x")
		f.Repeater("items", "項目", func(r *Form) { r.Text("name", "名稱") }).Required()
		_, verr := validateSave(t, f, en(), `{"items":[]}`)
		wantErrors(t, verr, map[string][]string{"items": {"The 項目 field is required."}})
	})
}

func TestRepeaterInactiveOrReadOnly(t *testing.T) {
	stored := source.Record{"id": int64(1), "on": false, "items": `[{"_brume":{"key":"s"},"name":"kept"}]`}
	for name, decl := range map[string]func(*Form){
		"inactive": func(f *Form) {
			f.Switch("on", "On")
			f.Repeater("items", "項目", func(r *Form) { r.Text("name", "名稱").Required() }).ShowWhen(Eq(Root("on"), true))
		},
		"read-only": func(f *Form) {
			f.Switch("on", "On")
			f.Repeater("items", "項目", func(r *Form) { r.Text("name", "名稱").Required() }).ReadOnly()
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := declare(stored, decl)
			clean, verr := validateSave(t, f, zhTW(), `{"on":false,"items":[{"_brume":{"key":"a"}},{"_brume":{"key":"a"}},5]}`)
			wantErrors(t, verr, nil)
			if _, ok := clean["items"]; ok {
				t.Errorf("clean %v", clean)
			}
			if row := f.root().rowPlan["items.0"]; row == nil || row.key != "s" || row.submitted["name"] != "kept" {
				t.Errorf("plan %+v", row)
			}
		})
	}

	t.Run("an inactive nested repeater leaves its rows out of the row", func(t *testing.T) {
		f := New("x").ForRecord(source.Record{"id": int64(1), "items": `[{"_brume":{"key":"a"},"kind":"x","lines":[{"_brume":{"key":"l"},"qty":5}]}]`})
		f.Repeater("items", "項目", func(r *Form) {
			r.Select("kind", "Kind").Options(opts("x", "y")...).When("y", func(r *Form) {
				r.Repeater("lines", "明細", func(r *Form) { r.Number("qty", "數量").Min(1) })
			})
		})
		clean, verr := validateSave(t, f, zhTW(), `{"items":[{"_brume":{"key":"a"},"kind":"x","lines":[{"_brume":{"key":"l"},"qty":0},{"_brume":{"key":"l"}}]}]}`)
		wantErrors(t, verr, nil)
		if row := rowsOf(t, clean, "items")[0].(map[string]any); fmt.Sprint(row) != "map[_brume:map[key:a] kind:x]" {
			t.Errorf("row %v", row)
		}
		if row := f.root().rowPlan["items.0.lines.0"]; row == nil || row.key != "l" || fmt.Sprint(row.submitted["qty"]) != "5" {
			t.Errorf("nested plan %+v", row)
		}
	})
}

func TestRepeaterRowConditionsReadEveryRow(t *testing.T) {
	f := New("x")
	f.Repeater("items", "項目", func(r *Form) {
		r.Text("name", "名稱")
		r.Text("note", "備註").Required().ShowWhen(Eq(Root("items.0.name"), "main"))
	})
	f.Text("summary", "摘要").Required().ShowWhen(Eq(Root("items.1.name"), "x"))
	_, verr := validateSave(t, f, zhTW(), `{"items":[{"_brume":{"key":"a"},"name":"main","note":"n"},{"_brume":{"key":"b"},"name":"x"}]}`)
	wantErrors(t, verr, map[string][]string{"summary": {"摘要 為必填。"}})
	_, verr = validateSave(t, f, zhTW(), `{"summary":"s","items":[{"_brume":{"key":"a"},"name":"main","note":"n"},{"_brume":{"key":"b"},"name":"x"}]}`)
	wantErrors(t, verr, map[string][]string{"items.1.note": {"備註 為必填。"}})
	clean, verr := validateSave(t, f, zhTW(), `{"items":[{"_brume":{"key":"a"},"name":"other"},{"_brume":{"key":"b"},"name":"y","note":"dropped"}]}`)
	wantErrors(t, verr, nil)
	if fmt.Sprint(clean["items"]) != "[map[_brume:map[key:a] name:other] map[_brume:map[key:b] name:y]]" {
		t.Errorf("clean %v", clean)
	}

	t.Run("a switch read by a row condition is strict", func(t *testing.T) {
		f := New("x")
		f.Repeater("items", "項目", func(r *Form) {
			r.Switch("on", "On")
			r.Text("note", "備註").ShowWhen(Eq(Row("on"), true))
		})
		_, verr := validateSave(t, f, en(), `{"items":[{"_brume":{"key":"a"},"on":"1"}]}`)
		wantErrors(t, verr, map[string][]string{"items.0.on": {"The On field must be true or false."}})
	})
}

// declare is a form for rec declared by build.
func declare(rec source.Record, build func(*Form)) *Form {
	f := New("x").ForRecord(rec)
	build(f)
	return f
}

// A Row condition reads an Embeds field of its row, at the top level of rows and in a nested
// row: the field it shows is judged and saved only while the embedded value matches.
func TestRowConditionReadsEmbeds(t *testing.T) {
	build := func() *Form {
		f := New("x").ForRecord(source.Record{"id": int64(1), "items": `[{"_brume":{"key":"a"},"meta":{"kind":"x","z":1},"lines":[{"_brume":{"key":"l"},"spec":{"kind":"y"}}]}]`})
		f.Repeater("items", "Items", func(r *Form) {
			r.Embeds("meta", "Meta", func(m *Form) { m.Text("kind", "Kind") })
			r.Text("note", "Note").Required().ShowWhen(Eq(Row("meta.kind"), "x"))
			r.Repeater("lines", "Lines", func(l *Form) {
				l.Embeds("spec", "Spec", func(s *Form) { s.Text("kind", "Kind") })
				l.Text("memo", "Memo").Required().ShowWhen(Eq(Row("spec.kind"), "x"))
			})
		})
		return f
	}
	_, verr := validateSave(t, build(), rowEnv(), `{"items":[{"_brume":{"key":"a"},"meta":{"kind":"x"},"lines":[{"_brume":{"key":"l"},"spec":{"kind":"y"}}]}]}`)
	wantErrors(t, verr, map[string][]string{"items.0.note": {"Note 為必填。"}})
	_, verr = validateSave(t, build(), rowEnv(), `{"items":[{"_brume":{"key":"a"},"meta":{"kind":"y"},"note":"n","lines":[{"_brume":{"key":"l"},"spec":{"kind":"x"}}]}]}`)
	wantErrors(t, verr, map[string][]string{"items.0.lines.0.memo": {"Memo 為必填。"}})

	// Shown fields are saved; a hidden one is not, the embedded objects keep their other keys.
	out := fillSave(t, build(), rowEnv(), `{"items":[{"_brume":{"key":"a"},"meta":{"kind":"y"},"note":"dropped","lines":[{"_brume":{"key":"l"},"spec":{"kind":"x"},"memo":"m"}]}]}`)
	if want := `[{"_brume":{"key":"a"},"meta":{"kind":"y","z":1},"lines":[{"_brume":{"key":"l"},"spec":{"kind":"x"},"memo":"m"}]}]`; out["items"] != want {
		t.Errorf("items %v\nwant  %s", out["items"], want)
	}
}
