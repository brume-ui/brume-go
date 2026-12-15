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

// The ordering parity test declares GoParitySortedResource and GoParityTreeResource of
// brume-laravel's tests/Feature/GoParity/GoParityOrderingTest.php (an Orderable list, 3 a page,
// and a TreeView with MaxDepth 3 and roots stored as 0, an orphan and a row at level 4) through
// Admin.Resource over the same rows, compares their lists (as the admin and as a view-only user),
// the 新增子項 create dialog and the 調整順序 items with the envelopes Laravel wrote
// (testdata/laravel/ordering-*.json, form-tree-create-child.json, reorder-items.json), and replays
// Laravel's reorder requests (validate-reorder.json): the status, the body and the grid's rows
// afterwards. See the README there.

// paritySortedResource is GoParitySortedResource.
type paritySortedResource struct{ db *sql.DB }

func (p paritySortedResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(p.db, sqlsource.SQLite, "parity_sorted")
}

func (paritySortedResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Deletable()
	g.Column("name", "名稱").Primary()
	g.Column("sort", "排序")
	g.Orderable("sort", false).PerPage(3)
	return nil
}

func (paritySortedResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("name", "名稱").Required()
	return nil
}

// parityTreeResource is GoParityTreeResource.
type parityTreeResource struct{ db *sql.DB }

func (p parityTreeResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(p.db, sqlsource.SQLite, "parity_tree")
}

func (parityTreeResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Deletable()
	g.Column("name", "名稱").Primary()
	g.TreeView("parent_id", "position", grid.TreeOptions{MaxDepth: 3, Root: 0})
	return nil
}

func (parityTreeResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("name", "名稱").Required()
	f.Select("parent_id", "上層").Options(
		form.Option{Value: "0", Label: "（頂層）"}, form.Option{Value: "1", Label: "Root A"},
		form.Option{Value: "2", Label: "Root B"}, form.Option{Value: "3", Label: "A1"},
		form.Option{Value: "4", Label: "A2"}, form.Option{Value: "5", Label: "A1a"},
		form.Option{Value: "6", Label: "Deep"}, form.Option{Value: "7", Label: "Orphan"},
		form.Option{Value: "8", Label: "B1"},
	)
	return nil
}

// openParityOrderingDB holds the rows GoParityOrderingTest.php seeds, in the tables Laravel's
// schema builder creates on SQLite.
func openParityOrderingDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	for _, s := range []string{
		`CREATE TABLE parity_sorted (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, name VARCHAR NOT NULL, sort INTEGER)`,
		`CREATE TABLE parity_tree (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, name VARCHAR NOT NULL,
			parent_id INTEGER NOT NULL DEFAULT '0', position INTEGER)`,
		`INSERT INTO parity_sorted (name, sort) VALUES
			('Alpha', 3), ('Beta', 1), ('Gamma', NULL), ('Delta', 2), ('Epsilon', 5), ('Zeta', NULL), ('Eta', 4)`,
		`INSERT INTO parity_tree (name, parent_id, position) VALUES
			('Root A', 0, 1), ('Root B', 0, 2), ('A1', 1, 1), ('A2', 1, 2), ('A1a', 3, 1), ('Deep', 5, 1),
			('Orphan', 99, 3), ('B1', 2, NULL)`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func parityOrderingAdmin(t *testing.T, db *sql.DB, abilities []string) *brume.Admin {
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
	a.Resource("parity-sorted", "排序", paritySortedResource{db: db}, brume.PermissionKey("parity-sorted"))
	a.Resource("parity-tree", "分類樹", parityTreeResource{db: db}, brume.PermissionKey("parity-tree"))
	return a
}

// storedOrdering is the grid's rows by id, as the Laravel test reads them.
func storedOrdering(t *testing.T, db *sql.DB, which string) any {
	t.Helper()
	q := "SELECT id, sort FROM parity_sorted ORDER BY id"
	if which == "tree" {
		q = "SELECT id, parent_id, position FROM parity_tree ORDER BY id"
	}
	rs, err := db.Query(q)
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
			row[c] = vals[i]
		}
		out = append(out, row)
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return decodeNumbers(t, b)
}

func TestParityOrderingWithLaravel(t *testing.T) {
	const sorted, tree = "/admin/parity-sorted", "/admin/parity-tree"
	for _, v := range []struct {
		name, uri, base string
		abilities       []string // nil: every ability
	}{
		{"ordering-list", sorted, sorted, nil},
		{"ordering-list-readonly", sorted, sorted, []string{"view"}},
		{"ordering-tree", tree, tree, nil},
		{"ordering-tree-readonly", tree, tree, []string{"view"}},
	} {
		t.Run(v.name, func(t *testing.T) {
			a := parityOrderingAdmin(t, openParityOrderingDB(t), v.abilities)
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
			for _, d := range jsonDiff("$", maskFormEnvelope(want, v.base), maskFormEnvelope(got, v.base)) {
				t.Error(d)
			}
		})
	}

	// 新增子項 opens the create form as a dialog with ?_brume_parent: the parent select starts at
	// row 3.
	t.Run("form-tree-create-child", func(t *testing.T) {
		a := parityOrderingAdmin(t, openParityOrderingDB(t), nil)
		r := httptest.NewRequest("GET", tree+"/create?_brume_parent=3", nil)
		r.Header.Set("X-Brume-Form", "1")
		r.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("GET create: %d %s", w.Code, w.Body)
		}
		got := decodeNumbers(t, w.Body.Bytes())
		contract.Assert(t, got, "PageEnvelope")
		want := decodeNumbers(t, readLaravelFixture(t, "form-tree-create-child"))
		for _, d := range jsonDiff("$", maskFormEnvelope(want, tree), maskFormEnvelope(got, tree)) {
			t.Error(d)
		}
	})

	// The 調整順序 dialog's rows: the list's order, NULLs last.
	t.Run("reorder-items", func(t *testing.T) {
		a := parityOrderingAdmin(t, openParityOrderingDB(t), nil)
		r := httptest.NewRequest("GET", sorted+"/_brume/reorder", nil)
		r.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("GET reorder: %d %s", w.Code, w.Body)
		}
		got := decodeNumbers(t, w.Body.Bytes())
		contract.Assert(t, got, "ReorderItemsResponse")
		for _, d := range jsonDiff("$", decodeNumbers(t, readLaravelFixture(t, "reorder-items")), got) {
			t.Error(d)
		}
	})

	// Each reorder Laravel recorded is replayed in order on one copy of the rows: the same body
	// must give the same status and answer, and the grid's rows afterwards must be Laravel's.
	t.Run("validate-reorder", func(t *testing.T) {
		var answers []struct {
			Label   string          `json:"label"`
			Grid    string          `json:"grid"`
			Payload json.RawMessage `json:"payload"`
			Status  int             `json:"status"`
			Body    json.RawMessage `json:"body"`
			Stored  json.RawMessage `json:"stored"`
		}
		if err := json.Unmarshal(readLaravelFixture(t, "validate-reorder"), &answers); err != nil {
			t.Fatal(err)
		}
		if len(answers) == 0 {
			t.Fatal("no answers")
		}
		db := openParityOrderingDB(t)
		a := parityOrderingAdmin(t, db, nil)
		first := httptest.NewRecorder()
		a.ServeHTTP(first, httptest.NewRequest("GET", sorted, nil))
		cookies := first.Result().Cookies()
		for _, ans := range answers {
			uri := sorted + "/_brume/reorder"
			if ans.Grid == "tree" {
				uri = tree + "/_brume/reorder"
			}
			r := httptest.NewRequest("POST", uri, strings.NewReader(string(ans.Payload)))
			for _, ck := range cookies {
				r.AddCookie(ck)
				if ck.Name == "XSRF-TOKEN" {
					r.Header.Set("X-XSRF-TOKEN", ck.Value)
				}
			}
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json")
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code != ans.Status {
				t.Errorf("%s: status %d, want %d: %.300s", ans.Label, w.Code, ans.Status, w.Body)
			} else {
				got := decodeNumbers(t, w.Body.Bytes())
				if w.Code == 200 {
					contract.Assert(t, got, "ReorderResponse")
				} else {
					contract.Assert(t, got, "ErrorResponse")
				}
				for _, d := range jsonDiff(ans.Label, decodeNumbers(t, ans.Body), got) {
					t.Error(d)
				}
			}
			for _, d := range jsonDiff(ans.Label+" stored", decodeNumbers(t, ans.Stored), storedOrdering(t, db, ans.Grid)) {
				t.Error(d)
			}
		}
	})
}
