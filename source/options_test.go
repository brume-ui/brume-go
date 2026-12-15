package source_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/brume-ui/brume-go/internal/memsource"
	"github.com/brume-ui/brume-go/source"
)

func customers() *memsource.Source {
	return memsource.New(
		source.Record{"id": int64(1), "name": "Bob", "email": "bob@x.test", "region": "n"},
		source.Record{"id": int64(2), "name": "Ann", "email": "ann@y.test", "region": "s"},
		source.Record{"id": int64(3), "name": "Ann", "email": "ann2@x.test", "region": "n"},
		source.Record{"id": int64(4), "name": "Cid", "email": "cid@y.test", "region": "s"},
	)
}

func fixed(ds source.DataSource) func(context.Context, source.OptionContext) (source.DataSource, error) {
	return func(context.Context, source.OptionContext) (source.DataSource, error) { return ds, nil }
}

// page and lookup open o for oc and run Page or Lookup on it.
func page(o *source.OptionSource, oc source.OptionContext, term string, p, perPage int) ([]source.OptionItem, bool, error) {
	set, err := o.Open(context.Background(), oc)
	if err != nil {
		return nil, false, err
	}
	return set.Page(context.Background(), term, p, perPage)
}

func lookup(o *source.OptionSource, oc source.OptionContext, values []string) ([]source.OptionItem, error) {
	set, err := o.Open(context.Background(), oc)
	if err != nil {
		return nil, err
	}
	return set.Lookup(context.Background(), values)
}

func values(items []source.OptionItem) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.Value+":"+it.Label)
	}
	return out
}

func TestOptionsPageOrdersByLabelThenKey(t *testing.T) {
	src := customers()
	o := source.Options(fixed(src), "name")
	items, more, err := page(o, source.OptionContext{}, "", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := values(items); !reflect.DeepEqual(got, []string{"2:Ann", "3:Ann"}) || !more {
		t.Errorf("page 1 = %v more %v", got, more)
	}
	q := src.Queries[0]
	if q.Limit != 3 || q.Offset != 0 || !q.NoCount || q.Search != nil {
		t.Errorf("query %+v", q)
	}
	if want := []source.Order{{Field: "name"}, {Field: "id"}}; !reflect.DeepEqual(q.Sort, want) {
		t.Errorf("sort %v", q.Sort)
	}
	items, more, _ = page(o, source.OptionContext{}, "", 2, 2)
	if got := values(items); !reflect.DeepEqual(got, []string{"1:Bob", "4:Cid"}) || more {
		t.Errorf("page 2 = %v more %v", got, more)
	}
}

func TestOptionsSearchFields(t *testing.T) {
	src := customers()
	o := source.Options(fixed(src), "name").Search("name", "email")
	items, _, err := page(o, source.OptionContext{}, "Y.TEST", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if got := values(items); !reflect.DeepEqual(got, []string{"2:Ann", "4:Cid"}) {
		t.Errorf("search = %v", got)
	}
	if s := src.Queries[0].Search; s == nil || s.Term != "Y.TEST" || !reflect.DeepEqual(s.Fields, []string{"name", "email"}) {
		t.Errorf("search %+v", s)
	}
	// Without Search the label is searched.
	src = customers()
	page(source.Options(fixed(src), "name"), source.OptionContext{}, "an", 1, 20)
	if s := src.Queries[0].Search; s == nil || !reflect.DeepEqual(s.Fields, []string{"name"}) {
		t.Errorf("default search %+v", s)
	}
}

func TestOptionsLookupInRequestedOrder(t *testing.T) {
	src := customers()
	o := source.Options(fixed(src), "name")
	items, err := lookup(o, source.OptionContext{}, []string{"4", "9", "1", "01"})
	if err != nil {
		t.Fatal(err)
	}
	// "01" is not a canonical key: it can never be a value, so it is not looked up.
	if got := values(items); !reflect.DeepEqual(got, []string{"4:Cid", "1:Bob"}) {
		t.Errorf("lookup = %v", got)
	}
	if keys := src.Queries[0].Keys; !reflect.DeepEqual(keys, []string{"4", "9", "1"}) {
		t.Errorf("keys %v", keys)
	}
	// Nothing to look up: no query.
	if items, _ := lookup(o, source.OptionContext{}, []string{"x"}); len(items) != 0 || len(src.Queries) != 1 {
		t.Errorf("lookup x = %v, %d queries", items, len(src.Queries))
	}
}

func TestOptionsWithValueField(t *testing.T) {
	src := customers()
	o := source.Options(fixed(src), "name").WithFields("email", "")
	items, err := lookup(o, source.OptionContext{}, []string{"cid@y.test", "nobody"})
	if err != nil {
		t.Fatal(err)
	}
	if got := values(items); !reflect.DeepEqual(got, []string{"cid@y.test:Cid"}) {
		t.Errorf("lookup = %v", got)
	}
	c := src.Queries[0].Conditions
	if len(c) != 1 || c[0].Field != "email" || c[0].Op != source.In || src.Queries[0].Keys != nil {
		t.Errorf("conditions %+v", c)
	}
	items, _, _ = page(source.Options(fixed(customers()), "name").WithFields("", "email"), source.OptionContext{}, "", 1, 1)
	if got := values(items); !reflect.DeepEqual(got, []string{"3:ann2@x.test"}) {
		t.Errorf("label email = %v", got)
	}
}

func TestOptionsDepthAndSort(t *testing.T) {
	cats := memsource.New(
		source.Record{"id": int64(1), "name": "家居", "path": "b", "depth": int64(0)},
		source.Record{"id": int64(2), "name": "服飾", "path": "a", "depth": "0"},
		source.Record{"id": int64(3), "name": "外套", "path": "a/c", "depth": int64(1)},
	)
	o := source.Options(fixed(cats), "name").Depth("depth").Sort(source.Order{Field: "path"})
	items, _, err := page(o, source.OptionContext{}, "", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if got := values(items); !reflect.DeepEqual(got, []string{"2:服飾", "3:外套", "1:家居"}) {
		t.Errorf("tree order = %v", got)
	}
	if *items[1].Depth != 1 || *items[0].Depth != 0 {
		t.Errorf("depths %v %v", *items[0].Depth, *items[1].Depth)
	}
	if want := []source.Order{{Field: "path"}, {Field: "name"}, {Field: "id"}}; !reflect.DeepEqual(cats.Queries[0].Sort, want) {
		t.Errorf("sort %v", cats.Queries[0].Sort)
	}

	cats.Rows[0]["depth"] = int64(-1)
	if _, _, err := page(o, source.OptionContext{}, "", 1, 20); err == nil {
		t.Error("negative depth: no error")
	}
	cats.Rows[0]["depth"] = "x"
	if _, err := lookup(o, source.OptionContext{}, []string{"1"}); err == nil {
		t.Error("non-integer depth: no error")
	}
}

func TestOptionsContextAndErrors(t *testing.T) {
	var got source.OptionContext
	boom := errors.New("boom")
	o := source.Options(func(_ context.Context, oc source.OptionContext) (source.DataSource, error) {
		got = oc
		if oc.Depends["fail"] == true {
			return nil, boom
		}
		return customers(), nil
	}, "name")
	oc := source.OptionContext{Record: source.Record{"id": int64(9)}, Depends: map[string]any{"region": "n"}}
	if _, _, err := page(o, oc, "", 1, 20); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, oc) {
		t.Errorf("context %+v", got)
	}
	if _, _, err := page(o, source.OptionContext{Depends: map[string]any{"fail": true}}, "", 1, 20); !errors.Is(err, boom) {
		t.Errorf("err %v", err)
	}
}

func TestOptionsDeclarationPanics(t *testing.T) {
	ds := fixed(customers())
	for name, fn := range map[string]func(){
		"nil ds":       func() { source.Options(nil, "name") },
		"empty label":  func() { source.Options(ds, "") },
		"dotted label": func() { source.Options(ds, "c.name") },
		"search":       func() { source.Options(ds, "name").Search("a b") },
		"depth":        func() { source.Options(ds, "name").Depth("1x") },
		"sort":         func() { source.Options(ds, "name").Sort(source.Order{Field: "x;y"}) },
		"value field":  func() { source.Options(ds, "name").WithFields("a-b", "") },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			fn()
		})
	}
}

func TestOptionColumns(t *testing.T) {
	o := source.Options(fixed(customers()), "name").Column("email", "Email").Column("region", "地區").Column("email", "電郵")
	want := []source.OptionColumn{{Field: "email", Label: "電郵"}, {Field: "region", Label: "地區"}}
	if got := o.Columns(); !reflect.DeepEqual(got, want) {
		t.Errorf("columns = %#v", got)
	}
	items, err := lookup(o, source.OptionContext{}, []string{"2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || !reflect.DeepEqual(items[0].Columns, map[string]any{"email": "ann@y.test", "region": "s"}) {
		t.Errorf("items = %#v", items)
	}
	plain := source.Options(fixed(customers()), "name")
	items, err = lookup(plain, source.OptionContext{}, []string{"2"})
	if err != nil || items[0].Columns != nil || plain.Columns() != nil {
		t.Errorf("no columns: %#v %v", items, err)
	}
	defer func() {
		if r := recover(); r == nil {
			t.Error("a bad column name does not panic")
		}
	}()
	plain.Column("a-b", "x")
}
