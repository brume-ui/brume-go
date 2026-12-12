package dbtest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
	"github.com/brume-ui/brume-go/upload"
)

// The form parity test declares the two Resources of brume-laravel's
// tests/Feature/GoParity/GoParityFormTest.php through Admin.Resource over the same rows and
// compares each list, form page and form dialog with the envelope Laravel wrote
// (testdata/laravel/form-*.json, see its README).

// abilityAuthorizer grants the abilities listed (all when nil), whatever the user and key, as
// brumeUser() and brumeUserWith([...]) do for one Resource.
type abilityAuthorizer struct{ abilities []string }

func (z abilityAuthorizer) Can(_ context.Context, _ auth.User, _, ability string) bool {
	if z.abilities == nil {
		return true
	}
	for _, a := range z.abilities {
		if a == ability {
			return true
		}
	}
	return false
}

var parityFormStatuses = []form.Option{
	{Value: "pending", Label: "待付款"},
	{Value: "paid", Label: "已付款"},
	{Value: "shipped", Label: "已出貨"},
	{Value: "completed", Label: "已完成"},
	{Value: "cancelled", Label: "已取消"},
}

var parityFormCategories = []form.Option{
	{Value: "服飾", Label: "服飾"},
	{Value: "家居", Label: "家居"},
	{Value: "3C 周邊", Label: "3C 周邊"},
}

// parityOrderResource is GoParityOrderResource.
type parityOrderResource struct{ db *sql.DB }

func (p parityOrderResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(p.db, sqlsource.SQLite, "parity_form_orders")
}

func (p parityOrderResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Deletable()
	g.Column("number", "訂單編號").Primary().Hideable(false)
	g.Column("customer", "客戶")
	g.Column("status", "狀態")
	g.Column("amount", "金額（NT$）").Numeric()

	customers := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) {
		return sqlsource.New(p.db, sqlsource.SQLite, "parity_form_orders"), nil
	}, "customer")
	g.Filters(func(f *grid.Filters) {
		f.Equal("customer", "客戶").RemoteSelect(customers, "customer", "customer")
	})

	g.RowAction("cancel", "取消訂單").
		Visible(func(row source.Record) bool { return row["status"] == "pending" || row["status"] == "paid" }).
		Form(func(f *form.Form) { f.Textarea("reason", "取消原因").Required().MaxLength(200) }, "取消訂單", "取消訂單").
		Handle(func(context.Context, *grid.ActionCall) (*grid.Feedback, error) {
			return grid.Toast("success", "已取消訂單").Refresh(), nil
		})

	g.QuickCreate(func(f *form.Form) {
		f.Text("customer", "客戶").Required().MaxLength(50)
		f.Currency("amount", "金額").Required().Min(0).Default(nil)
	})
	return nil
}

func (parityOrderResource) Form(_ *http.Request, f *form.Form) error {
	f.Presentation("modal").RecordLabel(func(rec source.Record) string { return rec["number"].(string) })
	f.Text("customer", "客戶").Required().MaxLength(50)
	f.Currency("amount", "金額").Required().Min(0).Default(nil)
	f.Select("status", "狀態").Options(parityFormStatuses...).Required().Default("pending")
	f.Select("category", "分類").Options(parityFormCategories...).Required().Default("家居")
	f.Textarea("note", "備註").MaxLength(1000)
	return nil
}

// parityProductResource is GoParityProductResource.
type parityProductResource struct{ db *sql.DB }

func (p parityProductResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(p.db, sqlsource.SQLite, "parity_form_products")
}

func (parityProductResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Deletable()
	g.Column("identifier", "貨號").Primary().Hideable(false)
	g.Column("name", "商品名稱")
	return nil
}

func (p parityProductResource) Form(_ *http.Request, f *form.Form) error {
	f.Layout("stacked")
	erpLocked := func(rec source.Record) bool { return rec != nil && rec["erp_updated_at"] != nil }
	isPreorder := form.Eq(form.Root("is_preorder"), true)

	f.Section("基本資料", func(f *form.Form) {
		f.Text("identifier", "貨號").Required().MaxLength(50).ReadOnlyWhen(erpLocked)
		f.Text("name", "商品名稱").Required().MaxLength(120).ReadOnlyWhen(erpLocked)
		f.Currency("price", "價格（NT$）").Decimals(0).Min(0).Required().Default(0).ReadOnlyWhen(erpLocked)
		f.Number("stock", "庫存").Min(0).Required().Default(0).ReadOnlyWhen(erpLocked)
		f.Text("barcode", "條碼").MaxLength(50)
		f.Switch("is_published", "上架").Default(false)
		f.Display("erp_updated_at", "ERP 同步時間").Value(func(rec source.Record) any {
			if t, ok := rec["erp_updated_at"].(time.Time); ok {
				return t.Format("2006-01-02 15:04")
			}
			return nil
		})
	})
	f.Section("圖片", func(f *form.Form) {
		f.Image("cover", "封面圖")
	})
	f.Section("預購", func(f *form.Form) {
		f.Switch("is_preorder", "預購商品").Default(false)
		f.Datetime("preorder_ships_at", "預計出貨時間").Required().ShowWhen(isPreorder)
		f.Text("preorder_note", "預購說明").Required().MaxLength(255).ShowWhen(isPreorder)
	})
	categories := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) {
		return sqlsource.New(p.db, sqlsource.SQLite, "parity_form_categories"), nil
	}, "name").Depth("depth").Sort(source.Order{Field: "position"})
	f.Section("銷售與限購", func(f *form.Form) {
		f.Select("category_id", "分類").Remote(categories, nil)
		f.Number("per_order_limit", "每單限購").Min(1).Default(nil)
		f.Number("total_limit", "總限購").Min(0).Default(nil).Help("留空表示不限量；不可小於已售出數量。")
		f.Display("remaining_limit", "剩餘可售")
		f.Display("sold_count", "已售出")
		f.DateRange("sale_period", "銷售期間", "sale_starts_on", "sale_ends_on")
	})
	return nil
}

// openParityFormDB holds the rows GoParityFormTest.php seeds, ids 1, 2, … in order.
func openParityFormDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	stmts := []string{
		`CREATE TABLE parity_form_orders (id INTEGER PRIMARY KEY AUTOINCREMENT, number TEXT, customer TEXT, status TEXT,
			category TEXT, amount INTEGER, note TEXT, created_at TIMESTAMP, updated_at TIMESTAMP)`,
		`CREATE TABLE parity_form_categories (id INTEGER PRIMARY KEY AUTOINCREMENT, parent_id INTEGER, name TEXT,
			position INTEGER, depth INTEGER)`,
		`CREATE TABLE parity_form_products (id INTEGER PRIMARY KEY AUTOINCREMENT, identifier TEXT, name TEXT,
			price INTEGER, stock INTEGER, barcode TEXT, is_published BOOLEAN, cover TEXT, is_preorder BOOLEAN,
			preorder_ships_at DATETIME, preorder_note TEXT, category_id INTEGER, per_order_limit INTEGER,
			total_limit INTEGER, remaining_limit INTEGER, sold_count INTEGER, erp_updated_at DATETIME,
			sale_starts_on DATE, sale_ends_on DATE, created_at TIMESTAMP, updated_at TIMESTAMP)`,
		`INSERT INTO parity_form_orders (number, customer, status, category, amount, note, created_at, updated_at) VALUES
			('BR-2001', '王小明', 'pending', '服飾', 1200, NULL, '2026-11-20 09:00:00', '2026-11-20 09:00:00'),
			('BR-2002', 'Alice', 'paid', '家居', 350, '請於週末配送', '2026-11-20 09:00:00', '2026-11-20 09:00:00'),
			('BR-2003', '林美玲', 'shipped', '3C 周邊', 45800, NULL, '2026-11-20 09:00:00', '2026-11-20 09:00:00')`,
		`INSERT INTO parity_form_categories (parent_id, name, position, depth) VALUES
			(NULL, '服飾', 1, 0), (1, '外套', 2, 1), (NULL, '家居', 3, 0)`,
		`INSERT INTO parity_form_products (identifier, name, price, stock, barcode, is_published, cover, is_preorder,
			preorder_ships_at, preorder_note, category_id, per_order_limit, total_limit, remaining_limit, sold_count,
			erp_updated_at, sale_starts_on, sale_ends_on, created_at, updated_at) VALUES
			('P-001', '棉質外套', 1590, 12, '4710001', 1, 'brume/parity/cover-1.jpg', 1, '2026-12-20 09:30:00',
			'十二月下旬出貨', 2, 3, 100, 97, 3, '2026-11-20 12:00:00', '2026-12-01', '2026-12-31',
			'2026-11-01 10:00:00', '2026-11-01 10:00:00')`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func parityFormAdmin(t *testing.T, db *sql.DB, abilities []string) *brume.Admin {
	t.Helper()
	dir := t.TempDir()
	a, err := brume.New(brume.Config{
		Secret:      []byte("parity-test-secret-0123456789abcdef"),
		LoginURL:    "/login",
		CurrentUser: func(*http.Request) (auth.User, bool) { return parityUser{super: abilities == nil}, true },
		Authorizer:  abilityAuthorizer{abilities: abilities},
		Storage:     upload.Local{Dir: filepath.Join(dir, "storage"), BaseURL: "/storage"},
		UploadTemp:  filepath.Join(dir, "temp"),
		Logger:      slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Resource("parity-form-orders", "訂單", parityOrderResource{db: db}, brume.PermissionKey("parity-form-orders"))
	a.Resource("parity-form-products", "商品", parityProductResource{db: db}, brume.PermissionKey("parity-form-products"))
	return a
}

func TestParityFormsWithLaravel(t *testing.T) {
	db := openParityFormDB(t)
	variants := []struct {
		name, uri, base string
		dialog          bool
		abilities       []string // nil: every ability
	}{
		{"form-orders-index", "/admin/parity-form-orders", "/admin/parity-form-orders", false, nil},
		{"form-orders-create", "/admin/parity-form-orders/create", "/admin/parity-form-orders", false, nil},
		{"form-orders-create-dialog", "/admin/parity-form-orders/create", "/admin/parity-form-orders", true, nil},
		{"form-orders-edit", "/admin/parity-form-orders/1/edit", "/admin/parity-form-orders", false, nil},
		{"form-orders-edit-dialog", "/admin/parity-form-orders/2/edit", "/admin/parity-form-orders", true, nil},
		{"form-orders-create-viewonly", "/admin/parity-form-orders/create", "/admin/parity-form-orders", false, []string{"view", "create"}},
		{"form-products-create", "/admin/parity-form-products/create", "/admin/parity-form-products", false, nil},
		{"form-products-edit", "/admin/parity-form-products/1/edit", "/admin/parity-form-products", false, nil},
	}
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			a := parityFormAdmin(t, db, v.abilities)
			r := httptest.NewRequest("GET", v.uri, nil)
			if v.dialog {
				r.Header.Set("X-Brume-Form", "1")
				r.Header.Set("Accept", "application/json")
			} else {
				r.Header.Set("X-Inertia", "true")
			}
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Fatalf("GET %s: %d %s", v.uri, w.Code, w.Body)
			}
			body := w.Body.Bytes()
			if !v.dialog {
				var page struct {
					Props struct {
						Envelope json.RawMessage `json:"envelope"`
					} `json:"props"`
				}
				if err := json.Unmarshal(body, &page); err != nil {
					t.Fatal(err)
				}
				body = page.Props.Envelope
			}
			got := decodeNumbers(t, body)
			contract.Assert(t, got, "PageEnvelope")

			raw, err := os.ReadFile(filepath.Join("..", "testdata", "laravel", v.name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			want := decodeNumbers(t, raw)
			for _, d := range jsonDiff("$", maskFormEnvelope(want, v.base), maskFormEnvelope(got, v.base)) {
				t.Error(d)
			}
		})
	}
}

// formURLKeys are the keys whose URL the README masks besides the G2 endpoints: the form's
// submit, list, upload and remote option URLs and the Resource's create and edit URLs.
var formURLKeys = map[string]bool{"url": true, "listUrl": true, "uploadUrl": true, "createUrl": true, "editUrl": true}

// maskFormEnvelope applies the README's form masking on top of the G2 one: formId becomes
// "<form>", and under formURLKeys a URL at or under the Resource's base path loses that path
// ("/admin/parity-form-orders/1/edit" is "1/edit", the list URL itself "").
func maskFormEnvelope(env any, base string) any {
	if page, ok := env.(map[string]any)["page"].(map[string]any); ok {
		if _, ok := page["formId"]; ok {
			page["formId"] = "<form>"
		}
	}
	return maskEnvelope(maskFormURLs(env, "", base), base)
}

func maskFormURLs(v any, key, base string) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = maskFormURLs(e, k, base)
		}
	case []any:
		for i, e := range x {
			x[i] = maskFormURLs(e, key, base)
		}
	case string:
		if !formURLKeys[key] {
			return v
		}
		if x == base {
			return ""
		}
		if strings.HasPrefix(x, base+"/") {
			return x[len(base)+1:]
		}
	}
	return v
}

// Only the listed keys and the Resource's own base path are masked.
func TestMaskFormURLs(t *testing.T) {
	in := map[string]any{
		"listUrl": "/admin/r", "editUrl": "/admin/r/{id}/edit", "label": "/admin/r/x",
		"submit": map[string]any{"url": "/admin/r/1"}, "uploadUrl": "/admin/rx/_brume/upload",
	}
	want := map[string]any{
		"listUrl": "", "editUrl": "{id}/edit", "label": "/admin/r/x",
		"submit": map[string]any{"url": "1"}, "uploadUrl": "/admin/rx/_brume/upload",
	}
	if got := maskFormURLs(in, "", "/admin/r"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}
