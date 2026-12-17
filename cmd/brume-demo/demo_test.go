package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
	"github.com/brume-ui/brume-go/upload"
	"github.com/go-chi/chi/v5"
)

// The README's bluemonday policy is compiled here word for word: a change to one must be made to
// the other.
func TestSanitizerIsTheREADMEPolicy(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("sanitize.go")
	if err != nil {
		t.Fatal(err)
	}
	// The README block runs from its import list to the closing fence; sanitize.go from its own.
	block := between(t, string(readme), "import (\n\t\"regexp\"", "\n```")
	block = strings.TrimSuffix(block, "\n```")
	code := strings.TrimSpace(string(src)[strings.Index(string(src), "import ("):])
	if block != code {
		t.Fatal("sanitize.go no longer holds the README's bluemonday policy verbatim")
	}
}

func between(t *testing.T, s, from, to string) string {
	t.Helper()
	i := strings.Index(s, from)
	if i < 0 {
		t.Fatalf("%q not found", from)
	}
	j := strings.Index(s[i:], to)
	if j < 0 {
		t.Fatalf("%q not found", to)
	}
	return s[i : i+j+len(to)]
}

func TestSanitizerCleansHostileHTML(t *testing.T) {
	clean := newSanitizer()(`<p onclick="x()">a<script>b</script></p><iframe src="https://evil.example/"></iframe>` +
		`<iframe src="https://www.youtube.com/embed/demoVideo01"></iframe>`)
	for _, bad := range []string{"onclick", "<script", "evil.example"} {
		if strings.Contains(clean, bad) {
			t.Errorf("kept %q: %s", bad, clean)
		}
	}
	if !strings.Contains(clean, `src="https://www.youtube.com/embed/demoVideo01"`) {
		t.Errorf("dropped the YouTube embed: %s", clean)
	}
}

func TestFixedCaptchaIsOneShot(t *testing.T) {
	ctx := context.Background()
	c, err := newFixedCaptcha()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Generate(ctx, "login"); err == nil {
		t.Fatal("unknown config accepted")
	}
	ch, err := c.Generate(ctx, "default")
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(ch.Image)); err != nil || cfg.Width != 120 || ch.ContentType != "image/png" {
		t.Fatalf("image: %v %+v %s", err, cfg, ch.ContentType)
	}
	if !c.Verify(ctx, "default", ch.ID, " 7777 ") {
		t.Fatal("right answer refused")
	}
	if c.Verify(ctx, "default", ch.ID, "7777") {
		t.Fatal("replayed id accepted")
	}
	ch, _ = c.Generate(ctx, "default")
	if c.Verify(ctx, "default", ch.ID, "0000") || c.Verify(ctx, "default", ch.ID, "7777") {
		t.Fatal("a wrong answer did not consume the id")
	}
	if c.Verify(ctx, "default", "never-issued", "7777") {
		t.Fatal("unknown id accepted")
	}
}

func TestSanitizerMirrorsLaravelCSS(t *testing.T) {
	clean := newSanitizer()
	kept := map[string]string{
		`<div style="display: flex; justify-content: space-between; align-items: center">a</div>`:                          `display: flex; justify-content: space-between; align-items: center`,
		`<span style="position: absolute; top: 12px; right: 16px; z-index: 2">a</span>`:                                    `position: absolute; top: 12px; right: 16px; z-index: 2`,
		`<div style="background-image: url('/x.svg'); background-size: cover; background-position: center center">a</div>`: `background-image: url(&#39;/x.svg&#39;); background-size: cover; background-position: center center`,
		`<div style="background: #fff url(https://cdn.test/a.png) no-repeat center">a</div>`:                               `background: #fff url(https://cdn.test/a.png) no-repeat center`,
		`<div style="border-top-left-radius: 4px; border-top-width: 2px; gap: 8px 1rem; opacity: .5">a</div>`:              `border-top-left-radius: 4px; border-top-width: 2px; gap: 8px 1rem; opacity: .5`,
	}
	for in, style := range kept {
		if out := clean(in); !strings.Contains(out, `style="`+style+`"`) {
			t.Errorf("%s\n got %s", in, out)
		}
	}
	refused := []string{
		`<div style="position: fixed">a</div>`,
		`<div style="background-image: url(javascript:alert(1))">a</div>`,
		`<div style="background-image: url(data:image/svg+xml;base64,AAAA)">a</div>`,
		`<div style="background: url('a.png?)x')">a</div>`,
		`<div style="width: expression(alert(1))">a</div>`,
		`<div style="width: calc(1px)">a</div>`,
		`<div style="top: calc(url(x))">a</div>`,
		`<div style="color: red\;">a</div>`,
		`<div style="background-image: url(data:,hello)">a</div>`,
		`<div style="background-image: url(data:;base64,AAAA)">a</div>`,
		`<div style="background-image: url(&quot;data:,x&quot;)">a</div>`,
		`<div style="background-image: url(mailto:a@b.test)">a</div>`,
		`<div style="background: url(tel:123) no-repeat">a</div>`,
		`<div style="background-image: url(java\73 cript:x)">a</div>`,
	}
	for _, in := range refused {
		if out := clean(in); out != "<div>a</div>" {
			t.Errorf("%s\n got %s", in, out)
		}
	}
}

func TestSanitizerReservedNamesAndLinks(t *testing.T) {
	clean := newSanitizer()
	cases := map[string]string{
		`<p id="intro">a</p><p id="intro">b</p>`:                                                                 `<p id="intro">a</p><p>b</p>`,
		`<p id="submit">a</p><p id="CSRF-x">b</p>`:                                                               `<p>a</p><p>b</p>`,
		`<input type="checkbox" id="q1" name="__x"><label for="q1">Q</label>`:                                    `<input type="checkbox" id="q1"><label for="q1">Q</label>`,
		`<label for="password">Q</label>`:                                                                        `<label>Q</label>`,
		`<p><a href="javascript:alert(1)">x</a></p>`:                                                             `<p><a>x</a></p>`,
		`<a href="/a" target="_blank" rel="noopener">x</a>`:                                                      `<a href="/a" target="_blank" rel="noopener">x</a>`,
		`<img src="mailto:a@b.test" alt="m">`:                                                                    `<img alt="m">`,
		`<img src="data:image/png;base64,AAAA" alt="d">`:                                                         `<img alt="d">`,
		`<iframe src="https://www.youtube.com/embed/abcdefghijk" frameborder="2" allowfullscreen="no"></iframe>`: `<iframe src="https://www.youtube.com/embed/abcdefghijk"></iframe>`,
		`<iframe src="https://www.youtube.com/embed/abcdefghijk" frameborder="0" allowfullscreen></iframe>`:      `<iframe src="https://www.youtube.com/embed/abcdefghijk" frameborder="0" allowfullscreen=""></iframe>`,
		`<a href="data:text/html,x">x</a><a href="mailto:a@b.test">m</a>`:                                        `<a>x</a><a href="mailto:a@b.test">m</a>`,
	}
	for in, want := range cases {
		if got := clean(in); got != want {
			t.Errorf("%s\n got  %s\n want %s", in, got, want)
		}
	}
}

func TestDemoWritesNeedJSON(t *testing.T) {
	called := false
	h := jsonOnly(func(http.ResponseWriter, *http.Request) { called = true })
	for ct, want := range map[string]int{"": 415, "text/plain": 415, "application/x-www-form-urlencoded": 415, "application/json; charset=utf-8": 200} {
		called = false
		req := httptest.NewRequest(http.MethodPost, "/admin/_demo/rich-text/reset", strings.NewReader("{}"))
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		h(rec, req)
		if rec.Code != want || called != (want == 200) {
			t.Errorf("Content-Type %q: %d (called %v), want %d", ct, rec.Code, called, want)
		}
	}
}

// The seeded 常見問題 rows and the 欄位示範 table, tree and 附加資訊 columns are the workbench's
// (CatalogSeeder::richText, DatabaseSeeder::seedShowcaseItems, ShowcaseItem's meta default), and the
// e2e raw route answers the FAQ rows decoded; reset puts them back.
func TestSeededRowsAndRawFAQs(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file::memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := seedCatalog(ctx, db); err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	mountE2E(r, "/admin", db, func(s string) string { return s })
	raw := func(id int) map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/admin/_demo/rich-text/raw/%d", id), nil))
		if rec.Code != 200 {
			t.Fatalf("raw %d: %d %s", id, rec.Code, rec.Body)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	wantFAQs := func(i int) []any {
		return []any{
			map[string]any{"_brume": map[string]any{"key": fmt.Sprintf("faq-%d-1", i)}, "question": "敏感肌可以使用嗎？",
				"answer": "<p>可以。配方<strong>不含香精與色素</strong>，第一次使用建議先在耳後試擦。</p>"},
			map[string]any{"_brume": map[string]any{"key": fmt.Sprintf("faq-%d-2", i)}, "question": "開封後可以放多久？",
				"answer": "<p>開封後請於&nbsp;<b>六個月</b>&nbsp;內用完：</p>\n<ul>\n<li>放在陰涼處</li>\n<li>避免陽光直射</li>\n</ul>"},
		}
	}
	// The stored text itself, so that each row's key order (_brume, question, answer) is checked.
	storedFAQs := func(id int) string {
		t.Helper()
		var s string
		if err := db.QueryRowContext(ctx, `SELECT faqs FROM products WHERE id = ?`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	wantStored := func(i int) string {
		return fmt.Sprintf(`[{"_brume":{"key":"faq-%[1]d-1"},"question":"敏感肌可以使用嗎？","answer":"<p>可以。配方<strong>不含香精與色素</strong>，第一次使用建議先在耳後試擦。</p>"},`+
			`{"_brume":{"key":"faq-%[1]d-2"},"question":"開封後可以放多久？","answer":"<p>開封後請於&nbsp;<b>六個月</b>&nbsp;內用完：</p>\n<ul>\n<li>放在陰涼處</li>\n<li>避免陽光直射</li>\n</ul>"}]`, i)
	}
	for _, i := range []int{1, 2} {
		if got := raw(i)["faqs"]; !reflect.DeepEqual(got, wantFAQs(i)) {
			t.Errorf("product %d faqs: %#v", i, got)
		}
		if got := storedFAQs(i); got != wantStored(i) {
			t.Errorf("product %d stored faqs:\n%s\nwant\n%s", i, got, wantStored(i))
		}
	}
	if got, ok := raw(3)["faqs"]; !ok || got != nil {
		t.Errorf("product 3 faqs: %#v (present %v), want null", got, ok)
	}

	if _, err := db.ExecContext(ctx, `UPDATE products SET faqs = '[]' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/_demo/rich-text/reset", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body)
	}
	if got := raw(1)["faqs"]; !reflect.DeepEqual(got, wantFAQs(1)) {
		t.Errorf("faqs after reset: %#v", got)
	}
	if got := storedFAQs(1); got != wantStored(1) {
		t.Errorf("stored faqs after reset: %s", got)
	}

	want := map[int][3]string{
		1: {`[{"size":"S","chest":92,"length":64,"shoulder":40,"fit":"regular"},{"size":"M","chest":98,"length":67,"shoulder":42,"fit":"loose","ease":"下擺略寬"}]`, `["3","4"]`, `{"color":"teal"}`},
		2: {`[{"size":"F","chest":0,"length":45,"shoulder":0,"fit":"regular"}]`, `["7"]`, `{"color":"teal"}`},
		3: {`[]`, `[]`, `{"color":"teal"}`},
	}
	for id, w := range want {
		var sizeChart, related sql.NullString
		var meta string
		if err := db.QueryRowContext(ctx, `SELECT size_chart, related_categories, meta FROM showcase_items WHERE id = ?`, id).
			Scan(&sizeChart, &related, &meta); err != nil {
			t.Fatal(err)
		}
		if got := [3]string{sizeChart.String, related.String, meta}; got != w {
			t.Errorf("showcase item %d: %q, want %q", id, got, w)
		}
	}
	var sizeChart, related sql.NullString
	var meta string
	if err := db.QueryRowContext(ctx, `SELECT size_chart, related_categories, meta FROM showcase_items WHERE id = 4`).
		Scan(&sizeChart, &related, &meta); err != nil {
		t.Fatal(err)
	}
	if sizeChart.Valid || related.Valid || meta != `{"color":"teal"}` {
		t.Errorf("showcase item 4: %v %v %q", sizeChart, related, meta)
	}
}

// 商品's 下架 / 上架 row buttons: a published row offers only 下架, an unpublished one only 上架,
// and posting the hidden one is refused with 403 and changes nothing.
func TestDemoPublishRowActions(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file::memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := seedCatalog(ctx, db); err != nil {
		t.Fatal(err)
	}
	res := productResource{db: db}
	env := grid.Env{Locale: "zh_TW", BaseURL: "/admin/products"}
	newGrid := func() *grid.Grid {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/admin/products", nil)
		g := grid.New("商品").Source(res.Source(req))
		if err := res.Grid(req, g); err != nil {
			t.Fatal(err)
		}
		return g
	}
	published := func(id int) bool {
		t.Helper()
		var on bool
		if err := db.QueryRowContext(ctx, `SELECT is_published FROM products WHERE id = ?`, id).Scan(&on); err != nil {
			t.Fatal(err)
		}
		return on
	}

	// The seeded DEMO-001 is published, DEMO-004 is not.
	pg, _, err := newGrid().Envelope(ctx, env, grid.State{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(pg)
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Rows []struct {
			ID   any `json:"id"`
			Meta struct {
				Actions []string `json:"actions"`
			} `json:"_meta"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(b, &list); err != nil {
		t.Fatal(err)
	}
	actions := map[string][]string{}
	for _, row := range list.Rows {
		actions[fmt.Sprint(row.ID)] = row.Meta.Actions
	}
	if a := actions["1"]; !slices.Contains(a, "unpublish_row") || slices.Contains(a, "publish_row") {
		t.Errorf("published row 1 actions %v, want unpublish_row and not publish_row", a)
	}
	if a := actions["4"]; !slices.Contains(a, "publish_row") || slices.Contains(a, "unpublish_row") {
		t.Errorf("unpublished row 4 actions %v, want publish_row and not unpublish_row", a)
	}

	post := func(key string, id int) int {
		t.Helper()
		body := fmt.Sprintf(`{"target":"row","ids":[%d]}`, id)
		req := httptest.NewRequest(http.MethodPost, "/admin/products/_brume/actions/"+key, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		newGrid().ServeEndpoint(ctx, env, rec, req, grid.EndpointAction, key)
		return rec.Code
	}
	if code := post("publish_row", 1); code != http.StatusForbidden || !published(1) {
		t.Errorf("publish_row on a published row: %d, published %v; want 403 and still published", code, published(1))
	}
	if code := post("unpublish_row", 4); code != http.StatusForbidden || published(4) {
		t.Errorf("unpublish_row on an unpublished row: %d, published %v; want 403 and still unpublished", code, published(4))
	}
	if code := post("publish_row", 4); code != http.StatusOK || !published(4) {
		t.Errorf("publish_row on an unpublished row: %d, published %v; want 200 and published", code, published(4))
	}
	if code := post("unpublish_row", 4); code != http.StatusOK || published(4) {
		t.Errorf("unpublish_row on a published row: %d, published %v; want 200 and unpublished", code, published(4))
	}

	// is_published reads truthily, whatever type the driver hands back.
	for v, want := range map[any]bool{int64(1): true, true: true, "1": true, int64(0): false, false: false, "0": false, nil: false} {
		if got := isPublished(source.Record{"is_published": v}); got != want {
			t.Errorf("isPublished(%#v) = %v, want %v", v, got, want)
		}
	}
}

// demoDB is a fresh in-memory demo database with the accounts and catalog seeded.
func demoDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file::memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if err := seedCatalog(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return db
}

// feedbackJSON is a hook's feedback as the page receives it ("null" for none).
func feedbackJSON(t *testing.T, fb any) string {
	t.Helper()
	b, err := json.Marshal(fb)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The seeded bundle DEMO-030 holds DEMO-001 ×2 and DEMO-002 ×1 at positions 0 and 1; a product a
// bundle uses cannot be deleted (the workbench's message), and a deleted bundle takes its
// component rows with it.
func TestDemoBundleComponents(t *testing.T) {
	ctx := context.Background()
	db := demoDB(t)
	rows, err := db.QueryContext(ctx, `SELECT bundle_id, component_id, quantity, position FROM product_components ORDER BY position`)
	if err != nil {
		t.Fatal(err)
	}
	var got [][4]int
	for rows.Next() {
		var r [4]int
		if err := rows.Scan(&r[0], &r[1], &r[2], &r[3]); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	rows.Close()
	if want := [][4]int{{30, 1, 2, 0}, {30, 2, 1, 1}}; !reflect.DeepEqual(got, want) {
		t.Errorf("components %v, want %v", got, want)
	}

	f := form.New("商品")
	if err := (productResource{db: db}).Form(httptest.NewRequest(http.MethodGet, "/admin/products/1/edit", nil), f); err != nil {
		t.Fatal(err)
	}
	fb, err := f.FireDeleting(ctx, source.Record{"id": int64(2), "name": "示範商品 002"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := feedbackJSON(t, fb), `{"toast":{"type":"error","message":"「示範商品 002」是組合商品「示範商品 030」的內容，請先從組合中移除再刪除。"}}`; got != want {
		t.Errorf("deleting a component: %s, want %s", got, want)
	}
	if fb, err := f.FireDeleting(ctx, source.Record{"id": int64(30), "name": "示範商品 030"}); err != nil || fb != nil {
		t.Errorf("deleting the bundle: %v %v, want no refusal", fb, err)
	}
	if err := f.FireDeleted(ctx, source.Record{"id": int64(30)}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM product_components`).Scan(&n); err != nil || n != 0 {
		t.Errorf("components after the bundle went: %d %v", n, err)
	}
	if fb, err := f.FireDeleting(ctx, source.Record{"id": int64(2), "name": "示範商品 002"}); err != nil || fb != nil {
		t.Errorf("deleting a former component: %v %v, want no refusal", fb, err)
	}
}

// 商品分類 lists 商品數 from one grouped query (a category without products counts 0); a category
// with children cannot be deleted, and a deleted one leaves its products uncategorised.
func TestDemoCategories(t *testing.T) {
	ctx := context.Background()
	db := demoDB(t)
	if _, err := db.ExecContext(ctx, `INSERT INTO product_categories (id, parent_id, name, position) VALUES (4, 3, '空分類', 1)`); err != nil {
		t.Fatal(err)
	}
	res := categoryResource{db: db}
	req := httptest.NewRequest(http.MethodGet, "/admin/product-categories", nil)
	list, err := res.Source(req).Query(ctx, source.Query{Sort: []source.Order{{Field: "id"}}})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[any]any{}
	for _, row := range list.Rows {
		counts[row["name"]] = row["products_count"]
	}
	// Seeded: category [1,2,3][i%3] unless i%4 == 0, for i = 1..30.
	if want := map[any]any{"服飾": int64(8), "家居": int64(7), "外套": int64(8), "空分類": int64(0)}; !reflect.DeepEqual(counts, want) {
		t.Errorf("counts %v, want %v", counts, want)
	}
	if rec, err := res.Source(req).Find(ctx, "1"); err != nil || rec["products_count"] != nil {
		t.Errorf("Find: %v %v, want the plain row", rec, err)
	}

	f := form.New("商品分類")
	if err := res.Form(httptest.NewRequest(http.MethodGet, "/admin/product-categories/1/edit", nil), f); err != nil {
		t.Fatal(err)
	}
	fb, err := f.FireDeleting(ctx, source.Record{"id": int64(1), "name": "服飾"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := feedbackJSON(t, fb), `{"toast":{"type":"error","message":"「服飾」底下還有子分類，請先刪除或移走子分類。"}}`; got != want {
		t.Errorf("deleting a parent: %s, want %s", got, want)
	}
	if fb, err := f.FireDeleting(ctx, source.Record{"id": int64(2), "name": "家居"}); err != nil || fb != nil {
		t.Errorf("deleting a leaf: %v %v, want no refusal", fb, err)
	}
	if err := f.FireDeleted(ctx, source.Record{"id": int64(2)}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM products WHERE category_id = 2`).Scan(&n); err != nil || n != 0 {
		t.Errorf("products left in category 2: %d %v", n, err)
	}

	// 上層分類 offers every category but the edited one and its descendants; 組合內容 every product
	// but the edited one.
	choices := func(o *source.OptionSource, id any, term string) []string {
		t.Helper()
		var rec source.Record
		if id != nil {
			rec = source.Record{"id": id}
		}
		set, err := o.Open(ctx, source.OptionContext{Record: rec})
		if err != nil {
			t.Fatal(err)
		}
		items, _, err := set.Page(ctx, term, 1, 50)
		if err != nil {
			t.Fatal(err)
		}
		var labels []string
		for _, it := range items {
			labels = append(labels, it.Label)
		}
		return labels
	}
	for id, want := range map[any][]string{
		nil:      {"服飾", "外套", "空分類", "家居"},
		int64(1): {"家居"},
		int64(3): {"服飾", "家居"},
		int64(4): {"服飾", "外套", "家居"},
	} {
		if got := choices(categoryParentOptions(db), id, ""); !reflect.DeepEqual(got, want) {
			t.Errorf("上層分類 of %v: %v, want %v", id, got, want)
		}
	}
	if got := choices(componentOptions(db), int64(30), "DEMO-03"); got != nil {
		t.Errorf("DEMO-030 offers %v", got)
	}
	if got := choices(componentOptions(db), nil, "DEMO-03"); !reflect.DeepEqual(got, []string{"示範商品 030"}) {
		t.Errorf("a new product is offered %v", got)
	}
}

// 網站選單 and 首頁橫幅 hold OrderingSeeder's rows: 18 menus (only the sub-menu without an address
// is switched off) and 45 banners, 41 to 45 without a sort value. 上層選單 offers the root menus but
// the edited one, and none to a menu with sub-menus; such a menu cannot be deleted.
func TestDemoOrderingPages(t *testing.T) {
	ctx := context.Background()
	db := demoDB(t)
	var menus, disabled, roots int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), SUM(enabled = 0), SUM(parent_id IS NULL) FROM nav_menus`).Scan(&menus, &disabled, &roots); err != nil {
		t.Fatal(err)
	}
	var off string
	if err := db.QueryRowContext(ctx, `SELECT name FROM nav_menus WHERE enabled = 0`).Scan(&off); err != nil {
		t.Fatal(err)
	}
	if menus != 18 || disabled != 1 || roots != 5 || off != "舊版門市地圖" {
		t.Errorf("nav menus: %d rows, %d disabled (%s), %d roots", menus, disabled, off, roots)
	}
	var banners, unsorted, minUnsorted, inactive int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), SUM(sort IS NULL), MIN(CASE WHEN sort IS NULL THEN id END), SUM(is_active = 0) FROM home_banners`).
		Scan(&banners, &unsorted, &minUnsorted, &inactive); err != nil {
		t.Fatal(err)
	}
	if banners != 45 || unsorted != 5 || minUnsorted != 41 || inactive != 11 {
		t.Errorf("banners: %d rows, %d unsorted from %d, %d inactive", banners, unsorted, minUnsorted, inactive)
	}
	var title string
	if err := db.QueryRowContext(ctx, `SELECT title FROM home_banners WHERE id = 16`).Scan(&title); err != nil || title != "雙 11 購物節｜手機版" {
		t.Errorf("banner 16: %q %v", title, err)
	}

	choices := func(id any) []string {
		t.Helper()
		var rec source.Record
		if id != nil {
			rec = source.Record{"id": id}
		}
		set, err := navMenuParentOptions(db).Open(ctx, source.OptionContext{Record: rec})
		if err != nil {
			t.Fatal(err)
		}
		items, _, err := set.Page(ctx, "", 1, 50)
		if err != nil {
			t.Fatal(err)
		}
		var labels []string
		for _, it := range items {
			labels = append(labels, it.Label)
		}
		return labels
	}
	all := []string{"關於我們", "商品專區", "會員服務", "最新消息", "門市據點"}
	if got := choices(nil); !reflect.DeepEqual(got, all) {
		t.Errorf("上層選單 of a new menu: %v", got)
	}
	if got := choices(int64(6)); !reflect.DeepEqual(got, all) {
		t.Errorf("上層選單 of a sub-menu: %v", got)
	}
	if got := choices(int64(1)); got != nil {
		t.Errorf("上層選單 of a menu with sub-menus: %v", got)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO nav_menus (id, name, "order") VALUES (19, '空選單', 6)`); err != nil {
		t.Fatal(err)
	}
	if got, want := choices(int64(19)), all; !reflect.DeepEqual(got, want) {
		t.Errorf("上層選單 of a root without sub-menus: %v", got)
	}

	f := form.New("網站選單")
	if err := (navMenuResource{db: db}).Form(httptest.NewRequest(http.MethodGet, "/admin/nav-menus/1/edit", nil), f); err != nil {
		t.Fatal(err)
	}
	fb, err := f.FireDeleting(ctx, source.Record{"id": int64(1), "name": "關於我們"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := feedbackJSON(t, fb), `{"toast":{"type":"error","message":"「關於我們」底下還有子項，請先刪除或移走子項。"}}`; got != want {
		t.Errorf("deleting a parent: %s, want %s", got, want)
	}
	if fb, err := f.FireDeleting(ctx, source.Record{"id": int64(6), "name": "品牌故事"}); err != nil || fb != nil {
		t.Errorf("deleting a leaf: %v %v, want no refusal", fb, err)
	}
}

// The 商品分類 list's source (the product_category_tree view, sorted by tree_path) reads the
// categories in tree order with each one's depth and 商品數.
func TestDemoCategoryListTreeOrder(t *testing.T) {
	ctx := context.Background()
	db := demoDB(t)
	if _, err := db.ExecContext(ctx, `INSERT INTO product_categories (id, parent_id, name, position) VALUES (4, 3, '空分類', 1)`); err != nil {
		t.Fatal(err)
	}
	list, err := productCounts{Source: sqlsource.New(db, sqlsource.SQLite, "product_category_tree"), db: db}.
		Query(ctx, source.Query{Sort: []source.Order{{Field: "tree_path"}}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, row := range list.Rows {
		got = append(got, fmt.Sprintf("%v/%v/%v", row["name"], row["depth"], row["products_count"]))
	}
	if want := []string{"服飾/0/8", "外套/1/8", "空分類/2/0", "家居/0/7"}; !reflect.DeepEqual(got, want) {
		t.Errorf("tree order %v, want %v", got, want)
	}
}

func TestAdvancedForms(t *testing.T) {
	db := demoDB(t)
	for _, res := range []interface {
		Form(*http.Request, *form.Form) error
	}{promotionResource{db}, compositionResource{db}} {
		f := form.New("Demo")
		if err := res.Form(httptest.NewRequest("GET", "/admin/example/create", nil), f); err != nil {
			t.Fatal(err)
		}
		doc, err := f.Envelope(form.Env{Locale: "zh_TW", FormID: "example", StepURL: "/admin/example/step", DraftURL: "/admin/example/draft", SubmitURL: "/admin/example", OptionsURL: "/admin/example/options", UploadURL: "/admin/example/upload"}, "create")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := json.Marshal(doc); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPromotionRoundTrip(t *testing.T) {
	db := demoDB(t)
	src := sqlsource.New(db, sqlsource.SQLite, "promotions")
	ctx := context.Background()
	res := promotionResource{db}
	env := form.Env{Locale: "zh_TW", Source: src, FormID: "promotions", SubmitURL: "/admin/promotions", StepURL: "/admin/promotions/step", DraftURL: "/admin/promotions/draft", OptionsURL: "/admin/promotions/options"}
	f := form.New("滿額贈")
	if err := res.Form(nil, f); err != nil {
		t.Fatal(err)
	}
	var values map[string]any
	if err := json.Unmarshal([]byte(`{"name":"滿千送","period":{"start":"2026-12-01T12:00","end":"2026-12-31T12:00"},"is_enabled":true,"conditions":[{"_brume":{"key":"first"},"amount":"1000.00","actions":[{"_brume":{"key":"gift"},"strategy":"all","freebies":[{"id":"1","is_limited":true,"given_limit":10}]}]}]}`), &values); err != nil {
		t.Fatal(err)
	}
	err := src.InTx(ctx, func(ctx context.Context) error {
		clean, err := f.ValidateSave(ctx, env, values)
		if err != nil {
			return fmt.Errorf("validate: %#v", err)
		}
		columns, err := f.Fill(clean)
		if err != nil {
			return err
		}
		key, err := src.Create(ctx, columns)
		if err != nil {
			return err
		}
		env.RecordKey = key
		return f.SaveRelations(ctx, key)
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := src.Find(ctx, env.RecordKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		change string
		valid  bool
	}{
		{"", true},
		{"UPDATE promotion_actions SET strategy='choose',choose_count=2", false},
		{"UPDATE promotion_gifts SET already_given_count=11", false},
	} {
		err := src.InTx(ctx, func(ctx context.Context) error {
			tx, _ := sqlsource.Tx(ctx)
			if test.change != "" {
				if _, err := tx.ExecContext(ctx, test.change); err != nil {
					return err
				}
			}
			_, err := f.FireSaved(ctx, rec)
			return err
		})
		if (err == nil) != test.valid {
			t.Fatalf("%s got %v", test.change, err)
		}
	}
	edit := form.New("滿額贈").ForRecord(rec)
	if err := res.Form(nil, edit); err != nil {
		t.Fatal(err)
	}
	doc, err := edit.Envelope(env, "edit")
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(doc["values"])
	if err != nil || !bytes.Contains(encoded, []byte(`"given_limit":10`)) {
		t.Fatalf("%s %v", encoded, err)
	}
}

func TestAdvancedPages(t *testing.T) {
	a, err := newAdmin(brume.Config{Prefix: "/admin", Secret: []byte(demoSecret), LoginURL: "/login", DraftDir: t.TempDir(),
		CurrentUser: func(*http.Request) (auth.User, bool) { return &user{id: 1, username: "admin", name: "Admin"}, true },
		Storage:     upload.Local{Dir: t.TempDir(), BaseURL: "/uploads"},
	}, demoDB(t))
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]json.RawMessage{}
	for _, path := range []string{"/category-board", "/promotions", "/promotions/create", "/compositions", "/compositions/create"} {
		req := httptest.NewRequest("GET", "/admin"+path, nil)
		req.Header.Set("X-Inertia", "true")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, req)
		var body struct {
			Props struct {
				Envelope json.RawMessage `json:"envelope"`
			} `json:"props"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Props.Envelope) == 0 || w.Code != 200 {
			t.Fatalf("%s: %d %v %.250s", path, w.Code, err, w.Body.String())
		}
		pages[path] = body.Props.Envelope
	}
	if output := os.Getenv("BRUME_DEMO_CASES"); output != "" {
		data, err := json.Marshal(pages)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(output, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
