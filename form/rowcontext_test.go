package form

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/upload"
)

// TestRowRemoteDependencies: a remote field's dependsOn resolves through the templates, a Row
// path against its own row (DeclarationRegistry::resolve).
func TestRowRemoteDependencies(t *testing.T) {
	src := source.Options(func(context.Context, source.OptionContext) (source.DataSource, error) { return nil, nil }, "name")
	for _, c := range []struct {
		name string
		deps map[string]Path
		root bool // the remote field is at the root
		want any
	}{
		{"row sibling", map[string]Path{"k": Row("kind")}, false, nil},
		{"root field from a row", map[string]Path{"k": Root("region")}, false, nil},
		{"unknown row field", map[string]Path{"k": Row("nope")}, false, "brume: Unknown declaration dependency: items.*.nope"},
		{"unknown root field", map[string]Path{"k": Root("kind")}, false, "brume: Unknown declaration dependency: kind"},
		{"row path at the root", map[string]Path{"k": Row("kind")}, true, "brume: Row condition requires explicit row context."},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := New("x")
			f.Text("region", "")
			f.Repeater("items", "明細", func(r *Form) {
				r.Text("kind", "")
				if !c.root {
					r.Select("c", "").RemoteWith(src, c.deps)
				}
			})
			if c.root {
				f.Select("c", "").RemoteWith(src, c.deps)
			}
			defer func() {
				if r := recover(); r != c.want {
					t.Errorf("panic %v, want %v", r, c.want)
				}
			}()
			f.check(false)
		})
	}
	defer func() {
		if r := recover(); r != "brume: Invalid source dependency." {
			t.Errorf("panic %v", r)
		}
	}()
	New("x").Select("c", "").RemoteWith(src, map[string]Path{"k": {}})
}

// TestRowUploadSlot: UploadSlot matches a concrete path against the templates and resolves the
// row chain against the stored rows; a form with uploads only in rows renders without FormID.
func TestRowUploadSlot(t *testing.T) {
	rec := source.Record{"id": 1, "items": `[{"_brume":{"key":"A"},"lines":[{"_brume":{"key":"L"}}]},{"x":1}]`}
	f := New("x").ForRecord(rec)
	f.Repeater("items", "明細", func(r *Form) {
		r.Image("photo", "").MaxSize(10)
		r.Repeater("lines", "行", func(l *Form) { l.Markdown("note", "").Images() })
	})
	f.Repeater("locked", "鎖", func(r *Form) { r.File("doc", "") }).ReadOnly()
	env := Env{RecordKey: "1"}
	chain := func(links ...string) []upload.RowRef {
		var out []upload.RowRef
		for i := 0; i < len(links); i += 2 {
			out = append(out, upload.RowRef{Path: links[i], Key: links[i+1]})
		}
		return out
	}
	s, err := f.UploadSlot(env, "items.10.photo", chain("items", "A"))
	if err != nil || s.Path != "items.*.photo" || !reflect.DeepEqual(s.Row, chain("items", "A")) || !s.Editable || s.MaxSize != 10*1024 {
		t.Errorf("photo %+v %v", s, err)
	}
	s, err = f.UploadSlot(env, "items.0.lines.3.note", chain("items", "NEW", "items.*.lines", "M"))
	if err != nil || s.Path != "items.*.lines.*.note" || !s.Editor || !s.Images {
		t.Errorf("note %+v %v", s, err)
	}
	if s, err := f.UploadSlot(env, "locked.0.doc", chain("locked", "K")); err != nil || s.Editable {
		t.Errorf("locked %+v %v", s, err)
	}
	if got := f.MaxUploadSize(); got != 10*1024*1024 {
		t.Errorf("max %d", got)
	}
	// The legacy row's key, as the form page hashes it.
	values, err := f.values(rec, env)
	if err != nil {
		t.Fatal(err)
	}
	legacy := values["items"].([]any)[1].(*obj).vals["_brume"].(*obj).vals["key"].(string)
	if _, err := f.UploadSlot(env, "items.1.photo", chain("items", legacy)); err != nil {
		t.Errorf("legacy key: %v", err)
	}
	for _, c := range []struct {
		path  string
		chain []upload.RowRef
		want  error
	}{
		{"items.01.photo", chain("items", "A"), ErrUnknownUploadField},
		{"items.*.photo", chain("items", "A"), ErrUnknownUploadField},
		{"items.photo", nil, ErrUnknownUploadField},
		{"items.0.photo", nil, ErrInvalidRowContext},
		{"items.0.photo", chain("lines", "A"), ErrInvalidRowContext},
		{"items.0.lines.0.note", chain("items", "A"), ErrInvalidRowContext},
		{"items.0.photo", chain("items", ""), ErrInvalidRowContext},
	} {
		if _, err := f.UploadSlot(env, c.path, c.chain); !errors.Is(err, c.want) {
			t.Errorf("%s %v: %v, want %v", c.path, c.chain, err, c.want)
		}
	}

	// Stored rows Go cannot read are an error, not a refusal.
	bad := New("x").ForRecord(source.Record{"items": "{"})
	bad.Repeater("items", "明細", func(r *Form) { r.Image("photo", "") })
	if _, err := bad.UploadSlot(env, "items.0.photo", chain("items", "A")); err == nil || errors.Is(err, ErrInvalidRowContext) {
		t.Errorf("broken storage: %v", err)
	}

	// Only row uploads: the page renders without a FormID (Form::needsStableId).
	g := New("x")
	g.Repeater("items", "明細", func(r *Form) { r.Image("photo", "") })
	if _, err := g.Envelope(Env{Locale: "zh_TW", SubmitURL: "/admin/x"}, "create"); err != nil {
		t.Fatal(err)
	}
}

// TestStoredFilesWalksRows: deleting a record deletes the files of every stored row, nested ones
// too; rows Go cannot read hold none.
func TestStoredFilesWalksRows(t *testing.T) {
	f := New("x")
	f.Image("cover", "")
	f.Repeater("items", "明細", func(r *Form) {
		r.MultipleImage("photos", "")
		r.Repeater("lines", "行", func(l *Form) { l.File("doc", "") })
	})
	f.Repeater("broken", "壞", func(r *Form) { r.Image("p", "") })
	rec := source.Record{
		"cover":  "a/cover.png",
		"items":  `[{"_brume":{"key":"A"},"photos":["a/1.png","/abs.png"],"lines":[{"doc":"a/d.pdf"}]},{"photos":["a/2.png"]}]`,
		"broken": "{",
	}
	if got := f.StoredFiles(rec); !reflect.DeepEqual(got, []string{"a/cover.png", "a/1.png", "a/d.pdf", "a/2.png"}) {
		t.Errorf("stored %v", got)
	}
}

func TestJSONPickerAttachmentScope(t *testing.T) {
	f := New("x")
	f.RelationPicker("p", "P", products()).Extra(func(e *Form) {
		e.Image("photo", "Photo")
		e.Markdown("body", "Body").Images()
		e.Select("c", "C").Remote(products(), nil)
	})
	env := Env{Locale: zh}
	f.Envelope(env, "create")
	for _, name := range []string{"photo", "body"} {
		chain := []upload.RowRef{{Path: "p", ID: "2", Key: "2"}}
		slot, err := f.UploadSlot(env, "p.0."+name, chain)
		if err != nil || !slot.Editable || (name == "body" && !slot.Images) {
			t.Fatal(slot, err)
		}
		chain[0].ID = "3"
		if _, err = f.UploadSlot(env, "p.0."+name, chain); err == nil {
			t.Fatal("accepted mismatched selection")
		}
	}
}

func TestNestedPickerUploadContext(t *testing.T) {
	f := New("x")
	f.RelationPicker("a", "A", products()).Extra(func(e *Form) {
		e.RelationPicker("b", "B", products()).Extra(func(inner *Form) { inner.Image("photo", "Photo") })
	})
	env := Env{Locale: zh}
	f.Envelope(env, "create")
	chain := []upload.RowRef{{Path: "a", ID: "2", Key: "2"}, {Path: "a.*.b", ID: "2", Key: "2"}}
	prefix := map[string]any{"path": "a", "key": "2", "id": "2"}
	ancestors := []any{map[string]any{"path": "a", "rowContext": []any{}, "depends": map[string]any{}}, map[string]any{"path": "a.*.b", "rowContext": []any{prefix}, "depends": map[string]any{}}}
	slot, err := f.UploadSlotWithAncestors(env, "a.0.b.0.photo", chain, ancestors)
	if err != nil || !slot.Editable {
		t.Fatal(slot, err)
	}
	prefix["key"] = "3"
	if _, err = f.UploadSlotWithAncestors(env, "a.0.b.0.photo", chain, ancestors); err == nil {
		t.Fatal("accepted mismatched picker prefix")
	}
}

func TestPickerRepeaterAttachment(t *testing.T) {
	f := New("x")
	f.RelationPicker("a", "A", products()).Extra(func(e *Form) {
		e.Repeater("lines", "Lines", func(inner *Form) { inner.Image("photo", "Photo") })
	})
	env := Env{Locale: zh}
	f.Envelope(env, "create")
	chain := []upload.RowRef{{Path: "a", ID: "2", Key: "2"}, {Path: "a.*.lines", Key: "new"}}
	slot, err := f.UploadSlot(env, "a.0.lines.0.photo", chain)
	if err != nil || !slot.Editable {
		t.Fatal(slot, err)
	}
}
