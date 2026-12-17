package form

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/internal/phpval"
)

// treeSpec is a tree field's node source and the options built from it, once per request.
type treeSpec struct {
	rows       []map[string]any
	fn         func(ctx context.Context) ([]map[string]any, error)
	cols       treeColumns
	rootParent *string // nil: no root id, only an empty or unknown parent makes a root

	loaded  bool
	options []treeOption
	err     error
}

// Tree is a checkbox tree over the nodes Nodes or NodesFunc give, each a row with an id, a title
// and a parent id (columns "id", "name" and "parent_id"; see IDColumn and its kin). The value is
// the list of checked node ids (strings), stored as a JSON array string in the field's mode:
// leaves (the default) keeps leaf ids only, a checked parent standing for its leaves; WithParents
// also keeps every fully checked parent; Independent keeps exactly what is checked. The stored
// list is always in node order; an id that is not a node is refused ("Choose only items from the
// tree"). A stored value may also be a JSON string or a comma-joined string of ids (Dcat).
//
// A row whose parent is empty, RootParentID (0 by default) or not a node is a root. Rows that
// form a cycle, a duplicate id, more than 2000 nodes or a depth beyond 20 make the page and the
// save fail with a logged 500.
func (f *Form) Tree(name, label string) *Field {
	fld := newField("tree", name, label)
	fld.schema.set("mode", "leaves").set("expanded", true)
	root := "0"
	fld.tree = &treeSpec{cols: treeColumns{id: "id", title: "name", parent: "parent_id"}, rootParent: &root}
	return f.add(fld)
}

// Nodes sets the tree's rows. A dotted column (IDColumn("meta.id")) descends nested
// map[string]any values only; a struct, a source.Record or another map type is not entered.
func (fld *Field) Nodes(rows []map[string]any) *Field {
	fld.only("Nodes", "tree")
	fld.tree.rows, fld.tree.fn = rows, nil
	fld.tree.reset()
	return fld
}

// NodesFunc reads the tree's rows (as Nodes takes them) when the request first needs the tree:
// its schema, its value, or a condition reading it; at most once per request, with the request's
// context. An options request for another field never calls it. An error makes the request that
// needed the tree fail with a logged 500.
func (fld *Field) NodesFunc(fn func(ctx context.Context) ([]map[string]any, error)) *Field {
	fld.only("NodesFunc", "tree")
	if fn == nil {
		panic("brume: NodesFunc needs a func")
	}
	fld.tree.rows, fld.tree.fn = nil, fn
	fld.tree.reset()
	return fld
}

// IDColumn names the row attribute holding a node's id ("id" by default).
func (fld *Field) IDColumn(column string) *Field {
	return fld.treeColumn("IDColumn", &fld.tree.cols.id, column)
}

// TitleColumn names the row attribute holding a node's title ("name" by default).
func (fld *Field) TitleColumn(column string) *Field {
	return fld.treeColumn("TitleColumn", &fld.tree.cols.title, column)
}

// ParentColumn names the row attribute holding a node's parent id ("parent_id" by default).
func (fld *Field) ParentColumn(column string) *Field {
	return fld.treeColumn("ParentColumn", &fld.tree.cols.parent, column)
}

// DisabledColumn names a row attribute whose truthy value disables that node and, in leaves and
// all mode, everything below it. A tree has none by default.
func (fld *Field) DisabledColumn(column string) *Field {
	return fld.treeColumn("DisabledColumn", &fld.tree.cols.disabled, column)
}

// treeColumnName is an attribute name or a dotted path of them (Tree::column).
var treeColumnName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

func (fld *Field) treeColumn(method string, target *string, column string) *Field {
	fld.only(method, "tree")
	if !treeColumnName.MatchString(column) {
		panic("brume: Tree columns must be attribute names.")
	}
	*target = column
	fld.tree.reset()
	return fld
}

// RootParentID sets the parent id that marks a root (0 by default): a string, an integer or nil
// (then only an empty or unknown parent does).
func (fld *Field) RootParentID(id any) *Field {
	fld.only("RootParentID", "tree")
	var root *string
	switch rv := reflect.ValueOf(id); {
	case id == nil:
	case rv.Kind() == reflect.String:
		s := rv.String()
		root = &s
	case rv.CanInt():
		s := strconv.FormatInt(rv.Int(), 10)
		root = &s
	case rv.CanUint():
		s := strconv.FormatUint(rv.Uint(), 10)
		root = &s
	default:
		panic("brume: RootParentID takes a string, an integer or nil.")
	}
	fld.tree.rootParent = root
	fld.tree.reset()
	return fld
}

// Expand shows the tree expanded (the default) or collapsed.
func (fld *Field) Expand(on bool) *Field {
	fld.only("Expand", "tree")
	fld.schema.set("expanded", on)
	return fld
}

// WithParents stores a parent too once all its leaves are checked (mode "all").
func (fld *Field) WithParents() *Field {
	fld.only("WithParents", "tree")
	fld.schema.set("mode", "all")
	return fld
}

// Independent makes checking a node never change its parents or children (mode "independent").
func (fld *Field) Independent() *Field {
	fld.only("Independent", "tree")
	fld.schema.set("mode", "independent")
	return fld
}

func (t *treeSpec) reset() { t.loaded, t.options, t.err = false, nil, nil }

// treeOptions are the tree's options, built from its rows the first time the request needs them
// (NodesFunc gets the context the entry point recorded, useContext) and kept, error included, for
// the rest of the request. A caller that cannot return the error gets no options; the entry point
// then answers the error instead of its result (treeFailure).
func (fld *Field) treeOptions() ([]treeOption, error) {
	t := fld.tree
	if !t.loaded {
		t.loaded = true
		rows := t.rows
		if t.fn != nil {
			ctx := fld.form.pageForm().reqCtx
			if ctx == nil {
				// Env.Context left nil, as documented there.
				ctx = context.Background()
			}
			if rows, t.err = t.fn(ctx); t.err != nil {
				t.err = fmt.Errorf("brume: tree %s nodes: %w", fld.path(), t.err)
				return nil, t.err
			}
		}
		if t.options, t.err = treeFromRows(rows, t.cols, t.rootParent); t.err != nil {
			t.err = fmt.Errorf("brume: tree %s: %w", fld.path(), t.err)
		}
	}
	return t.options, t.err
}

// useContext records ctx, the request's context, for the trees whose nodes the request loads.
// Every entry point (Envelope, Validate, ValidateSave, RemoteOptions) calls it first.
func (f *Form) useContext(ctx context.Context) { f.pageForm().reqCtx = ctx }

// treeFailure is the error of a tree whose nodes the request needed and could not build, rows
// and embeds included; nil when every tree it loaded is fine. An entry point returns it in place
// of its own result, since a value judged without the tree's options is meaningless.
func (f *Form) treeFailure() error {
	for _, d := range f.pageForm().declarations() {
		if t := d.fld.tree; t != nil && t.loaded && t.err != nil {
			return t.err
		}
	}
	return nil
}

// orTreeFailure is err, or the request's tree failure when there is one (it wins over a
// refusal or a result).
func (f *Form) orTreeFailure(err error) error {
	if tf := f.treeFailure(); tf != nil {
		return tf
	}
	return err
}

func (fld *Field) treeMode() string {
	m, _ := fld.schema.get("mode")
	return m.(string)
}

// treeCanonicalOf is Structural::normalize for a tree: the canonical ids of a value of the
// right shape.
func (fld *Field) treeCanonicalOf(items []any) []any {
	ids := treeCanonical(fld.knownTreeOptions(), items, fld.treeMode())
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

// treeNormalizeBlank is Tree::normalizeBlank: the canonical ids, unless the value has the wrong
// shape or an id that is not a node, which stays as submitted so that it is refused.
func (fld *Field) treeNormalizeBlank(v any) any {
	items, _ := structuralItems(v)
	if v == nil || !hasShape("tree", v) || len(treeUnknown(fld.knownTreeOptions(), items)) > 0 {
		return v
	}
	return fld.treeCanonicalOf(items)
}

// treeValue is Tree::normalizeValue, a stored value as the wire ids in the field's mode: a list
// ([]any, []string, a slice of any integer type), a JSON list string or []byte, or Dcat's comma-joined string (its pieces
// JS-trimmed). Ids are strings or integers, others are dropped, as are empty ids.
func (fld *Field) treeValue(v any) ([]string, error) {
	opts, err := fld.treeOptions()
	if err != nil {
		return nil, err
	}
	if s, ok := v.(string); ok {
		if decoded, err := decodeOrdered(s); err == nil && isListValue(decoded) {
			v = decoded
		} else {
			var pieces []any
			for _, p := range strings.Split(s, ",") {
				pieces = append(pieces, phpval.JSTrim(p))
			}
			v = pieces
		}
	}
	var items []any
	switch x := v.(type) {
	case []any:
		items = x
	case []string:
		items, _ = structuralItems(x)
	case *obj:
		for _, k := range x.keys {
			items = append(items, x.vals[k])
		}
	case map[string]any:
		for _, e := range storedEntries(x) {
			items = append(items, e.value)
		}
	default:
		// A host DataSource's slice of integer ids ([]int, []int64, []uint32…); []byte is JSON
		// text, read above as a string.
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() != reflect.Uint8 &&
			(rv.Type().Elem().Kind() >= reflect.Int && rv.Type().Elem().Kind() <= reflect.Uint64) {
			for i := range rv.Len() {
				if e := rv.Index(i); e.CanInt() {
					items = append(items, strconv.FormatInt(e.Int(), 10))
				} else {
					items = append(items, strconv.FormatUint(e.Uint(), 10))
				}
			}
		}
	}
	ids := []any{}
	for _, item := range items {
		if id, ok := treeStoredID(item); ok && id != "" {
			ids = append(ids, id)
		}
	}
	return treeCanonical(opts, ids, fld.treeMode()), nil
}

func isListValue(v any) bool {
	_, ok := v.([]any)
	return ok
}

// knownTreeOptions is treeOptions for a caller that cannot return an error: on a failure none,
// which the entry point turns into its error (treeFailure).
func (fld *Field) knownTreeOptions() []treeOption {
	opts, err := fld.treeOptions()
	if err != nil {
		return nil
	}
	return opts
}

// DialogTree opens a tree in a selection dialog. Search keeps the entire selection intact.
func (fld *Field) DialogTree(searchable bool) *Field {
	fld.only("DialogTree", "tree")
	fld.schema.set("dialog", true).set("searchable", searchable)
	return fld
}

// RemoteTree uses a same-origin URL for display. Nodes remain authoritative on save.
func (fld *Field) RemoteTree(path string) *Field {
	if !regexp.MustCompile(`^/[a-zA-Z0-9_./-]+$`).MatchString(path) || strings.HasPrefix(path, "//") {
		panic("brume: expected a local tree path")
	}
	fld.DialogTree(true)
	fld.schema.set("treeUrl", path)
	return fld
}

// TreePage pages complete branches so selection of parents remains unambiguous.
func (fld *Field) TreePage(ctx context.Context, query string, page, size int) (map[string]any, error) {
	fld.only("TreePage", "tree")
	fld.form.useContext(ctx)
	opts, err := fld.treeOptions()
	if err != nil {
		return nil, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	page = max(1, min(page, 2000))
	size = max(1, min(size, 100))
	out := []treeOption{}
	n := 0
	for i := 0; i < len(opts); {
		j := i + 1
		for j < len(opts) && opts[j].depth > 0 {
			j++
		}
		for _, node := range opts[i:j] {
			if strings.Contains(strings.ToLower(node.label), query) {
				n++
				if n > (page-1)*size && n <= page*size {
					out = append(out, opts[i:j]...)
				}
				break
			}
		}
		i = j
	}
	return map[string]any{"options": out, "hasMore": n > page*size}, nil
}
