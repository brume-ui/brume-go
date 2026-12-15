package dbtest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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

// The relation parity test declares GoParityRelationResource of brume-laravel's
// tests/Feature/GoParity/GoParityRelationTest.php (a BelongsTo picker, a pivot picker with an
// order column and a required extra behind a showWhen, a direct picker, a JSON picker with a
// switch extra and a relation repeater with an order column and distinct titles) through
// Admin.Resource over the same rows, compares its create and edit pages with the envelopes Laravel
// wrote (testdata/laravel/form-relations-*.json), its options endpoint with Laravel's answers
// (options-relations.json), and replays Laravel's saves (validate-relations.json): the status, a
// 422's errors and every row of every table afterwards. See the README there. Nothing is masked
// beyond the form masking: Go answers every case as Laravel does (ruling T7-a).
//
// Two documented differences are not exercised here, and Go-only tests cover them: G5b-R5 (a NOT
// NULL foreign key cleared; owner_id is nullable, so "clear owner" agrees) and G5b-R6 (mixed
// connections; every store here uses the Resource's database).

// parityRelationResource is GoParityRelationResource.
type parityRelationResource struct{ db *sql.DB }

func (p parityRelationResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(p.db, sqlsource.SQLite, "parity_relations")
}

func (parityRelationResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("name", "名稱").Primary()
	return nil
}

func (p parityRelationResource) Form(_ *http.Request, f *form.Form) error {
	products := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) {
		return sqlsource.New(p.db, sqlsource.SQLite, "parity_relation_products",
			sqlsource.Scope(func(s *sqlsource.Select) { s.Where("active = 1") })), nil
	}, "name").Search("name", "sku").Column("sku", "貨號")
	members := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) {
		return sqlsource.New(p.db, sqlsource.SQLite, "parity_relation_members"), nil
	}, "name").Column("code", "代碼")

	f.Text("name", "名稱").Required()
	f.Switch("is_bundle", "組合商品").Default(false)
	f.RelationPicker("owner", "負責商品", products).Multiple(false).BelongsTo("owner_id")
	f.RelationPicker("components", "組合內容", products).
		Pivot(sqlsource.Pivot(p.db, sqlsource.SQLite, "parity_relation_components", "relation_id", "product_id")).
		OrderColumn("position").
		ShowWhen(form.Eq(form.Root("is_bundle"), true)).
		Extra(func(e *form.Form) { e.Number("quantity", "數量").Min(1).Required() })
	f.RelationPicker("members", "成員", members).
		Direct(sqlsource.Direct(p.db, sqlsource.SQLite, "parity_relation_members", "relation_id"))
	f.RelationPicker("picks", "精選", products).Extra(func(e *form.Form) { e.Switch("featured", "主打") })
	f.Repeater("items", "明細", func(r *form.Form) {
		r.Text("title", "標題").Required().MaxLength(50)
	}).HasMany(sqlsource.HasMany(p.db, sqlsource.SQLite, "parity_relation_items", "relation_id")).
		OrderColumn("position").Distinct("title")
	return nil
}

// openParityRelationDB holds the rows GoParityRelationTest.php seeds, in the tables Laravel's
// schema builder creates on SQLite.
func openParityRelationDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	for _, s := range []string{
		`CREATE TABLE parity_relation_products (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL,
			name VARCHAR NOT NULL, sku VARCHAR NOT NULL, active TINYINT(1) NOT NULL DEFAULT '1')`,
		`CREATE TABLE parity_relations (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, name VARCHAR NOT NULL,
			is_bundle TINYINT(1) NOT NULL DEFAULT '0', owner_id INTEGER, picks TEXT)`,
		`CREATE TABLE parity_relation_components (relation_id INTEGER NOT NULL, product_id INTEGER NOT NULL,
			quantity INTEGER NOT NULL DEFAULT '1', position INTEGER NOT NULL DEFAULT '0', note VARCHAR,
			PRIMARY KEY (relation_id, product_id))`,
		`CREATE TABLE parity_relation_members (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL,
			name VARCHAR NOT NULL, code VARCHAR NOT NULL, relation_id INTEGER)`,
		`CREATE TABLE parity_relation_items (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL,
			relation_id INTEGER NOT NULL, title VARCHAR NOT NULL, position INTEGER NOT NULL DEFAULT '0')`,
		`INSERT INTO parity_relation_products (name, sku, active) VALUES
			('Alpha', 'A-001', 1), ('Beta', 'B-002', 1), ('Gamma', 'G-003', 1), ('Delta', 'D-004', 1),
			('Epsilon', 'E-005', 0)`,
		`INSERT INTO parity_relations (name, is_bundle, owner_id, picks) VALUES
			('Bundle', 1, 1, '[{"id":"3","featured":true}]'), ('Second', 0, NULL, NULL)`,
		`INSERT INTO parity_relation_components (relation_id, product_id, quantity, position, note) VALUES
			(1, 2, 2, 0, '禮盒'), (1, 1, 1, 1, NULL)`,
		`INSERT INTO parity_relation_members (name, code, relation_id) VALUES
			('Ann', 'M-1', 1), ('Ben', 'M-2', 1), ('Cid', 'M-3', 2), ('Dee', 'M-4', NULL)`,
		`INSERT INTO parity_relation_items (relation_id, title, position) VALUES
			(1, 'Lid', 0), (1, 'Base', 1), (2, 'Other', 0)`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func parityRelationAdmin(t *testing.T, db *sql.DB) *brume.Admin {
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
	a.Resource("parity-relations", "關聯", parityRelationResource{db: db}, brume.PermissionKey("parity-relations"))
	return a
}

// storedRelations is every row of the root table and each child table, ordered as the Laravel
// test reads them, `picks` decoded; it goes through JSON so its numbers compare as Laravel's do.
func storedRelations(t *testing.T, db *sql.DB) any {
	t.Helper()
	rows := func(query string) []map[string]any {
		rs, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Close()
		cols, err := rs.Columns()
		if err != nil {
			t.Fatal(err)
		}
		out := []map[string]any{}
		for rs.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rs.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			row := map[string]any{}
			for i, c := range cols {
				if b, ok := vals[i].([]byte); ok {
					vals[i] = string(b)
				}
				row[c] = vals[i]
			}
			out = append(out, row)
		}
		if err := rs.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	relations := rows("SELECT id, name, is_bundle, owner_id, picks FROM parity_relations ORDER BY id")
	for _, r := range relations {
		if s, ok := r["picks"].(string); ok {
			r["picks"] = json.RawMessage(s)
		}
	}
	b, err := json.Marshal(map[string]any{
		"relations":  relations,
		"components": rows("SELECT relation_id, product_id, quantity, position, note FROM parity_relation_components ORDER BY relation_id, position, product_id"),
		"members":    rows("SELECT id, name, code, relation_id FROM parity_relation_members ORDER BY id"),
		"items":      rows("SELECT id, relation_id, title, position FROM parity_relation_items ORDER BY id"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return decodeNumbers(t, b)
}

func TestParityRelationsWithLaravel(t *testing.T) {
	const base = "/admin/parity-relations"
	for _, v := range []struct{ name, uri string }{
		{"form-relations-create", base + "/create"},
		{"form-relations-edit", base + "/1/edit"},
	} {
		t.Run(v.name, func(t *testing.T) {
			a := parityRelationAdmin(t, openParityRelationDB(t))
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

	// The options endpoint: a picker search page with columns, and lookups answering the stored
	// extras as authority. The request URIs are Laravel's, which are Go's.
	t.Run("options-relations", func(t *testing.T) {
		var answers []struct {
			Label  string          `json:"label"`
			URI    string          `json:"uri"`
			Status int             `json:"status"`
			Body   json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal(readLaravelFixture(t, "options-relations"), &answers); err != nil {
			t.Fatal(err)
		}
		if len(answers) == 0 {
			t.Fatal("no answers")
		}
		a := parityRelationAdmin(t, openParityRelationDB(t))
		for _, ans := range answers {
			r := httptest.NewRequest("GET", ans.URI, nil)
			r.Header.Set("Accept", "application/json")
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code != ans.Status {
				t.Errorf("%s: status %d, want %d: %.300s", ans.Label, w.Code, ans.Status, w.Body)
				continue
			}
			got := decodeNumbers(t, w.Body.Bytes())
			contract.Assert(t, got, "PickerSearchResponse")
			for _, d := range jsonDiff(ans.Label, decodeNumbers(t, ans.Body), got) {
				t.Error(d)
			}
		}
	})

	// Each save Laravel recorded is replayed in order on one copy of the rows (after the case's
	// `before` SQL, if any): the same payload sent the same way must give the same status, a 422 the same errors, and every table
	// afterwards must hold Laravel's rows.
	t.Run("validate-relations", func(t *testing.T) {
		var answers []struct {
			Label   string          `json:"label"`
			Before  *string         `json:"before"`
			Method  string          `json:"method"`
			URI     string          `json:"uri"`
			Payload json.RawMessage `json:"payload"`
			Status  int             `json:"status"`
			Errors  json.RawMessage `json:"errors"`
			Stored  json.RawMessage `json:"stored"`
		}
		if err := json.Unmarshal(readLaravelFixture(t, "validate-relations"), &answers); err != nil {
			t.Fatal(err)
		}
		if len(answers) == 0 {
			t.Fatal("no answers")
		}
		db := openParityRelationDB(t)
		a := parityRelationAdmin(t, db)
		first := httptest.NewRecorder()
		a.ServeHTTP(first, httptest.NewRequest("GET", base, nil))
		c := &resourceClient{a: a, cookies: first.Result().Cookies()}
		for _, ans := range answers {
			if ans.Before != nil {
				if _, err := db.Exec(*ans.Before); err != nil {
					t.Fatal(err)
				}
			}
			w := c.send(ans.Method, ans.URI, `{"values":`+string(ans.Payload)+`}`)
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
			for _, d := range jsonDiff(ans.Label+" stored", decodeNumbers(t, ans.Stored), storedRelations(t, db)) {
				t.Error(d)
			}
		}
	})
}
