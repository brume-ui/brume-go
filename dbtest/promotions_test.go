package dbtest

import (
	"context"
	"database/sql"
	"encoding/json"
	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

type promotionResource struct{ src source.DataSource }

func (p promotionResource) Source(*http.Request) source.DataSource { return p.src }
func (p promotionResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("amount", "Amount")
	return nil
}
func (p promotionResource) Form(_ *http.Request, f *form.Form) error {
	f.Number("amount", "Amount")
	f.Text("note", "Note").Required().EnableWhen(form.Gte(form.Root("amount"), 2))
	return nil
}

func TestPromotionWrites(t *testing.T) {
	var cases []struct {
		Values map[string]any
		Status int
		Stored string
	}
	data, err := os.ReadFile("../form/testdata/promotion-writes.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE products(id INTEGER PRIMARY KEY,amount INTEGER,note TEXT)"); err != nil {
		t.Fatal(err)
	}
	src := sqlsource.New(db, sqlsource.SQLite, "products")
	a := parityFieldAdmin(t, db)
	a.Resource("products", "Products", promotionResource{src}, brume.PermissionKey("products"))
	first := httptest.NewRecorder()
	a.ServeHTTP(first, httptest.NewRequest("GET", "/admin/products", nil))
	if first.Code != 200 {
		t.Fatal(first.Code, first.Body)
	}
	client := &resourceClient{a: a, cookies: first.Result().Cookies()}
	for _, c := range cases {
		key, err := src.Create(ctx, map[string]any{"amount": 3, "note": "before"})
		if err != nil {
			t.Fatal(err)
		}
		payload, err := json.Marshal(map[string]any{"values": c.Values})
		if err != nil {
			t.Fatal(err)
		}
		w := client.send("PUT", "/admin/products/"+key, string(payload))
		if w.Code != c.Status {
			t.Fatal(w.Code, w.Body)
		}
		if c.Status == 422 {
			var response struct{ Errors map[string][]string }
			if err = json.Unmarshal(w.Body.Bytes(), &response); err != nil || len(response.Errors["note"]) == 0 {
				t.Fatal(err, w.Body)
			}
		}
		row, err := src.Find(ctx, key)
		if err != nil || row["note"] != c.Stored {
			t.Fatal(row, err)
		}
	}
}
