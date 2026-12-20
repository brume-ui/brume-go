package dbtest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

type ownerResource struct {
	uniqueOrder
	owner, child  string
	fail, aborted bool
}

func (o *ownerResource) relation(f *form.Form, kind, name string, fields func(*form.Form)) {
	d := sqlsource.SQLite
	switch kind {
	case "JSONRows", "HasMany":
		field := f.Repeater(name, name, fields)
		if kind == "HasMany" {
			field.HasMany(sqlsource.HasMany(o.db, d, name, "parent_id"))
		}
	default:
		src := sqlsource.New(o.db, d, name)
		options := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) { return src, nil }, "name")
		field := f.RelationPicker(name, name, options)
		switch kind {
		case "Pivot", "RestorePivot":
			store := sqlsource.Pivot(o.db, d, name+"_links", "parent_id", "item_id")
			if kind == "RestorePivot" {
				store = store.SoftDelete("deleted_at").RestoreRemoved()
			}
			field.Pivot(store)
		case "Direct":
			field.Direct(sqlsource.Direct(o.db, d, name, "parent_id"))
		case "BelongsTo":
			field.Multiple(false).BelongsTo(name+"_id", src)
		case "JSONPicker":
		default:
			panic(kind)
		}
		field.Extra(fields)
	}
}

func (o *ownerResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("name", "Name")
	child := func(r *form.Form) { o.relation(r, o.child, "parts", func(e *form.Form) { e.Text("note", "Note") }) }
	if o.owner == "Root" {
		child(f)
	} else {
		o.relation(f, o.owner, "boxes", child)
	}
	f.Saved(func(context.Context, source.Record) (*page.Feedback, error) {
		if o.fail {
			o.aborted = true
			return nil, errors.New("abort after relation writes")
		}
		return nil, nil
	})
	return nil
}

func TestRelationOwnerMatrix(t *testing.T) {
	for _, tc := range []struct {
		owner    string
		children []string
	}{
		{"Root", []string{"JSONRows", "JSONPicker", "HasMany", "Pivot", "RestorePivot", "Direct", "BelongsTo"}},
		{"JSONRows", []string{"JSONRows", "JSONPicker"}},
		{"JSONPicker", []string{"JSONRows", "JSONPicker"}},
		{"HasMany", []string{"JSONRows", "JSONPicker", "HasMany", "Pivot", "RestorePivot", "Direct"}},
		{"Pivot", []string{"JSONRows", "JSONPicker", "HasMany", "Pivot", "RestorePivot", "Direct"}},
		{"Direct", []string{"JSONRows", "JSONPicker", "HasMany", "Pivot", "RestorePivot", "Direct"}},
		{"BelongsTo", []string{"JSONRows", "JSONPicker", "HasMany", "Pivot", "RestorePivot", "Direct"}},
	} {
		for _, child := range tc.children {
			t.Run(tc.owner+"/"+child, func(t *testing.T) { testRelationLifecycle(t, tc.owner, child) })
		}
	}
}

func testRelationLifecycle(t *testing.T, owner, child string) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`
CREATE TABLE orders(id INTEGER PRIMARY KEY,name TEXT,boxes TEXT,boxes_id INTEGER,parts TEXT,parts_id INTEGER);
CREATE TABLE boxes(id INTEGER PRIMARY KEY AUTOINCREMENT,name TEXT,parent_id INTEGER,parts TEXT);
CREATE TABLE boxes_links(parent_id INTEGER,item_id INTEGER,parts TEXT,PRIMARY KEY(parent_id,item_id));
CREATE TABLE parts(id INTEGER PRIMARY KEY AUTOINCREMENT,name TEXT,parent_id INTEGER,note TEXT);
CREATE TABLE parts_links(id INTEGER PRIMARY KEY AUTOINCREMENT,parent_id INTEGER,item_id INTEGER,note TEXT,deleted_at DATETIME,UNIQUE(parent_id,item_id));
INSERT INTO orders(id,name) VALUES(1,'Tea'),(2,'Milk');
INSERT INTO boxes(id,name) VALUES(7,'Box');
INSERT INTO boxes_links VALUES(2,7,'[]');
INSERT INTO parts(id,name) VALUES(9,'Part');
INSERT INTO parts_links(parent_id,item_id,note) VALUES(99,9,'unrelated');`); err != nil {
		t.Fatal(err)
	}
	o := &ownerResource{uniqueOrder: uniqueOrder{db: db}, owner: owner, child: child}
	c := newResourceClient(t, o)
	type obj = map[string]any
	read := func() obj {
		w := c.send("GET", "/admin/items/1/edit", "")
		if w.Code != 200 {
			t.Fatalf("read %d %.400s", w.Code, w.Body.String())
		}
		return decodeNumbers(t, w.Body.Bytes()).(obj)["page"].(obj)["values"].(obj)
	}
	wrap := func(kind string, r obj, id string) any {
		if kind == "JSONRows" || kind == "HasMany" {
			r["_brume"] = obj{"key": "new-" + id}
		} else {
			r["id"] = id
		}
		if kind == "BelongsTo" {
			return r
		}
		return []any{r}
	}
	first := func(kind string, v any) obj {
		if kind == "BelongsTo" {
			r, _ := v.(obj)
			return r
		}
		list, _ := v.([]any)
		if len(list) != 1 {
			return nil
		}
		return list[0].(obj)
	}
	row := func(v obj) obj {
		if owner == "Root" {
			return v
		}
		return first(owner, v["boxes"])
	}
	send := func(v obj, fail bool) {
		t.Helper()
		o.fail = fail
		o.aborted = false
		b, err := json.Marshal(obj{"values": v})
		if err != nil {
			t.Fatal(err)
		}
		w := c.send("PUT", "/admin/items/1", string(b))
		want := 200
		if fail {
			want = 500
		}
		if w.Code != want || o.aborted != fail {
			t.Fatalf("write %s wanted %d got %d %.450s", b, want, w.Code, w.Body.String())
		}
	}
	add := func(note string) any { return wrap(child, obj{"note": note}, "9") }
	values := obj{"name": "new"}
	if owner == "Root" {
		values["parts"] = add("first")
	} else {
		values["boxes"] = wrap(owner, obj{"parts": add("first")}, "7")
	}
	send(values, true)
	if v := read(); v["name"] != "Tea" || (owner != "Root" && row(v) != nil) || first(child, v["parts"]) != nil {
		t.Fatalf("failed initial save left data: %v", v)
	}
	send(values, false)
	check := func(note string) obj {
		t.Helper()
		v := read()
		part := first(child, row(v)["parts"])
		if part["note"] != note || v["name"] != "new" {
			t.Fatalf("want %s: %#v", note, v)
		}
		return v
	}
	scalar := func(q string, args ...any) int {
		t.Helper()
		var result int
		if err := db.QueryRow(q, args...).Scan(&result); err != nil {
			t.Fatal(q, args, err)
		}
		return result
	}
	expect := func(want int, q string, args ...any) {
		t.Helper()
		if got := scalar(q, args...); got != want {
			t.Fatalf("%s %v: got %d want %d", q, args, got, want)
		}
	}
	// The root, the generated HasMany row and the selected resource all have
	// different keys. Check storage independently of the edit page's resolver.
	parent := 7
	switch owner {
	case "Root":
		parent = 1
	case "HasMany":
		parent = scalar("SELECT id FROM boxes WHERE parent_id=1")
	}
	var original int
	verifyStorage := func(note string) {
		t.Helper()
		expect(1, "SELECT COUNT(*) FROM parts_links WHERE id=1 AND parent_id=99 AND item_id=9 AND note='unrelated' AND deleted_at IS NULL")
		expect(1, "SELECT COUNT(*) FROM boxes_links WHERE parent_id=2 AND item_id=7 AND parts='[]'")
		switch child {
		case "Pivot", "RestorePivot", "HasMany":
			q := "SELECT id FROM parts_links WHERE parent_id=? AND item_id=9 AND deleted_at IS NULL AND note=?"
			if child == "HasMany" {
				q = "SELECT id FROM parts WHERE parent_id=? AND note=?"
			}
			if note == "" {
				switch child {
				case "HasMany":
					expect(0, "SELECT COUNT(*) FROM parts WHERE id=?", original)
				case "Pivot":
					expect(0, "SELECT COUNT(*) FROM parts_links WHERE id=?", original)
				case "RestorePivot":
					expect(1, "SELECT COUNT(*) FROM parts_links WHERE id=? AND parent_id=? AND item_id=9 AND deleted_at IS NOT NULL", original, parent)
				}
				return
			}
			id := scalar(q, parent, note)
			if original == 0 {
				original = id
			}
			same := child == "RestorePivot" || note == "first"
			if (id == original) != same {
				t.Fatalf("%s %s: original %d current %d", child, note, original, id)
			}
		case "Direct":
			if note == "" {
				expect(1, "SELECT COUNT(*) FROM parts WHERE id=9 AND parent_id IS NULL")
			} else {
				expect(1, "SELECT COUNT(*) FROM parts WHERE id=9 AND parent_id=? AND note=?", parent, note)
			}
		case "BelongsTo":
			if note == "" {
				expect(1, "SELECT COUNT(*) FROM orders WHERE id=1 AND parts_id IS NULL")
			} else {
				expect(9, "SELECT parts_id FROM orders WHERE id=1")
				expect(1, "SELECT COUNT(*) FROM parts WHERE id=9 AND note=?", note)
			}
		}
	}
	v := check("first")
	verifyStorage("first")
	var empty any = []any{}
	if child == "BelongsTo" {
		empty = nil
	}
	row(v)["parts"] = empty
	v["name"] = "rollback"
	send(v, true)
	check("first")
	verifyStorage("first")
	v["name"] = "new"
	send(v, false)
	v = read()
	checkEmpty := func(v obj) {
		t.Helper()
		if row(v) == nil {
			t.Fatalf("owner disappeared: %v", v)
		}
		p := row(v)["parts"]
		if child == "BelongsTo" {
			if p != nil {
				t.Fatal(v)
			}
			return
		}
		if list, ok := p.([]any); !ok || len(list) != 0 {
			t.Fatalf("expected empty parts: %v", v)
		}
	}
	checkEmpty(v)
	verifyStorage("")
	row(v)["parts"] = add("again")
	send(v, true)
	checkEmpty(read())
	verifyStorage("")
	send(v, false)
	check("again")
	verifyStorage("again")
	if owner == "Pivot" {
		// Removing one link never removes the selected record's descendants.
		send(obj{"boxes": []any{}}, false)
		expect(1, "SELECT COUNT(*) FROM boxes_links WHERE parent_id=2 AND item_id=7 AND parts='[]'")
		expect(0, "SELECT COUNT(*) FROM boxes_links WHERE parent_id=1")
		if child != "JSONRows" && child != "JSONPicker" {
			verifyStorage("again")
			send(obj{"boxes": []any{obj{"id": "7"}}}, false)
			check("again")
		}
	}
}

// A writable parent alone does not enable a nested BelongsTo column.
func TestRejectNestedBelongsTo(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, owner := range []string{"JSONRows", "JSONPicker", "HasMany", "Pivot", "Direct", "BelongsTo"} {
		t.Run(owner, func(t *testing.T) {
			o := &ownerResource{uniqueOrder: uniqueOrder{db: db}, owner: owner, child: "BelongsTo"}
			f := form.New("Order")
			if err := o.Form(nil, f); err != nil {
				t.Fatal(err)
			}
			if f.CheckResource() == nil {
				t.Fatal("accepted nested BelongsTo")
			}
		})
	}
}
