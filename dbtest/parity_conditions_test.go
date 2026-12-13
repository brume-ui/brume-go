package dbtest

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// The chained-condition parity test declares GoParityChainResource of brume-laravel's
// tests/Feature/GoParity/GoParityFieldTest.php (conditions behind conditions and a remote select)
// and replays its answers to partial payloads (testdata/laravel/validate-conditions.json): the
// status, a 422's errors, and the row's values after each request.

// parityChainResource is GoParityChainResource.
type parityChainResource struct{ db *sql.DB }

func (p parityChainResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(p.db, sqlsource.SQLite, "parity_chains")
}

func (parityChainResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("name", "名稱").Primary()
	return nil
}

func (p parityChainResource) Form(_ *http.Request, f *form.Form) error {
	customers := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) {
		return sqlsource.New(p.db, sqlsource.SQLite, "parity_customers"), nil
	}, "name")
	f.Text("name", "名稱").Required()
	f.Switch("x", "開關").Default(false)
	f.Select("c", "類別").Options(form.Option{Value: "a", Label: "甲"}, form.Option{Value: "b", Label: "乙"}).
		ShowWhen(form.Eq(form.Root("x"), true))
	f.Text("note", "備註").Required().ShowWhen(form.Eq(form.Root("c"), "b"))
	f.Select("customer_id", "客戶").Remote(customers, nil).ShowWhen(form.Empty(form.Root("c")))
	f.Select("kind", "種類").Required().Options(form.Option{Value: "p", Label: "個人"}, form.Option{Value: "q", Label: "公司"}).
		ShowWhen(form.Eq(form.Root("x"), true))
	f.Text("tax", "統編").MaxLength(3).ShowWhen(form.Eq(form.Root("kind"), "q"))
	return nil
}

func openParityChainDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	for _, s := range []string{
		`CREATE TABLE parity_customers (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, created_at TIMESTAMP, updated_at TIMESTAMP)`,
		`INSERT INTO parity_customers (name) VALUES ('Ann'), ('Bob')`,
		`CREATE TABLE parity_chains (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, x BOOLEAN NOT NULL DEFAULT 0, c TEXT,
			note TEXT, customer_id TEXT, kind TEXT, tax TEXT, created_at TIMESTAMP, updated_at TIMESTAMP)`,
		`INSERT INTO parity_chains (name, x, c, note, customer_id, kind, tax, created_at, updated_at) VALUES
			('Alpha', 0, 'b', 'n', '1', 'p', NULL, '2026-11-01 10:00:00', '2026-11-01 10:00:00')`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// storedChain is row 1's values as the Laravel test records them.
func storedChain(t *testing.T, db *sql.DB) any {
	t.Helper()
	var x int64
	var c, note, customer, kind, tax sql.NullString
	err := db.QueryRow(`SELECT CAST(x AS INTEGER), c, note, customer_id, kind, tax FROM parity_chains WHERE id = 1`).
		Scan(&x, &c, &note, &customer, &kind, &tax)
	if err != nil {
		t.Fatal(err)
	}
	str := func(s sql.NullString) any {
		if !s.Valid {
			return nil
		}
		return s.String
	}
	b, _ := json.Marshal(map[string]any{"x": x, "c": str(c), "note": str(note), "customer_id": str(customer), "kind": str(kind), "tax": str(tax)})
	return decodeNumbers(t, b)
}

func TestParityChainedConditionsWithLaravel(t *testing.T) {
	var answers []struct {
		Label   string          `json:"label"`
		Payload json.RawMessage `json:"payload"`
		Status  int             `json:"status"`
		Errors  json.RawMessage `json:"errors"`
		Stored  json.RawMessage `json:"stored"`
	}
	if err := json.Unmarshal(readLaravelFixture(t, "validate-conditions"), &answers); err != nil {
		t.Fatal(err)
	}
	if len(answers) == 0 {
		t.Fatal("no answers")
	}
	db := openParityChainDB(t)
	a := parityFieldAdmin(t, openParityFieldDB(t))
	a.Resource("parity-chains", "條件", parityChainResource{db: db})
	first := httptest.NewRecorder()
	a.ServeHTTP(first, httptest.NewRequest("GET", "/admin/parity-chains", nil))
	c := &resourceClient{a: a, cookies: first.Result().Cookies()}
	for _, ans := range answers {
		w := c.send("PUT", "/admin/parity-chains/1", `{"values":`+string(ans.Payload)+`}`)
		if w.Code != ans.Status {
			t.Errorf("%s: status %d, want %d: %s", ans.Label, w.Code, ans.Status, w.Body)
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
		for _, d := range jsonDiff(ans.Label+" stored", decodeNumbers(t, ans.Stored), storedChain(t, db)) {
			t.Error(d)
		}
	}
}
