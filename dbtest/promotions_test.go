package dbtest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source/sqlsource"
	"os"
	"testing"
)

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
	for _, c := range cases {
		key, err := src.Create(ctx, map[string]any{"amount": 3, "note": "before"})
		if err != nil {
			t.Fatal(err)
		}
		row, err := src.Find(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		f := form.New("Products").ForRecord(row)
		f.Number("amount", "Amount")
		f.Text("note", "Note").Required().EnableWhen(form.Gte(form.Root("amount"), 2))
		clean, err := f.ValidateSave(ctx, form.Env{RecordKey: key}, c.Values)
		var validation *page.ValidationError
		if err != nil && (c.Status != 422 || !errors.As(err, &validation) || len(validation.Errors["note"]) == 0) {
			t.Fatal(err)
		}
		if err == nil {
			if c.Status != 200 {
				t.Fatal("expected validation error")
			}
			values, err := f.Fill(clean)
			if err != nil {
				t.Fatal(err)
			}
			if err = src.Update(ctx, key, values); err != nil {
				t.Fatal(err)
			}
		}
		row, err = src.Find(ctx, key)
		if err != nil || row["note"] != c.Stored {
			t.Fatal(row, err)
		}
	}
}
