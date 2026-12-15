package brume

import (
	"context"
	"encoding/json"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/internal/contract"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/upload"
)

const (
	rowA  = "brume/brume.products/a-line.png"
	rowB  = "brume/brume.products/b.png"
	rowC  = "brume/brume.products/c.png"
	rowsK = `[{"_brume":{"key":"A"},"sku":"a","x":"ka","lines":[{"_brume":{"key":"L"},"pic":"` + rowA + `"}]},` +
		`{"_brume":{"key":"B"},"sku":"b","x":"kb","photo":"` + rowB + `"},` +
		`{"_brume":{"key":"C"},"sku":"c","x":"kc","photo":"` + rowC + `"}]`
	foreignText = "這個檔案不屬於這筆資料，請重新上傳。"
)

// rowUploadEnv is a products Resource whose record 1 holds the rows of rowsK, each file stored.
// items declares the repeater (readOnly makes it read-only); inTx records, from the Saved hook,
// whether B's file still existed inside the transaction.
func rowUploadEnv(t *testing.T, readOnly bool, inTx *[]bool) uploadEnv {
	t.Helper()
	return rowUploadEnvWith(t, rowsK, inTx, func(items *form.Field) {
		if readOnly {
			items.ReadOnly()
		}
	})
}

// rowUploadEnvWith is rowUploadEnv over the stored rows items, more declaring more on the
// repeater.
func rowUploadEnvWith(t *testing.T, items string, inTx *[]bool, more func(items *form.Field)) uploadEnv {
	t.Helper()
	e := newUploadEnv(t, admin, productAbilities, source.Record{"name": "P", "items": items})
	e.res.fields = func(f *form.Form) {
		f.Text("name", "名稱")
		items := f.Repeater("items", "明細", func(r *form.Form) {
			r.Text("sku", "料號")
			r.Image("photo", "照片")
			r.Repeater("lines", "行", func(l *form.Form) { l.Image("pic", "圖") })
		})
		more(items)
		f.Saved(func(context.Context, source.Record) (*bpage.Feedback, error) {
			if inTx != nil {
				*inTx = append(*inTx, e.stored(rowB))
			}
			return nil, nil
		})
	}
	for _, p := range []string{rowA, rowB, rowC} {
		if err := e.a.cfg.Storage.Put(context.Background(), p, strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func rowCtx(links ...string) string {
	var out []map[string]string
	for i := 0; i < len(links); i += 2 {
		out = append(out, map[string]string{"path": links[i], "key": links[i+1]})
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// uploadRowPNG uploads a PNG for field in the row rowContext names, on record 1.
func uploadRowPNG(t *testing.T, a *Admin, field, rowContext string) string {
	t.Helper()
	w := postUpload(a, "/admin/products/1/_brume/upload", part{name: "field", content: field},
		part{name: "rowContext", content: rowContext}, part{name: "file", filename: "p.png", content: string(pngFile(t, 0))})
	if w.Code != 200 {
		t.Fatalf("upload %s %s: %d %s", field, rowContext, w.Code, w.Body)
	}
	body := jsonBody(t, w)
	contract.Assert(t, body, "UploadTempResponse")
	return body["token"].(string)
}

func row(key string, kv ...any) map[string]any {
	m := map[string]any{"_brume": map[string]any{"key": key}}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

// TestRowUploadsFollowTheirRow is Review Focus 1 (files) and 2: rows keep their own files when
// reordered, a removed row's files (its nested rows' too) are deleted after the commit, an
// omitted or read-only repeater deletes nothing, and a file cannot move to another row.
func TestRowUploadsFollowTheirRow(t *testing.T) {
	keptC := map[string]any{"path": rowC, "url": "/storage/" + rowC}

	t.Run("reordered rows keep their files, a removed row's file goes after commit", func(t *testing.T) {
		var inTx []bool
		e := rowUploadEnv(t, false, &inTx)
		w := withTokenBody(e.a, "PUT", "/admin/products/1", saveBody(map[string]any{
			"name": "P", "items": []any{row("C", "sku", "c", "photo", keptC), row("A", "sku", "a", "photo", nil)},
		}), formHdr)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		// Written as PHP's json_encode does: slashes escaped.
		esc := func(p string) string { return strings.ReplaceAll(p, "/", `\/`) }
		want := `[{"_brume":{"key":"C"},"sku":"c","x":"kc","photo":"` + esc(rowC) + `"},` +
			`{"_brume":{"key":"A"},"sku":"a","x":"ka","lines":[{"_brume":{"key":"L"},"pic":"` + esc(rowA) + `"}],"photo":null}]`
		if got := e.src.row(1)["items"]; got != want {
			t.Errorf("stored\n%v\nwant\n%s", got, want)
		}
		if got := e.storedFiles(t); !reflect.DeepEqual(sorted(got), sorted([]string{rowA, rowC})) {
			t.Errorf("files %v", got)
		}
		if !reflect.DeepEqual(inTx, []bool{true}) {
			t.Errorf("B's file deleted before the commit: %v", inTx)
		}

		// Removing A takes its nested row's file with it.
		w = withTokenBody(e.a, "PUT", "/admin/products/1", saveBody(map[string]any{
			"name": "P", "items": []any{row("C", "sku", "c", "photo", keptC)},
		}), formHdr)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if got := e.storedFiles(t); !reflect.DeepEqual(got, []string{rowC}) {
			t.Errorf("files after removing A %v", got)
		}
	})

	t.Run("an omitted or read-only repeater keeps every file", func(t *testing.T) {
		for _, c := range []struct {
			name     string
			readOnly bool
			values   map[string]any
		}{
			{"omitted", false, map[string]any{"name": "Q"}},
			{"read-only", true, map[string]any{"name": "Q", "items": []any{row("C", "sku", "c", "photo", keptC)}}},
		} {
			e := rowUploadEnv(t, c.readOnly, nil)
			if w := withTokenBody(e.a, "PUT", "/admin/products/1", saveBody(c.values), formHdr); w.Code != 200 {
				t.Fatalf("%s: %d %s", c.name, w.Code, w.Body)
			}
			if e.src.row(1)["items"] != rowsK || e.src.row(1)["name"] != "Q" || len(e.storedFiles(t)) != 3 {
				t.Errorf("%s: row %v files %v", c.name, e.src.row(1), e.storedFiles(t))
			}
		}
	})

	t.Run("a token or a kept file of another row is refused", func(t *testing.T) {
		e := rowUploadEnv(t, false, nil)
		tokC := uploadRowPNG(t, e.a, "items.2.photo", rowCtx("items", "C"))
		for _, c := range []struct {
			name  string
			items []any
		}{
			{"token of C in A", []any{row("C", "photo", keptC), row("A", "photo", map[string]any{"token": tokC})}},
			{"C's file in A", []any{row("C", "photo", keptC), row("A", "photo", keptC)}},
		} {
			e.src.log = nil
			w := withTokenBody(e.a, "PUT", "/admin/products/1", saveBody(map[string]any{"name": "P", "items": c.items}), formHdr)
			if errs := errorsOf(t, w); w.Code != 422 || !reflect.DeepEqual(errs, map[string]any{"items.1.photo": []any{foreignText}}) {
				t.Errorf("%s: %d %v", c.name, w.Code, errs)
			}
			if logHas(e.src.log, "update") || e.src.row(1)["items"] != rowsK || len(e.storedFiles(t)) != 3 {
				t.Errorf("%s: written: log %v files %v", c.name, e.src.log, e.storedFiles(t))
			}
		}

		// The token saves in its own row: C's new file replaces the old one after commit.
		w := withTokenBody(e.a, "PUT", "/admin/products/1", saveBody(map[string]any{
			"name": "P", "items": []any{row("C", "photo", map[string]any{"token": tokC})},
		}), formHdr)
		if w.Code != 200 {
			t.Fatalf("own row: %d %s", w.Code, w.Body)
		}
		var rows []map[string]any
		if err := json.Unmarshal([]byte(e.src.row(1)["items"].(string)), &rows); err != nil || len(rows) != 1 {
			t.Fatalf("items %v", e.src.row(1)["items"])
		}
		photo, _ := rows[0]["photo"].(string)
		if !strings.HasPrefix(photo, "brume/brume.products/") || photo == rowC || rows[0]["x"] != "kc" {
			t.Errorf("row %v", rows[0])
		}
		if got := e.storedFiles(t); !reflect.DeepEqual(got, []string{photo}) {
			t.Errorf("files %v", got)
		}
	})

	t.Run("a new row's key is accepted", func(t *testing.T) {
		e := rowUploadEnv(t, false, nil)
		tok := uploadRowPNG(t, e.a, "items.3.photo", rowCtx("items", "NEW"))
		items := []any{row("A"), row("B", "photo", map[string]any{"path": rowB}), row("C", "photo", keptC),
			row("NEW", "sku", "n", "photo", map[string]any{"token": tok})}
		if w := withTokenBody(e.a, "PUT", "/admin/products/1", saveBody(map[string]any{"name": "P", "items": items}), formHdr); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		var rows []map[string]any
		_ = json.Unmarshal([]byte(e.src.row(1)["items"].(string)), &rows)
		if len(rows) != 4 || rows[3]["sku"] != "n" || !e.stored(rows[3]["photo"].(string)) || len(e.storedFiles(t)) != 4 {
			t.Errorf("rows %v files %v", rows, e.storedFiles(t))
		}
	})

	t.Run("upload endpoint row context", func(t *testing.T) {
		e := rowUploadEnv(t, false, nil)
		long := strings.Repeat("k", 513)
		png := part{name: "file", filename: "p.png", content: string(pngFile(t, 0))}
		for _, c := range []struct {
			name, field, ctx string
			errs             map[string]any
		}{
			{"chain too long", "items.0.photo", rowCtx("items", "C", "items", "D"), map[string]any{"rowContext": []any{"Invalid options context."}}},
			{"chain too short", "items.0.lines.0.pic", rowCtx("items", "A"), map[string]any{"rowContext": []any{"Invalid options context."}}},
			{"no chain", "items.0.photo", "", map[string]any{"rowContext": []any{"Invalid options context."}}},
			{"an id", "items.0.photo", `[{"path":"items","key":"C","id":"1"}]`, map[string]any{"rowContext": []any{"Invalid options context."}}},
			{"513-byte key", "items.0.photo", rowCtx("items", long), map[string]any{"rowContext": []any{"Invalid options context."}}},
			{"empty key", "items.0.photo", rowCtx("items", ""), map[string]any{"rowContext": []any{"Invalid options context."}}},
			{"wrong path", "items.0.photo", rowCtx("item", "C"), map[string]any{"rowContext": []any{"Invalid options context."}}},
			{"another key", "items.0.photo", `[{"path":"items","key":"C","x":1}]`, map[string]any{"rowContext": []any{"Invalid options context."}}},
			{"leading zero", "items.01.photo", rowCtx("items", "C"), map[string]any{"field": []any{"Invalid upload field."}}},
			{"template", "items.*.photo", rowCtx("items", "C"), map[string]any{"field": []any{"Invalid upload field."}}},
			{"a chain at the root", "name", rowCtx("items", "C"), map[string]any{"field": []any{"Invalid upload field."}}},
		} {
			parts := []part{{name: "field", content: c.field}, png}
			if c.ctx != "" {
				parts = append(parts, part{name: "rowContext", content: c.ctx})
			}
			w := postUpload(e.a, "/admin/products/1/_brume/upload", parts...)
			if errs := errorsOf(t, w); w.Code != 422 || !reflect.DeepEqual(errs, c.errs) {
				t.Errorf("%s: %d %v", c.name, w.Code, errs)
			}
		}
		// A nested row: a link per repeater, the inner one the nested template.
		uploadRowPNG(t, e.a, "items.0.lines.0.pic", rowCtx("items", "A", "items.*.lines", "L"))

		// A read-only repeater's rows take no file.
		e = rowUploadEnv(t, true, nil)
		w := postUpload(e.a, "/admin/products/1/_brume/upload", part{name: "field", content: "items.2.photo"},
			part{name: "rowContext", content: rowCtx("items", "C")}, png)
		if errs := errorsOf(t, w); w.Code != 422 || !reflect.DeepEqual(errs, map[string]any{"field": []any{"Invalid upload field."}}) {
			t.Errorf("read-only: %d %v", w.Code, errs)
		}
	})

	t.Run("deleting the record deletes every row file", func(t *testing.T) {
		e := rowUploadEnv(t, false, nil)
		w := withTokenBody(e.a, "POST", "/admin/products/_brume/actions/delete", `{"target":"row","ids":[1]}`, formHdr)
		if w.Code != 200 || e.src.row(1) != nil {
			t.Fatalf("delete: %d %s", w.Code, w.Body)
		}
		if got := e.storedFiles(t); len(got) != 0 {
			t.Errorf("files left %v", got)
		}
	})
}

func sorted(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return s
}

// TestRowUploadTokenCompat: a token without a row chain, as every token before rows had
// uploads, still saves a root field, and is refused in a row.
func TestRowUploadTokenCompat(t *testing.T) {
	b, _ := json.Marshal(upload.Claims{User: "1"})
	if strings.Contains(string(b), `"c"`) {
		t.Fatalf("a root token's claims carry a chain: %s", b)
	}
	e := newUploadEnv(t, admin, productAbilities)
	e.res.fields = func(f *form.Form) {
		f.Text("name", "名稱")
		f.Image("cover", "封面")
		f.Repeater("items", "明細", func(r *form.Form) { r.Image("photo", "照片") })
	}
	seal := func(field string) string {
		name, size := writeTemp(t, e)
		tok, err := e.a.uploads.Tokens.Seal(upload.Claims{User: "1", Form: "brume.products", Field: field, Temp: name,
			Mime: "image/png", Size: size, Name: "p.png", Expires: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	w := withTokenBody(e.a, "POST", "/admin/products", saveBody(map[string]any{"name": "A", "cover": map[string]any{"token": seal("cover")}}), formHdr)
	if w.Code != 200 || !e.stored(e.src.row(1)["cover"].(string)) {
		t.Fatalf("root: %d %s", w.Code, w.Body)
	}
	w = withTokenBody(e.a, "POST", "/admin/products", saveBody(map[string]any{"name": "B",
		"items": []any{row("K", "photo", map[string]any{"token": seal("items.*.photo")})}}), formHdr)
	if errs := errorsOf(t, w); w.Code != 422 || !reflect.DeepEqual(errs, map[string]any{"items.0.photo": []any{foreignText}}) {
		t.Errorf("chainless token in a row: %d %v", w.Code, errs)
	}
}

// writeTemp puts a PNG in the upload temp dir as an upload request would, returning its name and size.
func writeTemp(t *testing.T, e uploadEnv) (string, int64) {
	t.Helper()
	png := pngFile(t, 0)
	part, size, err := e.a.uploads.Temp.Receive(strings.NewReader(string(png)))
	if err != nil {
		t.Fatal(err)
	}
	name, err := e.a.uploads.Temp.Commit(part, "png")
	if err != nil {
		t.Fatal(err)
	}
	return name, size
}

// rowRemoteOrders is the 訂單 Resource with rows whose remote customer select depends on the
// row's own region (ro makes the region read-only).
func rowRemoteOrders(src *memSource, ro bool) *ordersResource {
	return &ordersResource{src: src, hooks: func(f *form.Form) {
		f.Repeater("items", "明細", func(r *form.Form) {
			region := r.Select("region", "地區").Options(form.Option{Value: "n", Label: "北"}, form.Option{Value: "s", Label: "南"})
			if ro {
				region.ReadOnly()
			}
			r.Select("c", "客戶").RemoteWith(customerChoices(), map[string]form.Path{"region": form.Row("region")})
		})
	}}
}

// TestRowRemoteOptions: a remote select inside a row reads its row's values through its row
// context; a context that does not name its row is refused.
func TestRowRemoteOptions(t *testing.T) {
	const stored = `[{"_brume":{"key":"A"},"region":"n","c":"1"},{"_brume":{"key":"B"},"region":"s","c":"2"}]`
	jsonHdr := map[string]string{"Accept": "application/json"}
	options := func(a *Admin, params url.Values) (int, map[string]any) {
		w := do(a, "GET", "/admin/orders/1/_brume/form-options?"+params.Encode(), jsonHdr)
		return w.Code, jsonBody(t, w)
	}
	values := func(body map[string]any) []string {
		var out []string
		data, _ := body["data"].([]any)
		for _, d := range data {
			out = append(out, d.(map[string]any)["value"].(string))
		}
		return out
	}
	q := func(kv ...string) url.Values {
		v := url.Values{"field": {"items.*.c"}}
		for i := 0; i < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return v
	}

	src := newMemSource(source.Record{"customer": "Ann", "items": stored})
	a := resourceAdmin(t, admin, everything, rowRemoteOrders(src, false))

	// The edit page names the template and a row dependency.
	page := jsonBody(t, do(a, "GET", "/admin/orders/1/edit", formHdr))
	b, _ := json.Marshal(page)
	if !strings.Contains(string(b), `"remote":{"dependsOn":{"region":{"path":"region","scope":"row"}},"url":"/admin/orders/1/_brume/form-options?field=items.%2A.c"}`) {
		t.Errorf("edit page remote: %s", b)
	}

	for _, c := range []struct {
		name   string
		params url.Values
		want   []string
	}{
		{"the row's region", q("rowContext", rowCtx("items", "A"), "depends", `{"region":"n"}`), []string{"1", "3"}},
		{"another row", q("rowContext", rowCtx("items", "B"), "depends", `{"region":"s"}`), []string{"2"}},
		{"a new row", q("rowContext", rowCtx("items", "NEW"), "depends", `{"region":"s"}`), []string{"2"}},
		{"the same row given", q("rowContext", rowCtx("items", "A"), "depends", `{"region":"n"}`,
			"dependencyContexts", `{"region":`+rowCtx("items", "A")+`}`), []string{"1", "3"}},
	} {
		code, body := options(a, c.params)
		if code != 200 || !reflect.DeepEqual(values(body), c.want) {
			t.Errorf("%s: %d %v", c.name, code, body)
			continue
		}
		contract.Assert(t, body, "OptionsResponse")
	}

	for _, c := range []struct {
		name   string
		params url.Values
		errs   map[string]any
	}{
		{"no row", q(), map[string]any{"rowContext": []any{"Invalid options context."}}},
		{"an id", q("rowContext", `[{"path":"items","key":"A","id":"1"}]`), map[string]any{"rowContext": []any{"Invalid options context."}}},
		{"too long", q("rowContext", rowCtx("items", "A", "items", "B")), map[string]any{"rowContext": []any{"Invalid options context."}}},
		{"513-byte key", q("rowContext", rowCtx("items", strings.Repeat("k", 513))), map[string]any{"rowContext": []any{"Invalid options context."}}},
		{"not a list", q("rowContext", `{"path":"items","key":"A"}`), map[string]any{"rowContext": []any{"Invalid options context."}}},
		{"another row's region", q("rowContext", rowCtx("items", "A"), "dependencyContexts", `{"region":`+rowCtx("items", "B")+`}`),
			map[string]any{"dependencyContexts.region": []any{"Invalid options context."}}},
		{"a bad region", q("rowContext", rowCtx("items", "A"), "depends", `{"region":"x"}`),
			map[string]any{"depends.region": []any{"value 選擇的值無效。"}}},
	} {
		code, body := options(a, c.params)
		contract.Assert(t, body, "ErrorResponse")
		if code != 422 || !reflect.DeepEqual(body["errors"], c.errs) {
			t.Errorf("%s: %d %v", c.name, code, body)
		}
	}

	// A read-only region is read from the row's storage, not the request.
	a = resourceAdmin(t, admin, everything, rowRemoteOrders(src, true))
	if code, body := options(a, q("rowContext", rowCtx("items", "A"), "depends", `{"region":"s"}`)); code != 200 || !reflect.DeepEqual(values(body), []string{"1", "3"}) {
		t.Errorf("read-only region: %d %v", code, body)
	}
}

// TestRowRemoteEligibility: a remote select inside a row is checked against its source on save,
// with its row's dependencies, its error at the concrete path.
func TestRowRemoteEligibility(t *testing.T) {
	const stored = `[{"_brume":{"key":"A"},"region":"n","c":"1"}]`
	src := newMemSource(source.Record{"customer": "Ann", "items": stored})
	a := resourceAdmin(t, admin, everything, rowRemoteOrders(src, false))
	for _, c := range []struct {
		name  string
		items []any
		errs  map[string]any
	}{
		{"forged id", []any{row("A", "region", "n", "c", "999")}, map[string]any{"items.0.c": []any{"Selection is not currently eligible."}}},
		{"another region's id", []any{row("A", "region", "n", "c", "1"), row("B", "region", "s", "c", "1")},
			map[string]any{"items.1.c": []any{"Selection is not currently eligible."}}},
		{"not a key", []any{row("A", "region", "n", "c", "01")}, map[string]any{"items.0.c": []any{"Invalid relation graph."}}},
	} {
		src.log = nil
		w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "Bob", "items": c.items}), formHdr)
		body := jsonBody(t, w)
		if w.Code != 422 || !reflect.DeepEqual(body["errors"], c.errs) {
			t.Errorf("%s: %d %v", c.name, w.Code, body)
			continue
		}
		contract.Assert(t, body, "ErrorResponse")
		if logHas(src.log, "update") || src.row(1)["items"] != stored || src.row(1)["customer"] != "Ann" {
			t.Errorf("%s: written: log %v row %v", c.name, src.log, src.row(1))
		}
	}
	w := withTokenBody(a, "PUT", "/admin/orders/1", saveBody(map[string]any{"customer": "Ann",
		"items": []any{row("A", "region", "n", "c", "3"), row("B", "region", "s", "c", "2")}}), formHdr)
	if w.Code != 200 {
		t.Fatalf("eligible: %d %s", w.Code, w.Body)
	}
	want := `[{"_brume":{"key":"A"},"region":"n","c":"3"},{"_brume":{"key":"B"},"region":"s","c":"2"}]`
	if got := src.row(1)["items"]; got != want {
		t.Errorf("stored %v", got)
	}
}

// TestRowEditorImages: an editor's images inside a row go through the same row checks, then
// are stored at once.
func TestRowEditorImages(t *testing.T) {
	e := newEditorEnv(t, func(f *form.Form) {
		f.Text("name", "名稱")
		f.Repeater("faqs", "常見問題", func(r *form.Form) { r.RichText("answer", "答案") })
	}, nil)
	png := part{name: "file", filename: "photo.png", content: string(pngFile(t, 0))}
	w := postUpload(e.a, "/admin/products/1/_brume/upload", part{name: "field", content: "faqs.0.answer"},
		part{name: "rowContext", content: rowCtx("faqs", "NEW")}, png)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	body := jsonBody(t, w)
	contract.Assert(t, body, "RichTextImageResponse")
	if url, _ := body["url"].(string); !strings.HasPrefix(url, "/uploads/brume/brume.products/editor/") || !e.stored(strings.TrimPrefix(url, "/uploads/")) {
		t.Errorf("url %v", body["url"])
	}
	w = postUpload(e.a, "/admin/products/1/_brume/upload", part{name: "field", content: "faqs.0.answer"}, png)
	if errs := errorsOf(t, w); w.Code != 422 || !reflect.DeepEqual(errs, map[string]any{"rowContext": []any{"Invalid options context."}}) {
		t.Errorf("no row: %d %v", w.Code, errs)
	}
}

// TestRowUploadsMore covers the row file cases the final review listed: an inactive repeater, a
// nested row removed from a kept row, a legacy row's token and a nested row's token.
func TestRowUploadsMore(t *testing.T) {
	keptB := map[string]any{"path": rowB}
	keptC := map[string]any{"path": rowC}
	put := func(t *testing.T, e uploadEnv, items []any) {
		t.Helper()
		if w := withTokenBody(e.a, "PUT", "/admin/products/1", saveBody(map[string]any{"name": "P", "items": items}), formHdr); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	storedRows := func(t *testing.T, e uploadEnv) []map[string]any {
		t.Helper()
		var rows []map[string]any
		if err := json.Unmarshal([]byte(e.src.row(1)["items"].(string)), &rows); err != nil {
			t.Fatalf("items %v", e.src.row(1)["items"])
		}
		return rows
	}

	t.Run("an inactive repeater keeps its rows and files", func(t *testing.T) {
		e := rowUploadEnvWith(t, rowsK, nil, func(items *form.Field) {
			items.ShowWhen(form.Eq(form.Root("name"), "show"))
		})
		put(t, e, []any{row("C", "sku", "c", "photo", keptC)})
		if e.src.row(1)["items"] != rowsK || len(e.storedFiles(t)) != 3 {
			t.Errorf("row %v files %v", e.src.row(1), e.storedFiles(t))
		}
	})

	t.Run("a nested row removed from a kept row deletes only its file", func(t *testing.T) {
		e := rowUploadEnv(t, false, nil)
		put(t, e, []any{row("A", "sku", "a", "lines", []any{}), row("B", "sku", "b", "photo", keptB), row("C", "sku", "c", "photo", keptC)})
		if got := e.storedFiles(t); !reflect.DeepEqual(sorted(got), sorted([]string{rowB, rowC})) {
			t.Errorf("files %v", got)
		}
		if rows := storedRows(t, e); len(rows) != 3 || !reflect.DeepEqual(rows[0]["lines"], []any{}) || rows[0]["x"] != "ka" {
			t.Errorf("rows %v", rows)
		}
	})

	t.Run("a legacy row takes a token issued for its key", func(t *testing.T) {
		e := rowUploadEnvWith(t, `[{"sku":"old","x":"kx"}]`, nil, func(*form.Field) {})
		w := withToken(e.a, "GET", "/admin/products/1/edit", formHdr)
		if w.Code != 200 {
			t.Fatalf("edit: %d %s", w.Code, w.Body)
		}
		var body struct {
			Page struct {
				Values struct {
					Items []map[string]any `json:"items"`
				} `json:"values"`
			} `json:"page"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Page.Values.Items) != 1 {
			t.Fatalf("values %s", w.Body)
		}
		key := body.Page.Values.Items[0]["_brume"].(map[string]any)["key"].(string)
		if !strings.HasPrefix(key, "legacy:") {
			t.Fatalf("key %q", key)
		}
		tok := uploadRowPNG(t, e.a, "items.0.photo", rowCtx("items", key))
		put(t, e, []any{row(key, "sku", "old", "photo", map[string]any{"token": tok})})
		rows := storedRows(t, e)
		photo, _ := rows[0]["photo"].(string)
		if len(rows) != 1 || rows[0]["_brume"].(map[string]any)["key"] != key || rows[0]["x"] != "kx" || !e.stored(photo) {
			t.Errorf("rows %v", rows)
		}
	})

	t.Run("a nested row's token is saved in that row", func(t *testing.T) {
		e := rowUploadEnv(t, false, nil)
		tok := uploadRowPNG(t, e.a, "items.0.lines.0.pic", rowCtx("items", "A", "items.*.lines", "L"))
		put(t, e, []any{
			row("A", "sku", "a", "lines", []any{row("L", "pic", map[string]any{"token": tok})}),
			row("B", "sku", "b", "photo", keptB), row("C", "sku", "c", "photo", keptC),
		})
		rows := storedRows(t, e)
		lines, _ := rows[0]["lines"].([]any)
		if len(lines) != 1 {
			t.Fatalf("rows %v", rows)
		}
		line := lines[0].(map[string]any)
		pic, _ := line["pic"].(string)
		if line["_brume"].(map[string]any)["key"] != "L" || pic == rowA || !e.stored(pic) {
			t.Errorf("line %v", line)
		}
		if got := e.storedFiles(t); !reflect.DeepEqual(sorted(got), sorted([]string{pic, rowB, rowC})) {
			t.Errorf("files %v", got)
		}
	})
}
