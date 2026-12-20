package dbtest

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

type uniqueOrder struct {
	db     *sql.DB
	scoped bool
	nested bool
}

func (o uniqueOrder) Source(*http.Request) source.DataSource {
	return sqlsource.New(o.db, sqlsource.SQLite, "orders")
}
func (o uniqueOrder) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("name", "Name")
	return nil
}

func (o uniqueOrder) Form(_ *http.Request, f *form.Form) error {
	lines := func(r *form.Form) {
		var opts []sqlsource.Option
		if o.scoped {
			opts = append(opts, sqlsource.Scope(func(s *sqlsource.Select) { s.Where("order_id = ?", 1) }))
		}
		r.Text("sku", "SKU").Required().UniqueIn(sqlsource.New(o.db, sqlsource.SQLite, "lines", opts...))
	}
	if o.nested {
		f.Repeater("packages", "Packages", func(p *form.Form) {
			if o.scoped {
				p.Repeater("lines", "Lines", func(r *form.Form) { r.Text("sku", "SKU").Required() }).HasMany(sqlsource.HasMany(o.db, sqlsource.SQLite, "lines", "package_id")).Distinct("sku")
			} else {
				p.Repeater("lines", "Lines", lines).HasMany(sqlsource.HasMany(o.db, sqlsource.SQLite, "lines", "package_id"))
			}
		}).HasMany(sqlsource.HasMany(o.db, sqlsource.SQLite, "packages", "order_id"))
	} else {
		f.Repeater("lines", "Lines", lines).HasMany(sqlsource.HasMany(o.db, sqlsource.SQLite, "lines", "order_id"))
	}
	return nil
}

func TestUniqueRelationWrites(t *testing.T) {
	const self = `{"_brume":{"id":"7","key":"record:7"},"sku":"A"}`
	const other = `{"_brume":{"key":"new"},"sku":"B"}`
	const first = `{"_brume":{"key":"one"},"sku":"C"}`
	const second = `{"_brume":{"key":"two"},"sku":"C"}`
	for _, tc := range []struct {
		name           string
		scoped, nested bool
		values         string
		errorPath      string
		count          int
	}{
		{"same batch", false, false, `{"lines":[` + first + "," + second + `]}`, "lines.1.sku", 2},
		{"existing in same order", false, false, `{"lines":[` + self + `,{"_brume":{"key":"new"},"sku":"A"}]}`, "lines.1.sku", 2},
		{"edit unchanged", false, false, `{"lines":[` + self + `]}`, "", 2},
		{"edit collides", false, false, `{"lines":[{"_brume":{"id":"7","key":"record:7"},"sku":"B"}]}`, "lines.0.sku", 2},
		{"new must not exclude parent ID", false, false, `{"lines":[` + self + "," + other + `]}`, "lines.1.sku", 2},
		{"scoped to order", true, false, `{"lines":[` + self + "," + other + `]}`, "", 3},
		{"distinct per nested parent", true, true, `{"packages":[{"_brume":{"id":"8","key":"record:8"},"lines":[` + self + "," + first + `]},{"_brume":{"id":"9","key":"record:9"},"lines":[` + second + `]}]}`, "", 4},
		{"distinct same nested parent", true, true, `{"packages":[{"_brume":{"id":"8","key":"record:8"},"lines":[` + self + "," + first + "," + second + `]}]}`, "packages.0.lines.2.sku", 2},
		{"two nested parents", false, true, `{"packages":[{"_brume":{"id":"8","key":"record:8"},"lines":[` + self + "," + first + `]},{"_brume":{"id":"9","key":"record:9"},"lines":[` + second + `]}]}`, "packages.1.lines.0.sku", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			if _, err = db.Exec(`CREATE TABLE orders(id INTEGER PRIMARY KEY,name TEXT);
 CREATE TABLE packages(id INTEGER PRIMARY KEY, order_id INTEGER);
 CREATE TABLE lines(id INTEGER PRIMARY KEY, order_id INTEGER, package_id INTEGER,sku TEXT);
 INSERT INTO orders VALUES(1,'Tea'),(2,'Milk');
 INSERT INTO packages VALUES(8,1),(9,1);
 INSERT INTO lines VALUES(7,1,8,'A'),(1,2,10,'B');`); err != nil {
				t.Fatal(err)
			}
			c := newResourceClient(t, uniqueOrder{db, tc.scoped, tc.nested})
			w := c.send("PUT", "/admin/items/1", `{"values":`+tc.values+`}`)
			if tc.errorPath != "" {
				var resp struct{ Errors map[string][]string }
				if w.Code != 422 || json.Unmarshal(w.Body.Bytes(), &resp) != nil || len(resp.Errors[tc.errorPath]) == 0 {
					t.Fatalf("wanted 422 %s, got %d %.400s", tc.errorPath, w.Code, w.Body.String())
				}
			} else if w.Code != 200 {
				t.Fatalf("got %d %.400s", w.Code, w.Body.String())
			}
			if tc.count == 4 {
				var n int
				if err := db.QueryRow("SELECT count(DISTINCT package_id) FROM lines WHERE package_id IN (8,9) AND sku='C'").Scan(&n); err != nil || n != 2 {
					t.Fatal(n, err)
				}
				return
			}
			var count, kept, copied int
			if err = db.QueryRow(`SELECT COUNT(*),SUM((id=7 AND order_id=1 AND sku='A') OR (id=1 AND order_id=2 AND sku='B')),SUM(order_id=1 AND sku='B') FROM lines`).Scan(&count, &kept, &copied); err != nil || count != tc.count || kept != 2 || copied != tc.count-2 {
				t.Fatal(count, kept, copied, err)
			}
			if tc.name == "same batch" {
				retry := c.send("PUT", "/admin/items/1", `{"values":{"lines":[`+self+","+first+`]}}`)
				if retry.Code != 200 {
					t.Fatal(retry.Code, retry.Body)
				}
				var sku string
				if err := db.QueryRow("SELECT sku FROM lines WHERE order_id=1 AND id<>7").Scan(&sku); err != nil || sku != "C" {
					t.Fatal(sku, err)
				}
			}

		})
	}
}

type uniquePicker struct {
	uniqueOrder
	mode string
}

func (p uniquePicker) Form(_ *http.Request, f *form.Form) error {
	products := sqlsource.New(p.db, sqlsource.SQLite, "products")
	options := source.Options(func(_ context.Context, _ source.OptionContext) (source.DataSource, error) { return products, nil }, "name")
	field := f.RelationPicker("products", "Products", options)
	src := products
	switch p.mode {
	case "pivot":
		field.Pivot(sqlsource.Pivot(p.db, sqlsource.SQLite, "links", "order_id", "product_id"))
		src = sqlsource.New(p.db, sqlsource.SQLite, "links", sqlsource.Key("product_id"))
	case "direct":
		field.Direct(sqlsource.Direct(p.db, sqlsource.SQLite, "products", "order_id"))
	case "belongs":
		field.Multiple(false).BelongsTo("product_id", products)
	}
	field.Extra(func(e *form.Form) { e.Text("sku", "SKU").Required().UniqueIn(src) })
	return nil
}

func TestUniquePickerWrites(t *testing.T) {
	for _, mode := range []string{"pivot", "direct", "belongs", "json"} {
		t.Run(mode, func(t *testing.T) {
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			if _, err = db.Exec(`CREATE TABLE orders(id INTEGER PRIMARY KEY,name TEXT,product_id INTEGER,products TEXT);
 CREATE TABLE products(id INTEGER PRIMARY KEY, order_id INTEGER, name TEXT,sku TEXT);
 CREATE TABLE links(order_id INTEGER,product_id INTEGER,sku TEXT,PRIMARY KEY(order_id,product_id));
 INSERT INTO orders VALUES(1,'Tea',7,'[]'),(2,'Milk',1,'[]');
 INSERT INTO products VALUES(7,1,'Apple','A'),(1,2,'Banana','B'),(9,NULL,'Cake','C');
 INSERT INTO links VALUES(1,7,'A'),(2,7,'B');`); err != nil {
				t.Fatal(err)
			}
			c := newResourceClient(t, uniquePicker{uniqueOrder: uniqueOrder{db: db}, mode: mode})
			check := func(data string, status int, path string) {
				t.Helper()
				w := c.send("PUT", "/admin/items/1", `{"values":{"products":`+data+`}}`)
				if w.Code != status {
					t.Fatalf("wanted %d got %d %.300s", status, w.Code, w.Body.String())
				}
				if path != "" {
					var resp struct{ Errors map[string][]string }
					if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || len(resp.Errors[path]) == 0 {
						t.Fatal(path, w.Body)
					}
				}
			}
			query := "SELECT sku FROM products WHERE id=7"
			switch mode {
			case "belongs":
				check(`{"id":"7","sku":"A"}`, 200, "")
				check(`{"id":"7","sku":"B"}`, 422, "products.sku")
				check(`{"id":"9","sku":"C"}`, 200, "")
				check(`{"id":"7","sku":"D"}`, 200, "")
			case "json":
				check(`[{"id":"7","sku":"B"}]`, 422, "products.0.sku")
				check(`[{"id":"7","sku":"D"},{"id":"9","sku":"D"}]`, 422, "products.1.sku")
				check(`[{"id":"7","sku":"D"}]`, 200, "")
				query = "SELECT json_extract(products,'$[0].sku') FROM orders WHERE id=1"
			default:
				check(`[{"id":"7","sku":"A"}]`, 200, "")
				check(`[{"id":"7","sku":"B"}]`, 422, "products.0.sku")
				check(`[{"id":"7","sku":"D"},{"id":"9","sku":"D"}]`, 422, "products.1.sku")
				check(`[{"id":"7","sku":"D"}]`, 200, "")
				if mode == "direct" {
					check(`[{"id":"7","sku":"D"},{"id":"9","sku":"C"}]`, 200, "")
				}
				if mode == "pivot" {
					query = "SELECT sku FROM links WHERE order_id=1 AND product_id=7"
				}
			}
			var sku string
			if err := db.QueryRow(query).Scan(&sku); err != nil || sku != "D" {
				t.Fatal(sku, err)
			}
		})
	}
}
