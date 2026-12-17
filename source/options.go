package source

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/internal/phpval"
)

// OptionContext is what an OptionSource's data source may depend on.
type OptionContext struct {
	Section string         // selected picker section. Empty for unrestricted lookups and save eligibility.
	Record  Record         // the record the form edits; nil on create and for list filters
	Depends map[string]any // the dependency values by name (a remote field's dependsOn)
}

// OptionItem is one choice an OptionSource answers. Depth is set when the source declares Depth;
// Columns, the row's raw value of each declared Column by field, when the source declares any.
type OptionItem struct {
	Value   string
	Label   string
	Depth   *int
	Columns map[string]any
}

// OptionColumn is one column a relation picker shows for each choice (Column).
type OptionColumn struct {
	Field string
	Label string
}

// OptionSource is a server-declared list of choices read from a DataSource, as brume-laravel's
// OptionSource: remote form selects search it and look values up in it, list filters too, and a
// form save checks a remote selection is still in it. The value of a choice is the row's key
// (NormalizeKey), its label the label field as a string.
//
// The DataSource is made per call by ds, which gets the OptionContext: scope it there (a tenant,
// the chosen region…). Every field name is written by the application, never taken from a
// request, and must be a bare column identifier; the declaration methods panic otherwise.
type OptionSource struct {
	ds       func(ctx context.Context, oc OptionContext) (DataSource, error)
	label    string
	value    string // "" is the key
	search   []string
	depth    string
	sort     []Order
	columns  []OptionColumn
	sections []OptionColumn
}

var optionField = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func checkOptionField(field string) {
	if !optionField.MatchString(field) {
		panic(fmt.Sprintf("brume: Option attributes must be column identifiers (%q).", field))
	}
}

// Options declares an option source over the data source ds makes, labelled by labelField.
func Options(ds func(ctx context.Context, oc OptionContext) (DataSource, error), labelField string) *OptionSource {
	if ds == nil {
		panic("brume: Options needs a data source func")
	}
	checkOptionField(labelField)
	return &OptionSource{ds: ds, label: labelField}
}

// Search sets the fields a search term is matched in, as a case-insensitive substring of any of
// them (the label by default).
func (o *OptionSource) Search(fields ...string) *OptionSource {
	for _, f := range fields {
		checkOptionField(f)
	}
	o.search = slices.Clone(fields)
	return o
}

// Depth reads each choice's tree depth (a non-negative integer) from field.
func (o *OptionSource) Depth(field string) *OptionSource {
	checkOptionField(field)
	o.depth = field
	return o
}

// Column adds a column a relation picker shows for each choice: the row's field under label.
// Columns keep the order of their first declaration; declaring a field again replaces its label.
// Other remote fields ignore them.
func (o *OptionSource) Column(field, label string) *OptionSource {
	checkOptionField(field)
	for i, c := range o.columns {
		if c.Field == field {
			o.columns = slices.Clone(o.columns)
			o.columns[i].Label = label
			return o
		}
	}
	o.columns = append(slices.Clone(o.columns), OptionColumn{Field: field, Label: label})
	return o
}

// Section adds a search tab. Scope the data source by OptionContext.Section.
// Sections affect browsing only. Tenant and permission scopes must always apply.
func (o *OptionSource) Section(key, label string) *OptionSource {
	if key == "" || label == "" {
		panic("brume: empty picker section")
	}
	for _, s := range o.sections {
		if key == s.Field {
			panic("brume: duplicate picker section")
		}
	}
	o.sections = append(o.sections, OptionColumn{Field: key, Label: label})
	return o
}

func (o *OptionSource) Sections() []OptionColumn { return slices.Clone(o.sections) }

// Columns are the declared Column entries, in order; nil without any.
//
// Plumbing used by package form; hosts declare option sources through the builder methods only.
// These may change before v0.2.
func (o *OptionSource) Columns() []OptionColumn { return slices.Clone(o.columns) }

// Sort is the source's own order. A search lists the choices in it, then by label, then by key,
// so a tree order (with Depth) stays a tree.
func (o *OptionSource) Sort(orders ...Order) *OptionSource {
	for _, s := range orders {
		checkOptionField(s.Field)
	}
	o.sort = slices.Clone(orders)
	return o
}

// WithFields is a copy of o whose choices take their value from valueField ("" keeps the key) and
// their label from labelField ("" keeps o's), as a list filter's remote select declares them.
// With a value field other than the key, lookups match it with an In condition.
//
// Plumbing used by package grid; hosts declare option sources through the builder methods only.
// These may change before v0.2.
func (o *OptionSource) WithFields(valueField, labelField string) *OptionSource {
	c := *o
	if valueField != "" {
		checkOptionField(valueField)
		c.value = valueField
	}
	if labelField != "" {
		checkOptionField(labelField)
		c.label = labelField
	}
	return &c
}

// OptionSet is an OptionSource bound to the data source its func made for one OptionContext.
//
// Plumbing used by packages form and grid; hosts declare option sources through the builder
// methods only. These may change before v0.2.
type OptionSet struct {
	o   *OptionSource
	src DataSource
}

// Open makes the data source for oc (calling the source's func once).
//
// Plumbing used by packages form and grid; hosts declare option sources through the builder
// methods only. These may change before v0.2.
func (o *OptionSource) Open(ctx context.Context, oc OptionContext) (*OptionSet, error) {
	src, err := o.ds(ctx, oc)
	if err != nil {
		return nil, err
	}
	if src == nil {
		return nil, errors.New("brume: the option source's data source func returned nil")
	}
	return &OptionSet{o: o, src: src}, nil
}

// Key is the data source's key: a choice's value is one, unless WithFields chose another field.
func (s *OptionSet) Key() Key { return s.src.Key() }

// Page is page (from 1) of perPage choices matching term (none when term is ""), in the source's
// order, then by label, then by key. It reads one row more than perPage to tell whether more
// follow, without a count. The caller trims term.
func (s *OptionSet) Page(ctx context.Context, term string, page, perPage int) (items []OptionItem, more bool, err error) {
	o, src := s.o, s.src
	q := Query{
		Sort:    append(slices.Clone(o.sort), Order{Field: o.label}, Order{Field: src.Key().Field}),
		Offset:  (page - 1) * perPage,
		Limit:   perPage + 1,
		NoCount: true,
	}
	if term != "" {
		fields := o.search
		if len(fields) == 0 {
			fields = []string{o.label}
		}
		q.Search = &Search{Term: term, Fields: slices.Clone(fields)}
	}
	res, err := src.Query(ctx, q)
	if err != nil {
		return nil, false, err
	}
	rows := res.Rows
	if len(rows) > perPage {
		rows, more = rows[:perPage], true
	}
	items = make([]OptionItem, 0, len(rows))
	for _, r := range rows {
		it, err := o.item(src.Key(), r)
		if err != nil {
			return nil, false, err
		}
		items = append(items, it)
	}
	return items, more, nil
}

// Lookup is the choices whose value is exactly one of values, in the order of values (the
// first time each appears); values no choice has are left out. A value that is not a canonical
// key (NormalizeKey) never matches a key.
func (s *OptionSet) Lookup(ctx context.Context, values []string) ([]OptionItem, error) {
	o, src := s.o, s.src
	k := src.Key()
	q := Query{NoCount: true}
	var asked []string
	for _, v := range values {
		if o.value == "" {
			if n, ok := NormalizeKey(k, v); !ok || n != v {
				continue
			}
		}
		if !slices.Contains(asked, v) {
			asked = append(asked, v)
		}
	}
	items := []OptionItem{}
	if len(asked) == 0 {
		return items, nil
	}
	if o.value == "" {
		q.Keys = asked
	} else {
		in := make([]any, len(asked))
		for i, v := range asked {
			in[i] = v
		}
		q.Conditions = []Condition{{Field: o.value, Op: In, Values: in}}
	}
	res, err := src.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	found := map[string]OptionItem{}
	for _, r := range res.Rows {
		it, err := o.item(k, r)
		if err != nil {
			return nil, err
		}
		if _, dup := found[it.Value]; !dup {
			found[it.Value] = it
		}
	}
	for _, v := range asked {
		if it, ok := found[v]; ok {
			items = append(items, it)
		}
	}
	return items, nil
}

// item is row as a choice.
func (o *OptionSource) item(k Key, row Record) (OptionItem, error) {
	var it OptionItem
	if o.value == "" {
		v, ok := NormalizeKey(k, row[k.Field])
		if !ok {
			return it, fmt.Errorf("brume: option row key %#v is not a key", row[k.Field])
		}
		it.Value = v
	} else {
		it.Value = phpval.String(row[o.value])
	}
	it.Label = phpval.String(row[o.label])
	if o.depth != "" {
		d := row[o.depth]
		n, err := strconv.Atoi(strings.TrimSpace(phpval.String(d)))
		if !phpval.Integer(d) || err != nil || n < 0 {
			return it, fmt.Errorf("brume: Option depth must be a nonnegative integer, not %#v", d)
		}
		it.Depth = &n
	}
	if len(o.columns) > 0 {
		it.Columns = make(map[string]any, len(o.columns))
		for _, c := range o.columns {
			v := row[c.Field]
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			it.Columns[c.Field] = v
		}
	}
	return it, nil
}
