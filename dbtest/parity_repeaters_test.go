package dbtest

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
	"github.com/brume-ui/brume-go/upload"
)

// The repeater parity test declares GoParityRepeaterResource of brume-laravel's
// tests/Feature/GoParity/GoParityRepeaterTest.php (a table repeater with a when() branch and
// distinct sizes, a stacked repeater with a nested one, an embeds block and a tree) through
// Admin.Resource over the same row, compares its create and edit pages with the envelopes Laravel
// wrote (testdata/laravel/form-repeaters-*.json), and replays Laravel's answers
// (testdata/laravel/validate-repeaters.json): the status, a 422's errors and the row afterwards.
// Legacy row keys are masked (ruling G5a-R2). See the README there.

// parityCategoryTree is ShowcaseItem::CATEGORY_TREE.
var parityCategoryTree = []map[string]any{
	{"id": 1, "name": "廚房用品", "parent_id": 0},
	{"id": 2, "name": "餐具", "parent_id": 1},
	{"id": 3, "name": "杯盤", "parent_id": 2},
	{"id": 4, "name": "刀叉匙", "parent_id": 2},
	{"id": 5, "name": "烹調器具", "parent_id": 1},
	{"id": 6, "name": "居家布品", "parent_id": 0},
	{"id": 7, "name": "桌巾與餐墊", "parent_id": 6},
	{"id": 8, "name": "抱枕與毯子", "parent_id": 6},
	{"id": 9, "name": "文具", "parent_id": 0},
	{"id": 10, "name": "燈具", "parent_id": 0},
}

// parityRepeaterResource is GoParityRepeaterResource.
type parityRepeaterResource struct{ db *sql.DB }

func (p parityRepeaterResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(p.db, sqlsource.SQLite, "parity_repeaters")
}

func (parityRepeaterResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("name", "名稱").Primary()
	return nil
}

func (parityRepeaterResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("name", "名稱").Required()
	f.Table("size_chart", "尺寸表", func(r *form.Form) {
		r.Text("size", "尺寸").Required().MaxLength(10)
		r.Number("chest", "胸圍").Min(0)
		r.Number("length", "衣長").Min(0)
		r.Number("shoulder", "肩寬").Min(0)
		r.Select("fit", "版型").Options(form.Option{Value: "regular", Label: "標準"}, form.Option{Value: "loose", Label: "寬鬆"}).
			Default("regular").
			When("loose", func(b *form.Form) { b.Text("ease", "寬鬆說明").Required().MaxLength(30) })
	}).Max(8).Distinct("size")
	f.Repeater("faqs", "常見問題", func(r *form.Form) {
		r.Text("question", "問題").Required().MaxLength(120)
		r.Repeater("links", "連結", func(l *form.Form) {
			l.Text("url", "網址")
		}).Max(2)
	})
	f.Embeds("meta", "附加資訊", func(e *form.Form) {
		e.Select("color", "顏色").Options(
			form.Option{Value: "teal", Label: "青"}, form.Option{Value: "sand", Label: "沙"},
			form.Option{Value: "slate", Label: "灰"}, form.Option{Value: "rose", Label: "玫瑰"},
		).Default("teal")
		e.Textarea("note", "附註").MaxLength(500)
		e.Color("accent", "強調色").Alpha(true)
	})
	f.Tree("related_categories", "相關分類").Nodes(parityCategoryTree).Expand(false)
	return nil
}

// openParityRepeaterDB holds the row GoParityRepeaterTest.php seeds, its JSON columns as the text
// PHP's json_encode wrote.
func openParityRepeaterDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	for _, s := range []string{
		`CREATE TABLE parity_repeaters (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL,
			size_chart TEXT, faqs TEXT, meta TEXT, related_categories TEXT,
			created_at TIMESTAMP, updated_at TIMESTAMP)`,
		`INSERT INTO parity_repeaters (name, size_chart, faqs, meta, related_categories, created_at, updated_at)
			VALUES ('Alpha',
			'[{"_brume":{"key":"row-s"},"size":"S","chest":92,"length":64,"shoulder":40,"fit":"regular","legacy_note":"舊尺寸"},{"_brume":{"key":"row-m"},"size":"M","chest":98,"length":67,"shoulder":42,"fit":"loose","ease":"下擺略寬"}]',
			'[{"question":"可以退貨嗎？","links":[{"url":"https:\/\/example.com\/returns"}]}]',
			'{"color":"sand","extra":1}', '["3","4"]',
			'2026-11-01 10:00:00', '2026-11-01 10:00:00')`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func parityRepeaterAdmin(t *testing.T, db *sql.DB) *brume.Admin {
	t.Helper()
	dir := t.TempDir()
	a, err := brume.New(brume.Config{
		Secret:      []byte("parity-test-secret-0123456789abcdef"),
		LoginURL:    "/login",
		CurrentUser: func(*http.Request) (auth.User, bool) { return parityUser{super: true}, true },
		Authorizer:  abilityAuthorizer{},
		Storage:     upload.Local{Dir: filepath.Join(dir, "storage"), BaseURL: "/storage"},
		UploadTemp:  filepath.Join(dir, "temp"),
		Logger:      slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Resource("parity-repeaters", "結構", parityRepeaterResource{db: db}, brume.PermissionKey("parity-repeaters"))
	return a
}

// maskLegacyKeys replaces every row key Laravel or Go derived for a stored row without _brume
// ("legacy:" and a hash, which each connector computes from its own inputs, ruling G5a-R2) with
// "legacy:<key>". Keys written by a client, or stored, stay as they are.
func maskLegacyKeys(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			if s, ok := x.(string); ok && k == "key" && strings.HasPrefix(s, "legacy:") {
				v[k] = "legacy:<key>"
				continue
			}
			v[k] = maskLegacyKeys(x)
		}
	case []any:
		for i, x := range v {
			v[i] = maskLegacyKeys(x)
		}
	}
	return v
}

func TestMaskLegacyKeys(t *testing.T) {
	got := maskLegacyKeys(map[string]any{
		"_brume": map[string]any{"key": "legacy:ab12"},
		"rows":   []any{map[string]any{"_brume": map[string]any{"key": "row-s"}}, "legacy:x"},
	})
	want := map[string]any{
		"_brume": map[string]any{"key": "legacy:<key>"},
		"rows":   []any{map[string]any{"_brume": map[string]any{"key": "row-s"}}, "legacy:x"},
	}
	for _, d := range jsonDiff("$", want, got) {
		t.Error(d)
	}
}

// storedRepeater is row 1 as the Laravel test records it: the name and each JSON column decoded.
func storedRepeater(t *testing.T, db *sql.DB) any {
	t.Helper()
	var name string
	var sizeChart, faqs, meta, related sql.NullString
	err := db.QueryRow(`SELECT name, size_chart, faqs, meta, related_categories FROM parity_repeaters WHERE id = 1`).
		Scan(&name, &sizeChart, &faqs, &meta, &related)
	if err != nil {
		t.Fatal(err)
	}
	col := func(s sql.NullString) any {
		if !s.Valid {
			return nil
		}
		return decodeNumbers(t, []byte(s.String))
	}
	return map[string]any{
		"name": name, "size_chart": col(sizeChart), "faqs": col(faqs), "meta": col(meta),
		"related_categories": col(related),
	}
}

func TestParityRepeatersWithLaravel(t *testing.T) {
	db := openParityRepeaterDB(t)
	const base = "/admin/parity-repeaters"
	for _, v := range []struct{ name, uri string }{
		{"form-repeaters-create", base + "/create"},
		{"form-repeaters-edit", base + "/1/edit"},
	} {
		t.Run(v.name, func(t *testing.T) {
			a := parityRepeaterAdmin(t, db)
			r := httptest.NewRequest("GET", v.uri, nil)
			r.Header.Set("X-Inertia", "true")
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Fatalf("GET %s: %d %s", v.uri, w.Code, w.Body)
			}
			var page struct {
				Props struct {
					Envelope json.RawMessage `json:"envelope"`
				} `json:"props"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			got := decodeNumbers(t, page.Props.Envelope)
			contract.Assert(t, got, "PageEnvelope")
			want := decodeNumbers(t, readLaravelFixture(t, v.name))
			for _, d := range jsonDiff("$", maskLegacyKeys(maskFormEnvelope(want, base)), maskLegacyKeys(maskFormEnvelope(got, base))) {
				t.Error(d)
			}
		})
	}

	// Each answer Laravel recorded is replayed in order on a fresh copy of the row: the same
	// payload PUT to row 1 must give the same status, a 422 the same errors, and the row
	// afterwards must be Laravel's.
	t.Run("validate-repeaters", func(t *testing.T) {
		var answers []struct {
			Label   string          `json:"label"`
			Payload json.RawMessage `json:"payload"`
			Status  int             `json:"status"`
			Errors  json.RawMessage `json:"errors"`
			Stored  json.RawMessage `json:"stored"`
		}
		if err := json.Unmarshal(readLaravelFixture(t, "validate-repeaters"), &answers); err != nil {
			t.Fatal(err)
		}
		if len(answers) == 0 {
			t.Fatal("no answers")
		}
		db := openParityRepeaterDB(t)
		a := parityRepeaterAdmin(t, db)
		first := httptest.NewRecorder()
		a.ServeHTTP(first, httptest.NewRequest("GET", base, nil))
		c := &resourceClient{a: a, cookies: first.Result().Cookies()}
		for _, ans := range answers {
			w := c.send("PUT", base+"/1", `{"values":`+string(ans.Payload)+`}`)
			if w.Code != ans.Status {
				t.Errorf("%s: status %d, want %d: %.300s", ans.Label, w.Code, ans.Status, w.Body)
			} else {
				body := decodeNumbers(t, w.Body.Bytes())
				if w.Code == 422 {
					contract.Assert(t, body, "ErrorResponse")
					for _, d := range jsonDiff(ans.Label, decodeNumbers(t, ans.Errors), body.(map[string]any)["errors"]) {
						t.Error(d)
					}
				} else {
					contract.Assert(t, body, "FormSubmitResponse")
				}
			}
			want := maskLegacyKeys(decodeNumbers(t, ans.Stored))
			for _, d := range jsonDiff(ans.Label+" stored", want, maskLegacyKeys(storedRepeater(t, db))) {
				t.Error(d)
			}
		}
	})
}
