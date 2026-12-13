package dbtest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/geocode"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
	"github.com/brume-ui/brume-go/upload"
)

// The editor parity test declares GoParityEditorResource of brume-laravel's
// tests/Feature/GoParity/GoParityEditorTest.php (rich text, markdown with images, two maps and a
// captcha) through Admin.Resource over the same row, compares its create and edit pages with the
// envelopes Laravel wrote (testdata/laravel/form-editors-*.json), and replays Laravel's answers
// (testdata/laravel/validate-editors.json): the status, a 422's errors and the row afterwards.
// See the README there.

// parityEditorResource is GoParityEditorResource.
type parityEditorResource struct{ db *sql.DB }

func (p parityEditorResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(p.db, sqlsource.SQLite, "parity_editors")
}

func (parityEditorResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("name", "名稱").Primary()
	return nil
}

func (parityEditorResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("name", "名稱").Required()
	f.RichText("body", "內容").Required()
	f.Markdown("notes", "備註").Images().MaxLength(500)
	f.Map("place", "位置", "place_lat", "place_lng")
	f.Map("pickup", "取貨點", "pickup_lat", "pickup_lng").Required().WithoutSearch()
	f.Captcha("")
	return nil
}

// openParityEditorDB holds the row GoParityEditorTest.php seeds: place in two TEXT columns
// (Laravel string columns), pickup in two DECIMAL ones (SQLite stores those as REAL).
func openParityEditorDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	for _, s := range []string{
		`CREATE TABLE parity_editors (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, body TEXT, notes TEXT,
			place_lat TEXT, place_lng TEXT, pickup_lat DECIMAL(10,7), pickup_lng DECIMAL(10,7),
			created_at TIMESTAMP, updated_at TIMESTAMP)`,
		`INSERT INTO parity_editors (name, body, notes, place_lat, place_lng, pickup_lat, pickup_lng, created_at, updated_at)
			VALUES ('Alpha', '<p>Hello <strong>world</strong></p>', 'a` + "\n" + `b', '25.0339', '121.5645', 25.0478, 121.517,
			'2026-11-01 10:00:00', '2026-11-01 10:00:00')`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// parityCaptcha answers 7777 to every challenge and consumes ids on Verify, as the answers
// Laravel's test issues (mews drawing "7777").
type parityCaptcha struct {
	seq  int
	live map[string]bool
}

func (p *parityCaptcha) Generate(_ context.Context, config string) (brume.CaptchaChallenge, error) {
	if config != "default" {
		return brume.CaptchaChallenge{}, brume.ErrUnknownCaptchaConfig
	}
	p.seq++
	id := fmt.Sprintf("c%d", p.seq)
	p.live[id] = true
	return brume.CaptchaChallenge{ID: id, Image: []byte("\x89PNG\r\n\x1a\n"), ContentType: "image/png"}, nil
}

func (p *parityCaptcha) Verify(_ context.Context, _, id, answer string) bool {
	ok := p.live[id]
	delete(p.live, id)
	return ok && answer == "7777"
}

// noGeocoder is set only so Leaflet maps emit search, as Laravel's default Nominatim makes them;
// the test never searches.
type noGeocoder struct{}

func (noGeocoder) Search(context.Context, string, string) ([]geocode.Result, error) {
	return nil, geocode.ErrFailed
}

func parityEditorAdmin(t *testing.T, db *sql.DB) *brume.Admin {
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
		// The seed is already clean, so a sanitiser returning its input is HTMLPurifier's answer.
		RichText: brume.RichTextConfig{Sanitize: func(html string) string { return html }},
		Geocoder: noGeocoder{},
		Captcha:  &parityCaptcha{live: map[string]bool{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Resource("parity-editors", "編輯器", parityEditorResource{db: db}, brume.PermissionKey("parity-editors"))
	return a
}

func TestParityEditorsWithLaravel(t *testing.T) {
	db := openParityEditorDB(t)
	const base = "/admin/parity-editors"
	for _, v := range []struct{ name, uri string }{
		{"form-editors-create", base + "/create"},
		{"form-editors-edit", base + "/1/edit"},
	} {
		t.Run(v.name, func(t *testing.T) {
			a := parityEditorAdmin(t, db)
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

// storedEditor is row 1's values as the Laravel test records them (the decimals as text).
func storedEditor(t *testing.T, db *sql.DB) any {
	t.Helper()
	var name, body, notes, placeLat, placeLng, pickupLat, pickupLng sql.NullString
	err := db.QueryRow(`SELECT name, body, notes, place_lat, place_lng, CAST(pickup_lat AS TEXT), CAST(pickup_lng AS TEXT)
		FROM parity_editors WHERE id = 1`).Scan(&name, &body, &notes, &placeLat, &placeLng, &pickupLat, &pickupLng)
	if err != nil {
		t.Fatal(err)
	}
	str := func(s sql.NullString) any {
		if !s.Valid {
			return nil
		}
		return s.String
	}
	b, _ := json.Marshal(map[string]any{
		"name": str(name), "body": str(body), "notes": str(notes), "place_lat": str(placeLat),
		"place_lng": str(placeLng), "pickup_lat": str(pickupLat), "pickup_lng": str(pickupLng),
	})
	return decodeNumbers(t, b)
}

// Each answer Laravel recorded is replayed in order on the same row: an image is issued (the
// session then holds its id), the same payload is PUT to row 1, and the status, a 422's errors
// and the row afterwards must be Laravel's.
func TestParityEditorValidationWithLaravel(t *testing.T) {
	var answers []struct {
		Label   string          `json:"label"`
		Payload json.RawMessage `json:"payload"`
		Status  int             `json:"status"`
		Errors  json.RawMessage `json:"errors"`
		Stored  json.RawMessage `json:"stored"`
	}
	if err := json.Unmarshal(readLaravelFixture(t, "validate-editors"), &answers); err != nil {
		t.Fatal(err)
	}
	if len(answers) == 0 {
		t.Fatal("no answers")
	}
	db := openParityEditorDB(t)
	a := parityEditorAdmin(t, db)
	first := httptest.NewRecorder()
	a.ServeHTTP(first, httptest.NewRequest("GET", "/admin/parity-editors", nil))
	c := &resourceClient{a: a, cookies: first.Result().Cookies()}
	for _, ans := range answers {
		img := c.send("GET", "/admin/_brume/captcha", "")
		if img.Code != 200 {
			t.Fatalf("%s: captcha image %d %s", ans.Label, img.Code, img.Body)
		}
		c.keep(img)
		w := c.send("PUT", "/admin/parity-editors/1", `{"values":`+string(ans.Payload)+`}`)
		c.keep(w)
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
		for _, d := range jsonDiff(ans.Label+" stored", decodeNumbers(t, ans.Stored), storedEditor(t, db)) {
			t.Error(d)
		}
	}
}

// keep replaces the client's cookies with the ones w sets (the session that now holds the
// captcha id, or no longer does).
func (c *resourceClient) keep(w *httptest.ResponseRecorder) {
	for _, set := range w.Result().Cookies() {
		replaced := false
		for i, ck := range c.cookies {
			if ck.Name == set.Name {
				c.cookies[i], replaced = set, true
			}
		}
		if !replaced {
			c.cookies = append(c.cookies, set)
		}
	}
}
