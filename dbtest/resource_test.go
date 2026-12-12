package dbtest

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// itemsResource is a Resource over the items table. Saving stamps created_at on a new record;
// savedErr, when set, makes Saved fail after the row was written.
type itemsResource struct {
	src      *sqlsource.Source
	savedErr error
}

func (i *itemsResource) Source(*http.Request) source.DataSource { return i.src }

func (i *itemsResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("name", "Name")
	g.Deletable()
	return nil
}

func (i *itemsResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("name", "Name").Required().MaxLength(50)
	f.Text("code", "Code")
	f.Number("amount", "Amount").Min(0)
	f.Saving(func(_ context.Context, rec source.Record, _ map[string]any) (*page.Feedback, error) {
		if f.Record() == nil {
			rec["created_at"] = "2026-12-12 10:00:00"
			rec["tenant"] = 1
		}
		return nil, nil
	})
	f.Saved(func(context.Context, source.Record) (*page.Feedback, error) { return nil, i.savedErr })
	return nil
}

// resourceClient serves an Admin with res at /items and sends requests with its session and
// XSRF token.
type resourceClient struct {
	a       *brume.Admin
	cookies []*http.Cookie
}

func newResourceClient(t *testing.T, res brume.Resource) *resourceClient {
	t.Helper()
	a, err := brume.New(brume.Config{
		Secret:      []byte("resource-test-secret-0123456789abcd"),
		LoginURL:    "/login",
		CurrentUser: func(*http.Request) (auth.User, bool) { return parityUser{super: true}, true },
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Resource("items", "項目", res, brume.PermissionKey("items"))
	first := httptest.NewRecorder()
	a.ServeHTTP(first, httptest.NewRequest("GET", "/admin/items", nil))
	return &resourceClient{a: a, cookies: first.Result().Cookies()}
}

func (c *resourceClient) send(method, target, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	for _, ck := range c.cookies {
		r.AddCookie(ck)
		if ck.Name == "XSRF-TOKEN" {
			r.Header.Set("X-XSRF-TOKEN", ck.Value)
		}
	}
	r.Header.Set("X-Brume-Form", "1")
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	c.a.ServeHTTP(w, r)
	return w
}

func itemRow(t *testing.T, db *sql.DB, d sqlsource.Dialect, id int) (name, code string, amount int, createdAt string, found bool) {
	t.Helper()
	q := "SELECT name, COALESCE(code, ''), COALESCE(amount, 0), created_at FROM items WHERE id = ?"
	if d == sqlsource.Postgres {
		q = strings.Replace(q, "?", "$1", 1)
	}
	var ts any
	err := db.QueryRow(q, id).Scan(&name, &code, &amount, &ts)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", 0, "", false
	}
	if err != nil {
		t.Fatalf("read item %d: %v", id, err)
	}
	switch v := ts.(type) {
	case []byte:
		createdAt = string(v)
	case string:
		createdAt = v
	default:
		if v != nil {
			createdAt = "set"
		}
	}
	return name, code, amount, createdAt, true
}

// A form saved through Admin.Resource reaches the database and reads back on the edit form; the
// list's delete action removes it.
func TestResourceCreateUpdateRoundTrip(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		c := newResourceClient(t, &itemsResource{src: sqlsource.New(db, d, "items")})

		w := c.send("POST", "/admin/items", `{"values":{"name":"  alpha ","code":"A-1","amount":7},"after":"list"}`)
		if w.Code != 200 {
			t.Fatalf("store: %d %s", w.Code, w.Body)
		}
		body := decodeNumbers(t, w.Body.Bytes())
		contract.Assert(t, body, "FormSubmitResponse")
		if body.(map[string]any)["id"] == nil {
			t.Fatalf("store body %v", body)
		}
		name, code, amount, createdAt, found := itemRow(t, db, d, 1)
		if !found || name != "alpha" || code != "A-1" || amount != 7 || createdAt == "" {
			t.Errorf("stored %q %q %d %q %v", name, code, amount, createdAt, found)
		}

		w = c.send("GET", "/admin/items/1/edit", "")
		if w.Code != 200 {
			t.Fatalf("edit: %d %s", w.Code, w.Body)
		}
		env := decodeNumbers(t, w.Body.Bytes())
		contract.Assert(t, env, "PageEnvelope")
		values := env.(map[string]any)["page"].(map[string]any)["values"].(map[string]any)
		if values["name"] != "alpha" || values["code"] != "A-1" {
			t.Errorf("edit values %v", values)
		}

		w = c.send("PUT", "/admin/items/1", `{"values":{"name":"beta","amount":9}}`)
		if w.Code != 200 {
			t.Fatalf("update: %d %s", w.Code, w.Body)
		}
		contract.Assert(t, decodeNumbers(t, w.Body.Bytes()), "FormSubmitResponse")
		if name, code, amount, _, _ := itemRow(t, db, d, 1); name != "beta" || code != "A-1" || amount != 9 {
			t.Errorf("updated %q %q %d", name, code, amount)
		}

		w = c.send("POST", "/admin/items/_brume/actions/delete", `{"target":"row","ids":[1]}`)
		if w.Code != 200 {
			t.Fatalf("delete: %d %s", w.Code, w.Body)
		}
		contract.Assert(t, decodeNumbers(t, w.Body.Bytes()), "ActionResponse")
		if _, _, _, _, found := itemRow(t, db, d, 1); found {
			t.Error("deleted row still there")
		}
	})
}

// A Saved hook failing after the row was written rolls the whole save back (Review Focus 5): a
// 500 leaves no new row, a ValidationError is a 422 and the update is undone.
func TestSaveRollsBackOnHookError(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		seed(t, db, d, item{name: "alpha", code: "A-1", amount: 1, tenant: 1})
		res := &itemsResource{src: sqlsource.New(db, d, "items")}
		c := newResourceClient(t, res)

		res.savedErr = errors.New("boom")
		w := c.send("POST", "/admin/items", `{"values":{"name":"bravo"}}`)
		if w.Code != 500 {
			t.Fatalf("store: %d %s", w.Code, w.Body)
		}
		contract.Assert(t, decodeNumbers(t, w.Body.Bytes()), "ErrorResponse")
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM items").Scan(&n); err != nil || n != 1 {
			t.Errorf("rows after a failed store: %d, %v", n, err)
		}

		res.savedErr = page.Invalid("name", "名稱已被使用")
		w = c.send("PUT", "/admin/items/1", `{"values":{"name":"charlie","amount":5}}`)
		if w.Code != 422 {
			t.Fatalf("update: %d %s", w.Code, w.Body)
		}
		body := decodeNumbers(t, w.Body.Bytes())
		contract.Assert(t, body, "ErrorResponse")
		if body.(map[string]any)["message"] != "名稱已被使用" {
			t.Errorf("422 body %v", body)
		}
		if name, _, amount, _, _ := itemRow(t, db, d, 1); name != "alpha" || amount != 1 {
			t.Errorf("row after a refused update: %q %d", name, amount)
		}

		// The connection is usable again (the transaction was closed).
		res.savedErr = nil
		if w := c.send("PUT", "/admin/items/1", `{"values":{"name":"delta"}}`); w.Code != 200 {
			t.Errorf("later update: %d %s", w.Code, w.Body)
		}
	})
}

// actionItems is itemsResource whose list has a row action "rename" with a one-field form: the
// handler writes the new name, then answers what result returns.
type actionItems struct {
	*itemsResource
	result func() (*page.Feedback, error)
}

func (a *actionItems) Grid(r *http.Request, g *grid.Grid) error {
	g.RowAction("rename", "Rename").
		Form(func(f *form.Form) { f.Text("name", "Name").Required() }, "", "").
		Handle(func(ctx context.Context, c *grid.ActionCall) (*page.Feedback, error) {
			if err := a.src.Update(ctx, c.Keys[0], source.Record{"name": c.Input["name"]}); err != nil {
				return nil, err
			}
			return a.result()
		})
	return a.itemsResource.Grid(r, g)
}

// A handler's ValidationError (or any error) after it wrote rolls the write back; its Feedback
// commits it (B§5.1).
func TestHandlerValidationErrorRollsBack(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		seed(t, db, d, item{name: "alpha", code: "A-1", amount: 1, tenant: 1})
		res := &actionItems{itemsResource: &itemsResource{src: sqlsource.New(db, d, "items")}}
		c := newResourceClient(t, res)
		rename := `{"target":"row","ids":[1],"input":{"name":"bravo"}}`

		res.result = func() (*page.Feedback, error) { return nil, page.Invalid("name", "庫存不足") }
		w := c.send("POST", "/admin/items/_brume/actions/rename", rename)
		body := decodeNumbers(t, w.Body.Bytes())
		contract.Assert(t, body, "ErrorResponse")
		if w.Code != 422 || body.(map[string]any)["message"] != "庫存不足" {
			t.Fatalf("422: %d %s", w.Code, w.Body)
		}
		if name, _, _, _, _ := itemRow(t, db, d, 1); name != "alpha" {
			t.Errorf("after a refusal the name is %q", name)
		}

		res.result = func() (*page.Feedback, error) { return nil, errors.New("boom") }
		if w := c.send("POST", "/admin/items/_brume/actions/rename", rename); w.Code != 500 {
			t.Fatalf("500: %d %s", w.Code, w.Body)
		}
		if name, _, _, _, _ := itemRow(t, db, d, 1); name != "alpha" {
			t.Errorf("after an error the name is %q", name)
		}

		res.result = func() (*page.Feedback, error) { return page.Toast("success", "已改名"), nil }
		w = c.send("POST", "/admin/items/_brume/actions/rename", rename)
		if w.Code != 200 {
			t.Fatalf("200: %d %s", w.Code, w.Body)
		}
		contract.Assert(t, decodeNumbers(t, w.Body.Bytes()), "ActionResponse")
		if name, _, _, _, _ := itemRow(t, db, d, 1); name != "bravo" {
			t.Errorf("after a Feedback the name is %q", name)
		}
	})
}
