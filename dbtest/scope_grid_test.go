package dbtest

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// Admin.Grid over a real sqlsource with Scope(tenant = 1): every endpoint looks rows up through
// the scope, so a tenant-2 id is not found by an action or a cell edit, and a selected export
// leaves it out.
func TestGridScopeEndToEnd(t *testing.T) {
	db := Open(t, sqlsource.SQLite)
	seed(t, db, sqlsource.SQLite,
		item{name: "alpha-t1", tenant: 1}, item{name: "bravo-t2", tenant: 2}, item{name: "charlie-t1", tenant: 1})
	src := sqlsource.New(db, sqlsource.SQLite, "items", sqlsource.Scope(tenantScope))
	ran := false
	a, err := brume.New(brume.Config{
		Secret:      []byte("scope-test-secret-0123456789abcdef"),
		LoginURL:    "/login",
		CurrentUser: func(*http.Request) (auth.User, bool) { return parityUser{super: true}, true },
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Grid("items", "Items", func(r *http.Request, g *grid.Grid) error {
		g.Source(src).Exportable("")
		g.Column("name", "Name").Editable(grid.TextEditor(0))
		g.RowAction("touch", "Touch").Handle(func(context.Context, *grid.ActionCall) (*grid.Feedback, error) {
			ran = true
			return nil, nil
		})
		return nil
	})

	first := httptest.NewRecorder()
	a.ServeHTTP(first, httptest.NewRequest("GET", "/admin/items", nil))
	send := func(method, target, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		for _, c := range first.Result().Cookies() {
			r.AddCookie(c)
			if c.Name == "XSRF-TOKEN" {
				r.Header.Set("X-XSRF-TOKEN", c.Value)
			}
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}

	w := send("POST", "/admin/items/_brume/actions/touch", `{"target":"row","ids":[2]}`)
	if w.Code != 404 || ran {
		t.Errorf("action on tenant 2: %d %s (ran %v)", w.Code, w.Body, ran)
	}
	contract.Assert(t, decodeNumbers(t, w.Body.Bytes()), "ErrorResponse")
	if w := send("POST", "/admin/items/_brume/actions/touch", `{"target":"row","ids":[1]}`); w.Code != 200 || !ran {
		t.Errorf("action on tenant 1: %d %s", w.Code, w.Body)
	}

	w = send("PATCH", "/admin/items/_brume/cells/2", `{"column":"name","value":"hacked"}`)
	if w.Code != 404 {
		t.Errorf("cell on tenant 2: %d %s", w.Code, w.Body)
	}
	contract.Assert(t, decodeNumbers(t, w.Body.Bytes()), "ErrorResponse")
	var name string
	if err := db.QueryRow("SELECT name FROM items WHERE id = 2").Scan(&name); err != nil || name != "bravo-t2" {
		t.Errorf("tenant-2 row name %q, %v; want untouched", name, err)
	}

	w = send("GET", "/admin/items/_brume/export?export_scope=selected&ids[]=1&ids[]=2&ids[]=3", "")
	if w.Code != 200 {
		t.Fatalf("export: %d %s", w.Code, w.Body)
	}
	sheet := sheetXML(t, w.Body.Bytes())
	if !strings.Contains(sheet, "alpha-t1") || !strings.Contains(sheet, "charlie-t1") || strings.Contains(sheet, "bravo-t2") {
		t.Errorf("selected export sheet: %s", sheet)
	}
}

// sheetXML is the first worksheet of an xlsx file.
func sheetXML(t *testing.T, b []byte) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open("xl/worksheets/sheet1.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
