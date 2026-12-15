package brume_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// The README's relation snippets. They compile; none needs a database.

func ExampleForm_RelationPicker() {
	_ = func(r *http.Request, f *form.Form, db *sql.DB) error {
		products := source.Options(func(ctx context.Context, oc source.OptionContext) (source.DataSource, error) {
			return sqlsource.New(db, sqlsource.Postgres, "products"), nil
		}, "name").Search("name", "sku").
			Column("sku", "貨號").Column("price", "售價")

		// Pivot: one link row per selection, with its extras and its position.
		f.RelationPicker("components", "組合內容", products).
			Pivot(sqlsource.Pivot(db, sqlsource.Postgres, "product_components", "product_id", "component_id")).
			OrderColumn("position").
			Extra(func(e *form.Form) {
				e.Number("quantity", "數量").Min(1).Required()
			})

		// BelongsTo: the selected id goes into a column of the record.
		f.RelationPicker("category", "分類", products).Multiple(false).BelongsTo("category_id")

		// Direct: the chosen rows point at this record with a nullable foreign key.
		f.RelationPicker("members", "商品", products).
			Direct(sqlsource.Direct(db, sqlsource.Postgres, "products", "category_id"))

		// JSON (no relation call): a list of {id, ...extras} in the field's own column.
		f.RelationPicker("related", "相關商品", products).
			Extra(func(e *form.Form) { e.Text("note", "備註") })
		return nil
	}
}

func ExampleField_HasMany() {
	_ = func(r *http.Request, f *form.Form, db *sql.DB) error {
		f.Repeater("lines", "明細", func(r *form.Form) {
			r.Text("sku", "貨號").Required()
			r.Number("qty", "數量").Min(1)
		}).HasMany(sqlsource.HasMany(db, sqlsource.Postgres, "order_lines", "order_id")).
			OrderColumn("position").Min(1).Max(50)
		return nil
	}
}

// memLines is a host ChildStore over its own storage. A store that writes to SQL joins the
// form's transaction with sqlsource.Tx(ctx).
type memLines struct{ db *sql.DB }

func (s memLines) Children(ctx context.Context, parent, order string) ([]source.Child, error) {
	tx, ok := sqlsource.Tx(ctx)
	if !ok {
		return nil, errors.New("lines: no transaction in ctx")
	}
	_ = tx // read the parent's rows with tx.QueryContext (locked), ordered by order, then id
	return nil, nil
}

func (s memLines) Save(ctx context.Context, parent string, diff source.ChildDiff) error {
	tx, ok := sqlsource.Tx(ctx)
	if !ok {
		return errors.New("lines: no transaction in ctx")
	}
	for _, id := range diff.Removed {
		if _, err := tx.ExecContext(ctx, "DELETE FROM lines WHERE parent = ? AND id = ?", parent, id); err != nil {
			return err
		}
	}
	for _, w := range diff.Rows {
		_ = w.Exists // true: update w.Values by w.ID; false: insert (w.ID is "" for a new repeater row)
	}
	return nil
}

// IdentityColumns lets the form refuse an OrderColumn or extra that names these columns.
func (memLines) IdentityColumns() []string { return []string{"id", "parent"} }

var _ source.ChildStore = memLines{}
var _ source.ChildIdentity = memLines{}

func ExampleChildStore() {
	_ = func(r *http.Request, f *form.Form, db *sql.DB) error {
		f.Repeater("lines", "明細", func(r *form.Form) {
			r.Text("sku", "貨號").Required()
		}).HasMany(memLines{db})
		return nil
	}
}

func ExampleForm_Saved_belongsTo() {
	_ = func(r *http.Request, f *form.Form, db *sql.DB, products *source.OptionSource) error {
		f.RelationPicker("category", "分類", products).Multiple(false).BelongsTo("category_id")
		f.Saved(func(ctx context.Context, rec source.Record) (*page.Feedback, error) {
			id, _ := rec["category_id"].(string) // a BelongsTo writes the id as a string
			_ = id
			return nil, nil
		})
		return nil
	}
}
