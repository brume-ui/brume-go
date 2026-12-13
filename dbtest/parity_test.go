package dbtest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// The parity test renders the grids of brume-laravel's tests/Feature/GoParity/GoParityTest.php
// through Admin.Grid over the same rows and compares each envelope with the one Laravel wrote
// (testdata/laravel, see its README): gridId and the URL prefixes are masked, everything else
// must be equal.

// parityUser is the signed-in admin; super users may do everything, the others only view.
type parityUser struct{ super bool }

func (parityUser) ID() string        { return "1" }
func (parityUser) Name() string      { return "管理員" }
func (parityUser) Login() string     { return "admin" }
func (parityUser) AvatarURL() string { return "" }

// parityAuthorizer grants a super user every ability and anyone else <key>.view only, as
// brumeUser() and brumeUserWith(['<key>.view']) do.
type parityAuthorizer struct{}

func (parityAuthorizer) Can(_ context.Context, u auth.User, _, ability string) bool {
	return u.(parityUser).super || ability == "view"
}

var parityStatuses = []grid.LabelOption{
	{Value: "pending", Label: "待付款", Tone: "warning"},
	{Value: "paid", Label: "已付款", Tone: "info"},
	{Value: "shipped", Label: "已出貨", Tone: "accent"},
	{Value: "completed", Label: "已完成", Tone: "success"},
	{Value: "cancelled", Label: "已取消", Tone: "danger"},
}

func parityStatusOptions() []grid.Option {
	opts := make([]grid.Option, 0, len(parityStatuses))
	for _, s := range parityStatuses {
		opts = append(opts, grid.Option{Value: s.Value, Label: s.Label})
	}
	return opts
}

// numberFormat is PHP's number_format($n): no decimals, "," between thousands.
func numberFormat(n int64) string {
	s := strconv.FormatInt(max(n, -n), 10)
	var b strings.Builder
	if n < 0 {
		b.WriteByte('-')
	}
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func TestNumberFormat(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 99: "99", 1200: "1,200", 45800: "45,800", 1234567: "1,234,567", -1234: "-1,234"} {
		if got := numberFormat(n); got != want {
			t.Errorf("numberFormat(%d) = %q, want %q", n, got, want)
		}
	}
}

func parityOrdersGrid(db *sql.DB) func(*http.Request, *grid.Grid) error {
	return func(_ *http.Request, g *grid.Grid) error {
		statuses := parityStatusOptions()
		g.Source(sqlsource.New(db, sqlsource.SQLite, "parity_orders")).
			DefaultSort("created_at", true).
			QuickSearch("搜尋訂單編號或客戶", "number", "customer").
			PerPage(15, 15, 50, 100).
			Deletable().
			Exportable("")

		g.Column("number", "訂單編號").Primary().Hideable(false)
		g.Column("customer", "客戶")
		g.Column("status", "狀態").Label("", parityStatuses...).Editable(grid.SelectEditor(statuses...))
		g.Column("category", "分類")
		g.Column("amount", "金額（NT$）").Numeric().Sortable().
			Display(func(v any, _ source.Record) any { return numberFormat(v.(int64)) })
		g.Column("created_at", "建立時間").Sortable().
			Display(func(v any, _ source.Record) any { return v.(time.Time).Format("2006-01-02 15:04") })
		g.Column("updated_at", "更新時間").Hidden()

		g.Filters(func(f *grid.Filters) {
			f.Equal("status", "狀態").Select(statuses...)
			f.In("category", "分類").MultipleSelect(
				grid.Option{Value: "服飾", Label: "服飾"}, grid.Option{Value: "家居", Label: "家居"},
				grid.Option{Value: "3C 周邊", Label: "3C 周邊"})
			f.Like("customer", "客戶")
			f.Between("amount", "金額（NT$）").Number()
			f.Between("created_at", "建立時間").DateInput(false)
			// Laravel's scope is the month of "now", frozen at 2026-12-01 10:00:00.
			start, end := "2026-12-01", "2026-12-31"
			f.Scope("this_month", "本月", source.Condition{Field: "created_at", Op: source.DateBetween, Start: &start, End: &end})
			f.Selector("stage", "階段", true, statuses...).Column("status")
		})

		shipped := func(context.Context, *grid.ActionCall) (*grid.Feedback, error) {
			return grid.Toast("success", "已出貨"), nil
		}
		g.RowAction("ship", "標記出貨").Icon("truck").Exposed().
			Visible(func(row source.Record) bool { return row["status"] == "paid" }).
			Handle(shipped)
		g.BatchAction("ship", "標記出貨").Icon("truck").
			Confirm("將 {count} 筆訂單標記為已出貨？", "只有已付款的訂單會改成已出貨。", "出貨").
			Handle(shipped)
		return nil
	}
}

func parityProductsGrid(db *sql.DB) func(*http.Request, *grid.Grid) error {
	return func(_ *http.Request, g *grid.Grid) error {
		g.Source(sqlsource.New(db, sqlsource.SQLite, "parity_products")).
			QuickSearch("搜尋貨號或商品名稱", "identifier", "name").
			Deletable().
			Exportable("products")

		g.Column("identifier", "貨號").Primary().Hideable(false)
		g.Column("name", "商品名稱")
		g.Column("price", "價格（NT$）").Numeric().
			Display(func(v any, _ source.Record) any { return numberFormat(v.(int64)) })
		g.Column("is_published", "上架").Switch("", "")
		g.Column("is_bundle", "組合商品").Label("accent",
			grid.LabelOption{Value: "0", Label: "單品"}, grid.LabelOption{Value: "1", Label: "組合"})

		g.Filters(func(f *grid.Filters) {
			f.Equal("is_published", "上架狀態").Select(grid.Option{Value: "1", Label: "已上架"}, grid.Option{Value: "0", Label: "未上架"})
			f.Equal("category_id", "分類").Select(grid.Option{Value: "1", Label: "服飾"}, grid.Option{Value: "2", Label: "家居"})
			f.Equal("is_bundle", "商品類型").Select(grid.Option{Value: "0", Label: "單品"}, grid.Option{Value: "1", Label: "組合商品"})
		})
		return nil
	}
}

// openParityDB holds the rows GoParityTest.php seeds, ids 1, 2, … in order.
func openParityDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	stmts := []string{
		`CREATE TABLE parity_orders (id INTEGER PRIMARY KEY AUTOINCREMENT, number TEXT, customer TEXT, status TEXT,
			category TEXT, amount INTEGER, created_at TIMESTAMP, updated_at TIMESTAMP)`,
		`CREATE TABLE parity_products (id INTEGER PRIMARY KEY AUTOINCREMENT, identifier TEXT, name TEXT, price INTEGER,
			is_published BOOLEAN, is_bundle BOOLEAN, category_id INTEGER, created_at TIMESTAMP, updated_at TIMESTAMP)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	orders := [][]any{
		{"BR-1001", "王小明", "paid", "服飾", 1200, "2026-11-03 09:00:00", "2026-11-03 09:30:00"},
		{"BR-1002", "Alice", "paid", "家居", 350, "2026-11-15 14:20:00", "2026-11-16 08:00:00"},
		{"BR-1003", "林美玲", "shipped", "3C 周邊", 45800, "2026-12-01 08:05:00", "2026-12-01 09:00:00"},
		{"BR-1004", "Andy", "paid", "服飾", 99, "2026-12-01 09:59:00", "2026-12-01 09:59:00"},
		{"BR-1005", "陳大文", "completed", "家居", 1234567, "2026-10-20 18:45:00", "2026-10-25 10:00:00"},
		{"BR-1006", "Amber", "paid", "3C 周邊", 560, "2026-11-28 11:11:00", "2026-11-28 11:11:00"},
		{"BR-1007", "王小明", "cancelled", "服飾", 780, "2026-12-01 07:30:00", "2026-12-01 07:45:00"},
	}
	for _, o := range orders {
		if _, err := db.Exec(`INSERT INTO parity_orders (number, customer, status, category, amount, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, o...); err != nil {
			t.Fatal(err)
		}
	}
	products := [][]any{
		{"P-001", "棉質T恤", 590, 1, 0, 1},
		{"P-002", "亞麻抱枕", 1280, 0, 0, 2},
		{"P-003", "居家組合", 2990, 1, 1, 2},
	}
	for _, p := range products {
		if _, err := db.Exec(`INSERT INTO parity_products (identifier, name, price, is_published, is_bundle, category_id, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, '2026-11-01 10:00:00', '2026-11-01 10:00:00')`, p...); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func parityAdmin(t *testing.T, db *sql.DB, user parityUser) *brume.Admin {
	t.Helper()
	a, err := brume.New(brume.Config{
		Secret:      []byte("parity-test-secret-0123456789abcdef"),
		LoginURL:    "/login",
		CurrentUser: func(*http.Request) (auth.User, bool) { return user, true },
		Authorizer:  parityAuthorizer{},
		Logger:      slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Grid("parity-orders", "訂單", parityOrdersGrid(db), brume.PermissionKey("parity-orders"))
	a.Grid("parity-products", "商品", parityProductsGrid(db), brume.PermissionKey("parity-products"))
	return a
}

func TestParityWithLaravel(t *testing.T) {
	db := openParityDB(t)
	variants := []struct {
		name, uri string
		super     bool
	}{
		{"orders-default", "/admin/parity-orders", true},
		{"orders-query", "/admin/parity-orders?sort=-amount&q=A&filter[status]=paid&filter[amount][start]=100&per_page=50", true},
		{"orders-scope", "/admin/parity-orders?scope=this_month&filter[stage][]=paid&filter[stage][]=shipped", true},
		{"orders-readonly", "/admin/parity-orders", false},
		{"products-default", "/admin/parity-products", true},
	}
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			a := parityAdmin(t, db, parityUser{super: v.super})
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

			raw, err := os.ReadFile(filepath.Join("..", "testdata", "laravel", v.name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			want := decodeNumbers(t, raw)
			pagePath, _, _ := strings.Cut(v.uri, "?")
			for _, d := range jsonDiff("$", maskEnvelope(want, pagePath), maskEnvelope(got, pagePath)) {
				t.Error(d)
			}
		})
	}
}

func decodeNumbers(t *testing.T, b []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode: %v\n%s", err, b)
	}
	return v
}

// maskEnvelope applies the README's masking: gridId becomes "<grid>", and every endpoint URL
// under the variant's page path loses that path ("/admin/parity-orders/_brume/export" is
// "_brume/export").
func maskEnvelope(env any, pagePath string) any {
	if page, ok := env.(map[string]any)["page"].(map[string]any); ok {
		if _, ok := page["gridId"]; ok {
			page["gridId"] = "<grid>"
		}
	}
	return maskURLs(env, pagePath)
}

// maskURLs strips pagePath+"/" from every string starting with pagePath+"/_brume/"; a string
// under any other prefix is left as is, so a wrong one fails the diff.
func maskURLs(v any, pagePath string) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = maskURLs(e, pagePath)
		}
	case []any:
		for i, e := range x {
			x[i] = maskURLs(e, pagePath)
		}
	case string:
		if strings.HasPrefix(x, pagePath+"/_brume/") {
			return x[len(pagePath)+1:]
		}
	}
	return v
}

// jsonDiff lists where got differs from want, by JSON path; object key order is not compared, and
// numbers compare by value (G4-R3: PHP's 25.0 equals Go's 25).
func jsonDiff(path string, want, got any) []string {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: want an object, got %s", path, show(got))}
		}
		var out []string
		keys := make([]string, 0, len(w)+len(g))
		for k := range w {
			keys = append(keys, k)
		}
		for k := range g {
			if _, ok := w[k]; !ok {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			wv, inW := w[k]
			gv, inG := g[k]
			switch {
			case !inG:
				out = append(out, fmt.Sprintf("%s.%s: missing, want %s", path, k, show(wv)))
			case !inW:
				out = append(out, fmt.Sprintf("%s.%s: unexpected %s", path, k, show(gv)))
			default:
				out = append(out, jsonDiff(path+"."+k, wv, gv)...)
			}
		}
		return out
	case []any:
		g, ok := got.([]any)
		if !ok {
			return []string{fmt.Sprintf("%s: want an array, got %s", path, show(got))}
		}
		if len(w) != len(g) {
			return []string{fmt.Sprintf("%s: want %d items %s, got %d %s", path, len(w), show(w), len(g), show(g))}
		}
		var out []string
		for i := range w {
			out = append(out, jsonDiff(fmt.Sprintf("%s[%d]", path, i), w[i], g[i])...)
		}
		return out
	}
	if wn, ok := want.(json.Number); ok {
		if gn, ok := got.(json.Number); ok && sameNumber(wn, gn) {
			return nil
		}
	}
	if !reflect.DeepEqual(want, got) {
		return []string{fmt.Sprintf("%s: want %s, got %s", path, show(want), show(got))}
	}
	return nil
}

func show(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Only the variant's own page path is masked: an endpoint under any other prefix stays and fails
// the diff.
func TestMaskURLsOnlyPagePath(t *testing.T) {
	in := map[string]any{"a": "/admin/parity-orders/_brume/export", "b": []any{"/other/_brume/export", "/admin/parity-orders-x/_brume/export", "/admin/parity-orders/x"}}
	want := map[string]any{"a": "_brume/export", "b": []any{"/other/_brume/export", "/admin/parity-orders-x/_brume/export", "/admin/parity-orders/x"}}
	if got := maskURLs(in, "/admin/parity-orders"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

// sameNumber reports whether two JSON numbers have the same value, whatever their spelling.
func sameNumber(a, b json.Number) bool {
	x, okA := new(big.Rat).SetString(string(a))
	y, okB := new(big.Rat).SetString(string(b))
	return okA && okB && x.Cmp(y) == 0
}

func TestSameNumber(t *testing.T) {
	if !sameNumber("25.0", "25") || !sameNumber("1.50", "1.5") || sameNumber("1.5", "1.05") {
		t.Error("sameNumber")
	}
	if d := jsonDiff("$", map[string]any{"n": json.Number("25.0")}, map[string]any{"n": json.Number("25")}); d != nil {
		t.Error(d)
	}
}
