package dbtest

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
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

// The field parity test declares the Resource of brume-laravel's
// tests/Feature/GoParity/GoParityFieldTest.php (one field of every G4a type) through
// Admin.Resource over the same rows, compares its list, create and edit pages with the envelopes
// Laravel wrote (testdata/laravel/form-fields-*.json), and replays Laravel's validation answers
// (testdata/laravel/validate-fields.json) through the update endpoint. See the README there.

// parityFieldResource is GoParityFieldResource.
type parityFieldResource struct{ db *sql.DB }

func (p parityFieldResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(p.db, sqlsource.SQLite, "parity_form_fields")
}

func (parityFieldResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Deletable()
	g.Column("name", "名稱").Primary().Hideable(false)
	return nil
}

// Row 2 may be listed but not edited.
func (parityFieldResource) EditableRows(*http.Request) func(rec source.Record) bool {
	return func(rec source.Record) bool { return rec["id"] != int64(2) }
}

func (parityFieldResource) Form(_ *http.Request, f *form.Form) error {
	f.Section("文字", func(f *form.Form) {
		f.Text("name", "名稱").Required().MaxLength(50)
		f.Color("accent", "強調色").Alpha(true).Swatches("F00", "#00ff00")
		f.Color("plain_color", "底色")
		f.Tel("phone", "電話")
		f.Mobile("mobile", "手機")
		f.Ip("server_ip", "伺服器 IP")
		f.Ip("ipv4", "IPv4").V4()
		f.Icon("icon", "圖示")
		f.Icon("icon2", "精選圖示").Icons("home", "coffee")
		f.Autocomplete("brand", "品牌").Suggestions("Acme", "Brume").MaxLength(100)
	})
	f.Section("數值與時間", func(f *form.Form) {
		f.Month("birth_month", "生日月份")
		f.Year("founded_year", "創立年份")
		f.Timezone("timezone", "時區")
		f.Rate("discount_rate", "折扣率").Decimals(2).Min(0).Max(100)
		f.Slider("volume", "音量").Min(0).Max(100).Step(5)
		f.Time("reminder_at", "提醒時間")
		f.Time("alarm_at", "鬧鐘").Seconds(true)
		f.Range("weight", "重量範圍", "weight_min", "weight_max").Decimals(2)
		f.TimeRange("business_hours", "營業時間", "opens_at", "closes_at")
		f.DatetimeRange("event_period", "活動期間", "event_starts_at", "event_ends_at")
	})
	f.Section("結構與條件", func(f *form.Form) {
		f.KeyValue("specs", "規格").KeyLabel("項目").ValueLabel("內容").MaxPairs(20)
		f.List("selling_points", "賣點").MaxItems(6).MaxLength(40)
		f.List("notes", "備忘").Sortable(false)
		f.Listbox("badges", "標章").Options(
			form.Option{Value: "new", Label: "新品"}, form.Option{Value: "hot", Label: "熱賣"}, form.Option{Value: "sale", Label: "特價"},
		).MaxSelections(2)
		f.Select("shipping_method", "運送方式").Options(form.Option{Value: "home", Label: "宅配"}, form.Option{Value: "store", Label: "超商取貨"}).
			When("home", func(f *form.Form) {
				f.Select("delivery_slot", "配送時段").Options(form.Option{Value: "am", Label: "上午"}, form.Option{Value: "pm", Label: "下午"}).Required()
			}).
			When("store", func(f *form.Form) { f.Text("store_name", "門市名稱").Required().MaxLength(30) })
		f.Switch("has_gift", "附贈品").Default(false)
		f.Text("gift_note", "贈品備註").MaxLength(100).EnableWhen(form.Eq(form.Root("has_gift"), true))
		f.Block("補充", func(f *form.Form) { f.Text("memo", "備註") })
		f.HTML("<p>請參考<strong>說明</strong></p>", "說明")
		f.Button("查看列表", "/admin/parity-form-fields").NewTab().Secondary()
		f.ButtonFunc("同名項目", func(rec source.Record) string {
			if rec == nil {
				return "/admin/parity-form-fields"
			}
			return "/admin/parity-form-fields?q=" + rec["name"].(string)
		})
	})
	f.Section("媒體", func(f *form.Form) {
		f.MultipleImage("gallery", "相簿").Sortable(true).MaxFiles(6).Extra(func(f *form.Form) { f.URL("link", "連結") })
		f.MultipleFile("documents", "文件").Sortable(false)
	})
	return nil
}

// openParityFieldDB holds the rows GoParityFieldTest.php seeds. Laravel's integer and boolean
// casts are INTEGER and BOOLEAN columns; its decimal-looking and time values are TEXT, as
// Laravel's string columns hold them; its datetimes are DATETIME.
func openParityFieldDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	stmts := []string{
		`CREATE TABLE parity_form_fields (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, accent TEXT,
			plain_color TEXT, phone TEXT, mobile TEXT, server_ip TEXT, ipv4 TEXT, icon TEXT, icon2 TEXT, brand TEXT,
			birth_month INTEGER, founded_year INTEGER, timezone TEXT, discount_rate TEXT, volume INTEGER,
			reminder_at TEXT, alarm_at TEXT, weight_min TEXT, weight_max TEXT, opens_at TEXT, closes_at TEXT,
			event_starts_at DATETIME, event_ends_at DATETIME, specs TEXT, selling_points TEXT, notes TEXT,
			badges TEXT, shipping_method TEXT, delivery_slot TEXT, store_name TEXT, has_gift BOOLEAN NOT NULL DEFAULT 0,
			gift_note TEXT, memo TEXT, gallery TEXT, documents TEXT, created_at TIMESTAMP, updated_at TIMESTAMP)`,
		`INSERT INTO parity_form_fields (name, accent, plain_color, phone, mobile, server_ip, ipv4, icon, icon2, brand,
			birth_month, founded_year, timezone, discount_rate, volume, reminder_at, alarm_at, weight_min, weight_max,
			opens_at, closes_at, event_starts_at, event_ends_at, specs, selling_points, notes, badges, shipping_method,
			delivery_slot, store_name, has_gift, gift_note, memo, gallery, documents, created_at, updated_at) VALUES
			('Alpha', '#aabbccdd', NULL, '02-2345-6789#123', '0912345678', '2001:db8::8a2e:370:7334', '10.0.0.1',
			'zzz-not-real', 'home', 'Acme', 3, 1999, 'Asia/Tokyo', '12.50', 20, '09:05:30', '07:45:00', '1.5', '3',
			'22:00:00', '06:00:00', '2026-12-10 09:00:00', '2026-12-12 18:00:00', '{"__proto__":"x","1":"one"}',
			'["輕量","防潑水"]', NULL, '["new","hot"]', 'store', NULL, '台北店', 0, 'stale', 'm',
			'[{"path":"brume/parity/g1.jpg","extra":{"link":"https://example.com/1"}},{"path":"brume/parity/g2.jpg","extra":{}}]',
			'["brume/parity/doc1.pdf"]', '2026-11-01 10:00:00', '2026-11-01 10:00:00')`,
		`INSERT INTO parity_form_fields (name, has_gift, created_at, updated_at) VALUES
			('Beta', 0, '2026-11-02 10:00:00', '2026-11-02 10:00:00')`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func parityFieldAdmin(t *testing.T, db *sql.DB) *brume.Admin {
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
	a.Resource("parity-form-fields", "欄位", parityFieldResource{db: db}, brume.PermissionKey("parity-form-fields"))
	return a
}

func TestParityFieldsWithLaravel(t *testing.T) {
	db := openParityFieldDB(t)
	const base = "/admin/parity-form-fields"
	for _, v := range []struct{ name, uri string }{
		{"form-fields-index", base},
		{"form-fields-create", base + "/create"},
		{"form-fields-edit", base + "/1/edit"},
	} {
		t.Run(v.name, func(t *testing.T) {
			a := parityFieldAdmin(t, db)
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
			for _, d := range jsonDiff("$", maskFormEnvelope(want, base), maskFormEnvelope(got, base)) {
				t.Error(d)
			}
		})
	}
}

// Each answer Laravel recorded is replayed in order on the same rows: the same payload PUT to
// row 1 must give the same status and, for a 422, the same errors (keys and messages).
func TestParityFieldValidationWithLaravel(t *testing.T) {
	var answers []struct {
		Label   string          `json:"label"`
		Payload json.RawMessage `json:"payload"`
		Status  int             `json:"status"`
		Errors  json.RawMessage `json:"errors"`
	}
	if err := json.Unmarshal(readLaravelFixture(t, "validate-fields"), &answers); err != nil {
		t.Fatal(err)
	}
	if len(answers) == 0 {
		t.Fatal("no answers")
	}
	db := openParityFieldDB(t)
	a := parityFieldAdmin(t, db)
	first := httptest.NewRecorder()
	a.ServeHTTP(first, httptest.NewRequest("GET", "/admin/parity-form-fields", nil))
	c := &resourceClient{a: a, cookies: first.Result().Cookies()}
	for _, ans := range answers {
		w := c.send("PUT", "/admin/parity-form-fields/1", `{"values":`+string(ans.Payload)+`}`)
		if w.Code != ans.Status {
			t.Errorf("%s: status %d, want %d: %s", ans.Label, w.Code, ans.Status, w.Body)
			continue
		}
		body := decodeNumbers(t, w.Body.Bytes())
		if w.Code != 422 {
			contract.Assert(t, body, "FormSubmitResponse")
			continue
		}
		contract.Assert(t, body, "ErrorResponse")
		want := withGoListMessage(decodeNumbers(t, ans.Errors))
		for _, d := range jsonDiff(ans.Label, want, body.(map[string]any)["errors"]) {
			t.Error(d)
		}
	}
}

func readLaravelFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "laravel", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// laravelListFallback is the English text Laravel falls back to for the list rule, which its
// zh_TW catalog lacks; Go has a zh_TW text of its own (README "Validation texts", a G3 choice).
var laravelListFallback = regexp.MustCompile(`^The (.+) field must be a list\.$`)

// withGoListMessage rewrites that one documented difference in Laravel's errors into Go's text,
// so every other message still compares verbatim.
func withGoListMessage(errs any) any {
	m, _ := errs.(map[string]any)
	for _, msgs := range m {
		list, _ := msgs.([]any)
		for i, msg := range list {
			if s, ok := msg.(string); ok {
				list[i] = laravelListFallback.ReplaceAllString(s, "$1 必須是清單。")
			}
		}
	}
	return errs
}
