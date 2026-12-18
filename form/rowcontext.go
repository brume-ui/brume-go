package form

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/upload"
)

// A row context names one repeater row of the page by its chain: a link per repeater the row
// sits in, outermost first, each the repeater's template and the row's key (brume-laravel's
// FormOptionContext). The upload and options endpoints receive it as the rowContext parameter
// and resolve it against the declarations and the record's stored rows.

// chainLink is one item of a submitted row context (FormOptionContext::chain): id is set only
// when the item carried one (a relation row; never valid for a JSON repeater row).
type chainLink struct {
	path, key string
	id        *string
}

// ErrInvalidRowContext is UploadSlot's answer to a row context that does not name a row of the
// field: a 422 "Invalid options context." under rowContext.
var ErrInvalidRowContext = errors.New("brume: invalid row context")

// ErrUnknownUploadField is UploadSlot's answer to a path that is no upload, markdown or rich
// text field of the form: a 422 "Invalid upload field." under field.
var ErrUnknownUploadField = errors.New("brume: unknown upload field")

// parseChain is FormOptionContext::chain: v must be a list of objects whose keys are only path,
// key and id, path and key strings, id a string when present. ok is false otherwise.
func parseChain(v any) ([]chainLink, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]chainLink, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, false
		}
		for k := range m {
			if k != "path" && k != "key" && k != "id" {
				return nil, false
			}
		}
		path, okPath := m["path"].(string)
		key, okKey := m["key"].(string)
		if !okPath || !okKey {
			return nil, false
		}
		link := chainLink{path: path, key: key}
		if raw, has := m["id"]; has {
			id, ok := raw.(string)
			if !ok {
				return nil, false
			}
			link.id = &id
		}
		out = append(out, link)
	}
	return out, true
}

// ParseRowContext reads a decoded rowContext parameter (a JSON list) as a row chain. ok is false
// for anything FormOptionContext::chain refuses and for a link with an empty id.
// Resolution checks the supplied identities against the parent record.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.
func ParseRowContext(v any) ([]upload.RowRef, bool) {
	links, ok := parseChain(v)
	if !ok {
		return nil, false
	}
	out := make([]upload.RowRef, len(links))
	for i, l := range links {
		if l.id != nil && *l.id == "" {
			return nil, false
		}
		out[i] = upload.RowRef{Path: l.path, Key: l.key}
		if l.id != nil {
			out[i].ID = *l.id
		}
	}
	return out, true
}

// linksOf is a token chain as chain links.
func linksOf(chain []upload.RowRef) []chainLink {
	out := make([]chainLink, len(chain))
	for i, r := range chain {
		out[i] = chainLink{path: r.Path, key: r.Key}
		if r.ID != "" {
			out[i].id = &r.ID
		}
	}
	return out
}

// rowAt is FormOptionContext::row for JSON repeater rows: the stored row that chain names for a
// declaration sitting in the repeaters d.parents (nil at the root; an empty row for a key not in
// storage, a new row), and whether one of those repeaters is not editable for the record. The
// chain must have one link per parent, each link's path the parent's template, its key a string
// of 1 to 512 bytes and no id; else ErrInvalidRowContext. Stored rows Go cannot read are an
// error (a 500). recordKey is the key legacy rows hash (nil on create).
func (f *Form) rowAt(ctx context.Context, d declared, chain []chainLink, recordKey *string) (*obj, source.Record, bool, error) {
	return f.walkRows(ctx, d, chain, recordKey, 0, f.root().record, false)
}

// walkRows resumes at the first repeater following a verified picker selection.
func (f *Form) walkRows(ctx context.Context, d declared, chain []chainLink, recordKey *string, start int, rec source.Record, locked bool) (*obj, source.Record, bool, error) {
	r := f.root()
	if len(chain) != len(d.parents) {
		return nil, nil, false, ErrInvalidRowContext
	}
	decls := r.declarations()
	var row *obj
	if start > 0 {
		row = ordered(map[string]any(rec)).(*obj)
	}
	owner := recordKey
	if ctx == nil {
		ctx = context.Background()
	}
	ancestors := []rowRef{}
	for i, parent := range d.parents {
		link := chain[i]
		if i < start {
			ref := rowRef{Path: parent, Key: link.key}
			if link.id != nil {
				ref.ID = *link.id
			}
			ancestors = append(ancestors, ref)
			continue
		}
		if link.path != parent || link.key == "" || len(link.key) > maxRowKey {
			return nil, nil, false, ErrInvalidRowContext
		}
		container := declaredAt(decls, parent)
		locked = locked || !container.isEditable(rec)
		if container.relation() == relRepeater {
			rec = nil
			ref := rowRef{Path: parent, Key: link.key}
			if link.id != nil {
				if owner == nil || *link.id == "" || link.key != "record:"+*link.id {
					return nil, nil, false, ErrInvalidRowContext
				}
				children, err := container.childStore().Children(ctx, *owner, container.orderColumn())
				if err != nil {
					return nil, nil, false, wrapFieldErr(err, parent)
				}
				for _, child := range children {
					if child.ID == *link.id {
						if rec != nil {
							return nil, nil, false, ErrInvalidRowContext
						}
						rec = child.Values
						if rec == nil {
							rec = source.Record{}
						}
					}
				}
				if rec == nil {
					return nil, nil, false, ErrInvalidRowContext
				}
				ref.ID = *link.id
			}
			owner = link.id
			row = newObj()
			if rec != nil {
				row = ordered(map[string]any(rec)).(*obj)
			}
			ancestors = append(ancestors, ref)
			continue
		}
		if container.typ == "relation" || link.id != nil {
			return nil, nil, false, ErrInvalidRowContext
		}
		var stored any
		switch {
		case row != nil:
			stored = objLookup(row, container.columnName())
		case r.record != nil && container.value != nil:
			stored = container.value(r.record)
		case r.record != nil:
			stored = storedAt(r.record, container.columnName())
		}
		rows, err := hydrateOrdered(stored, r, recordKey, parent, ancestors)
		if err != nil {
			return nil, nil, false, wrapFieldErr(err, parent)
		}
		row = newObj()
		for _, candidate := range rows {
			if candidate.vals["_brume"].(*obj).vals["key"] == link.key {
				row = candidate
				break
			}
		}
		ancestors = append(ancestors, rowRef{Path: parent, Key: link.key})
	}
	return row, rec, locked, nil
}

// declaredAt is the field declared at template, or nil.
func declaredAt(decls []declared, template string) *Field {
	for _, d := range decls {
		if d.template == template {
			return d.fld
		}
	}
	return nil
}

// formRecordKey is the record key the form's legacy row keys hash, as the form page computes it
// (nil on create).
func (f *Form) formRecordKey(env Env) *string {
	r := f.root()
	if r.record == nil {
		return nil
	}
	key := env.RecordKey
	if key == "" {
		key = phpval.String(recordKey(env, r.record))
	}
	return &key
}

// concreteTemplate matches a concrete path against a template, each "*" standing for a row
// index without leading zeros (UploadContext::resolve).
func concreteTemplate(template, path string) bool {
	t, p := strings.Split(template, "."), strings.Split(path, ".")
	if len(t) != len(p) {
		return false
	}
	for i := range t {
		switch {
		case t[i] != "*":
			if t[i] != p[i] {
				return false
			}
		case !isDigits(p[i]) || len(p[i]) > 1 && p[i][0] == '0':
			return false
		}
	}
	return true
}

// sameChain reports whether a token's chain is exactly the row's (TempUploads::claim).
func sameChain(a []upload.RowRef, b []rowRef) bool {
	return slices.EqualFunc(a, b, func(x upload.RowRef, y rowRef) bool { return x.Path == y.Path && x.Key == y.Key && x.ID == y.ID })
}

// rowsKey identifies a repeater's rows in one record: its template and the chain of the row
// holding it (empty at the root).
func rowsKey(template string, chain []rowRef) string {
	return string(must(json.Marshal([]any{template, chainOrEmpty(chain)})))
}

// chainKey identifies a row by its chain.
func chainKey(chain []rowRef) string {
	return string(must(json.Marshal(chainOrEmpty(chain))))
}

func chainOrEmpty(chain []rowRef) []rowRef {
	if chain == nil {
		return []rowRef{}
	}
	return chain
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err) // strings only: unreachable
	}
	return b
}
