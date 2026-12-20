package form

import (
	"context"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/upload"
	"testing"
	"time"
)

type returningStore struct{ savingStore }

func (s *returningStore) SaveIDs(ctx context.Context, parent string, diff source.ChildDiff) ([]string, error) {
	s.saved = append(s.saved, diff)
	ids := make([]string, len(diff.Rows))
	for i, r := range diff.Rows {
		ids[i] = r.ID
		if ids[i] == "" {
			ids[i] = "42"
		}
	}
	return ids, nil
}

type trackedStore struct {
	savingStore
	parents []string
}

func (s *trackedStore) Save(ctx context.Context, parent string, diff source.ChildDiff) error {
	s.parents = append(s.parents, parent)
	return s.savingStore.Save(ctx, parent, diff)
}
func TestNestedChildren(t *testing.T) {
	lines := &returningStore{}
	lines.children = map[string][]source.Child{"5": {{ID: "7", Values: source.Record{"sku": "a"}}}}
	parts := &trackedStore{}
	parts.children = map[string][]source.Child{"7": {{ID: "8", Values: source.Record{"label": "old"}}}}
	f := New("Orders").ForRecord(source.Record{"id": int64(5)})
	f.Repeater("lines", "Lines", func(r *Form) {
		r.Text("sku", "SKU")
		r.Repeater("parts", "Parts", func(part *Form) { part.Text("label", "Label").Required() }).HasMany(parts)
	}).HasMany(lines)
	env := Env{Locale: zh, RecordKey: "5", SubmitURL: "/orders/5", FormID: "orders"}
	node, err := f.Envelope(env, "edit")
	if err != nil {
		t.Fatal(err)
	}
	contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": node}, "PageEnvelope")
	_, bad := validateSave(t, f, env, `{"lines":[{"_brume":{"key":"a","id":"7"},"parts":[{"_brume":{"key":"p","id":"9"},"label":"X"}]}]}`)
	if bad == nil {
		t.Fatal("accepted another parent's child")
	}
	_, verr := validateSave(t, f, env, `{"lines":[{"_brume":{"key":"a","id":"7"},"sku":"a","parts":[{"_brume":{"key":"p","id":"8"},"label":"new"}]},{"_brume":{"key":"b"},"sku":"b","parts":[{"_brume":{"key":"q"},"label":"added"}]}]}`)
	wantErrors(t, verr, nil)
	if err := f.SaveRelations(context.Background(), "5"); err != nil {
		t.Fatal(err)
	}
	if len(parts.parents) != 2 || parts.parents[0] != "7" || parts.parents[1] != "42" || parts.saved[0].Rows[0].Values["label"] != "new" || parts.saved[1].Rows[0].Values["label"] != "added" {
		t.Fatal(parts)
	}
	if _, exists := lines.saved[0].Rows[1].Values["parts"]; exists {
		t.Fatal("nested rows leaked into parent")
	}
}
func TestDirectExtras(t *testing.T) {
	store := &savingStore{}
	f := New("Order")
	f.RelationPicker("members", "Members", products()).Direct(store).Extra(func(e *Form) { e.Text("note", "Note") })
	_, err := validateSave(t, f, Env{Locale: zh}, `{"members":[{"id":"3","note":"OK","order_id":23}]}`)
	wantErrors(t, err, nil)
	if err := f.SaveRelations(context.Background(), "5"); err != nil {
		t.Fatal(err)
	}
	values := store.saved[0].Rows[0].Values
	if len(values) != 1 || values["note"] != "OK" {
		t.Fatal(values)
	}
}
func TestHasManyRemoteAndUpload(t *testing.T) {
	k := newUploadKit(t)
	env := archiveEnv(k, "5")
	env.OptionsURL = "/options"
	store := &savingStore{children: map[string][]source.Child{"5": {{ID: "7", Values: source.Record{"id": int64(7)}}}}}
	var seen []source.OptionContext
	f := New("Order").ForRecord(source.Record{"id": int64(5)})
	f.Repeater("lines", "Lines", func(r *Form) {
		r.File("doc", "Document")
		r.Select("customer", "Customer").Remote(customersBy(customerRows(), &seen), nil)
	}).HasMany(store)
	chain := []upload.RowRef{{Path: "lines", Key: "record:7", ID: "7"}}
	if slot, err := f.UploadSlot(env, "lines.0.doc", chain); err != nil || !slot.Editable {
		t.Fatal(slot, err)
	}
	if _, err := f.UploadSlot(env, "lines.0.doc", []upload.RowRef{{Path: "lines", Key: "record:8", ID: "8"}}); err == nil {
		t.Fatal("foreign upload target")
	}
	if _, err := options(t, f, env, `field=lines.*.customer&rowContext=[{"path":"lines","key":"record:7","id":"7"}]`); err != nil || seen[0].Record["id"] != int64(7) {
		t.Fatal(err, seen)
	}
	token, _ := k.stage(t, "test", "pdf", upload.Claims{User: "1", Form: env.FormID, Record: ptrTo("5"), Field: "lines.*.doc", Row: chain, Mime: "application/pdf", Name: "test.pdf"})
	clean, bad := validateSave(t, f, env, `{"lines":[{"_brume":{"key":"record:7","id":"7"},"customer":"1","doc":{"token":"`+token+`"}}]}`)
	wantErrors(t, bad, nil)
	if _, err := archive(f, env, clean, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.SaveRelations(context.Background(), "5"); err != nil {
		t.Fatal(err)
	}
	path, ok := store.saved[0].Rows[0].Values["doc"].(string)
	if !ok || !k.stored(t, path) {
		t.Fatal(store.saved)
	}
}

func TestHasManyPivotPicker(t *testing.T) {
	lines := &returningStore{}
	lines.children = map[string][]source.Child{"5": {{ID: "7", Values: source.Record{"id": int64(7)}}}}
	gifts := &trackedStore{}
	gifts.children = map[string][]source.Child{"7": {{ID: "2", Values: source.Record{"qty": int64(1)}}}}
	f := New("Promotion").ForRecord(source.Record{"id": int64(5)})
	f.Repeater("lines", "Lines", func(r *Form) {
		r.RelationPicker("gifts", "Gifts", products()).Pivot(gifts).Extra(func(e *Form) { e.Number("qty", "Quantity").Required() })
	}).HasMany(lines)
	env := productEnv()
	env.RecordKey = "5"
	node, err := f.Envelope(env, "edit")
	if err != nil {
		t.Fatal(err)
	}
	contract.Assert(t, map[string]any{"schemaVersion": "0.4.0", "page": node}, "PageEnvelope")
	doc, err := options(t, f, env, `field=lines.*.gifts&value[]=2&rowContext=[{"path":"lines","key":"record:7","id":"7"}]`)
	if err != nil {
		t.Fatal(err)
	}
	contract.Assert(t, doc, "PickerSearchResponse")
	_, bad := validateSave(t, f, env, `{"lines":[{"_brume":{"key":"record:7","id":"7"},"gifts":[{"id":"3","qty":2}]}]}`)
	wantErrors(t, bad, nil)
	if err := f.SaveRelations(context.Background(), "5"); err != nil {
		t.Fatal(err)
	}
	if len(gifts.saved) != 1 || gifts.parents[0] != "7" || gifts.saved[0].Removed[0] != "2" || gifts.saved[0].Rows[0].ID != "3" {
		t.Fatal(gifts.saved)
	}
}

type permanentChildren struct{ savingStore }

func (*permanentChildren) PurgesChildren() bool { return true }
func TestRemovedChildFiles(t *testing.T) {
	k := newUploadKit(t)
	env := archiveEnv(k, "5")
	path := "brume/brume.products/old.pdf"
	k.put(t, path)
	store := &permanentChildren{}
	store.children = map[string][]source.Child{"5": {{ID: "7", Values: source.Record{"doc": path}}}}
	f := New("Order").ForRecord(source.Record{"id": int64(5)})
	f.Repeater("lines", "Lines", func(r *Form) { r.File("doc", "Doc") }).HasMany(store)
	files, err := f.FilesForDelete(context.Background(), f.Record(), "5")
	if err != nil || len(files) != 1 || files[0] != path {
		t.Fatal(files, err)
	}
	clean, bad := validateSave(t, f, env, `{"lines":[]}`)
	wantErrors(t, bad, nil)
	if _, err := archive(f, env, clean, context.Canceled); err == nil || !k.stored(t, path) {
		t.Fatal("rollback lost file", err)
	}
	if _, err := archive(f, env, clean, nil); err != nil || k.stored(t, path) {
		t.Fatal("commit kept file", err)
	}
}

func TestPivotExtraOptions(t *testing.T) {
	store := &savingStore{}
	store.children = map[string][]source.Child{"5": {{ID: "2", Values: source.Record{"qty": int64(5)}}}}
	var seen []source.OptionContext
	f := New("Order").ForRecord(source.Record{"id": int64(5)})
	f.RelationPicker("gifts", "Gifts", products()).Pivot(store).Extra(func(e *Form) {
		e.Select("customer", "Customer").Remote(customersBy(customerRows(), &seen), nil)
	})
	env := productEnv()
	env.RecordKey = "5"
	const ancestors = `&ancestorSources=[{"path":"gifts","rowContext":[],"depends":{}}]`
	const row = `field=gifts.*.customer&rowContext=[{"path":"gifts","key":"2","id":"2"}]`
	if _, err := options(t, f, env, row+ancestors); err != nil || len(seen) != 1 || seen[0].Record["qty"] != int64(5) {
		t.Fatal(err, seen)
	}
	for _, query := range []string{row + `&ancestorSources=[{"path":"other","rowContext":[],"depends":{}}]`, `field=gifts.*.customer&rowContext=[{"path":"gifts","key":"999","id":"999"}]` + ancestors} {
		if _, err := options(t, f, env, query); err == nil {
			t.Fatal(query)
		}
	}
	if _, err := validateSave(t, f, env, `{"gifts":[{"id":"2","customer":"999"}]}`); err == nil {
		t.Fatal("invalid extra accepted")
	}
}

func TestDraftAttachmentRenewal(t *testing.T) {
	k := newUploadKit(t)
	env := archiveEnv(k, "5")
	f := New("Apply").Steps()
	f.Section("Photo", func(f *Form) { f.Image("photo", "Photo"); f.Password("pass", "Pass") })
	token, name := k.stage(t, "test", "png", upload.Claims{User: "1", Form: env.FormID, Record: ptrTo("5"), Field: "photo", Mime: "image/png", Name: "face.png"})
	raw := map[string]any{"photo": map[string]any{"token": token}, "pass": "secret"}
	until := archiveNow.Add(30 * 24 * time.Hour)
	saved, previews, err := f.DraftWithUploads("section-1", raw, env, until, func(s string) string { return "/preview/" + s })
	if err != nil || len(previews) != 1 || saved["pass"] != nil {
		t.Fatal(err, saved)
	}
	contract.Assert(t, previews["photo"], "UploadTempResponse")
	k.Now = func() time.Time { return archiveNow.Add(2 * time.Hour) }
	if err := k.Temp.Clean(k.Clock(), k.TTL); err != nil || !k.Temp.Exists(name) {
		t.Fatal(err)
	}
	_, previews, err = f.DraftWithUploads("section-1", saved, env, time.Time{}, nil)
	if err != nil || len(previews) != 1 {
		t.Fatal(err, previews)
	}
	env.User = archiveUser("other")
	filtered, previews, err := f.DraftWithUploads("section-1", saved, env, time.Time{}, nil)
	if err != nil || len(previews) != 0 || filtered["photo"] != nil {
		t.Fatal("foreign draft upload accepted")
	}
	env.User = archiveUser("1")
	k.Now = func() time.Time { return until.Add(time.Minute) }
	filtered, _, err = f.DraftWithUploads("section-1", saved, env, time.Time{}, nil)
	if err != nil || filtered["photo"] != nil {
		t.Fatal("expired upload")
	}
}

func TestPivotAttachment(t *testing.T) {
	k := newUploadKit(t)
	env := archiveEnv(k, "5")
	env.OptionsURL = "/opts"
	f := New("Order").ForRecord(source.Record{"id": int64(5)})
	store := &savingStore{}
	f.RelationPicker("gifts", "Gifts", products()).Pivot(store).Extra(func(e *Form) { e.File("attachment", "File") })
	chain := []upload.RowRef{{Path: "gifts", Key: "2", ID: "2"}}
	slot, err := f.UploadSlot(env, "gifts.0.attachment", chain)
	if err != nil || !slot.Editable {
		t.Fatal(slot, err)
	}
	token, _ := k.stage(t, "test", "pdf", upload.Claims{User: "1", Form: env.FormID, Field: slot.Path, Row: chain, Record: ptrTo("5"), Mime: "application/pdf", Name: "a.pdf"})
	clean, bad := validateSave(t, f, env, `{"gifts":[{"id":"2","attachment":{"token":"`+token+`"}}]}`)
	wantErrors(t, bad, nil)
	if _, err := archive(f, env, clean, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.SaveRelations(context.Background(), "5"); err != nil {
		t.Fatal(err)
	}
	if !k.stored(t, store.saved[0].Rows[0].Values["attachment"].(string)) {
		t.Fatal("file missing")
	}
}

func TestChildJSONPicker(t *testing.T) {
	store := &savingStore{}
	f := New("O")
	f.Repeater("lines", "L", func(r *Form) { r.RelationPicker("parts", "P", products()) }).HasMany(store)
	env := Env{Locale: zh, OptionsURL: productOptions, SubmitURL: "/orders", FormID: "orders"}
	envelopeJSON(t, f, env, "create")
	_, bad := validateSave(t, f, env, `{"lines":[{"_brume":{"key":"x"},"parts":[{"id":"99"}]}]}`)
	if bad == nil {
		t.Fatal("unknown product accepted")
	}
	_, bad = validateSave(t, f, env, `{"lines":[{"_brume":{"key":"x"},"parts":[{"id":"2"}]}]}`)
	if bad != nil {
		t.Fatal(bad)
	}
	if err := f.SaveRelations(context.Background(), "5"); err != nil {
		t.Fatal(err)
	}
	if got := store.saved[0].Rows[0].Values["parts"]; got != `[{"id":"2"}]` {
		t.Fatal(got)
	}
}

func TestPivotJSONPicker(t *testing.T) {
	store := &savingStore{}
	f := New("Promo")
	f.RelationPicker("products", "Products", products()).Pivot(store).Extra(func(r *Form) { r.RelationPicker("gifts", "Gifts", products()) })
	env := productEnv()
	envelopeJSON(t, f, env, "create")
	_, bad := validateSave(t, f, env, `{"products":[{"id":"2","gifts":[{"id":"3"}]}]}`)
	if bad != nil {
		t.Fatal(bad)
	}
	if err := f.SaveRelations(context.Background(), "5"); err != nil {
		t.Fatal(err)
	}
	if got := store.saved[0].Rows[0].Values["gifts"]; got != `[{"id":"3"}]` {
		t.Fatal(got)
	}
}

// A newly selected pivot also has an identity before the first link is saved.
// Returning another ID must never redirect a nested write to a different resource.
type invalidOwnerIDs struct {
	savingStore
	ids []string
}

func (s *invalidOwnerIDs) SaveIDs(context.Context, string, source.ChildDiff) ([]string, error) {
	return s.ids, nil
}

func TestRejectUnstableOwnerIDs(t *testing.T) {
	for name, ids := range map[string][]string{"missing": nil, "empty": {"", "3"}, "duplicate": {"2", "2"}, "changed": {"2", "4"}} {
		t.Run(name, func(t *testing.T) {
			owner := &invalidOwnerIDs{ids: ids}
			parts := &trackedStore{}
			f := New("Order")
			f.RelationPicker("boxes", "Boxes", products()).Pivot(owner).Extra(func(e *Form) {
				e.Repeater("parts", "Parts", func(p *Form) { p.Text("name", "Name") }).HasMany(parts)
			})
			_, verr := validateSave(t, f, productEnv(), `{"boxes":[{"id":"2","parts":[{"_brume":{"key":"a"},"name":"one"}]},{"id":"3","parts":[{"_brume":{"key":"b"},"name":"two"}]}]}`)
			wantErrors(t, verr, nil)
			if err := f.SaveRelations(context.Background(), "1"); err == nil || len(parts.parents) > 0 {
				t.Fatalf("invalid owner IDs %v: %v, wrote under %v", ids, err, parts.parents)
			}
		})
	}
}

func TestRejectModelChildWithoutStableOwner(t *testing.T) {
	for _, kind := range []string{"JSONRows", "JSONPicker", "HasMany", "Pivot", "Direct", "ReadOnlyBelongsTo"} {
		for _, child := range []string{"HasMany", "Pivot", "Direct"} {
			t.Run(kind+"/"+child, func(t *testing.T) {
				f := New("Order")
				store := &savingStore{}
				fields := func(r *Form) {
					switch child {
					case "HasMany":
						r.Repeater("parts", "Parts", func(p *Form) { p.Text("name", "Name") }).HasMany(store)
					case "Pivot":
						r.RelationPicker("parts", "Parts", products()).Pivot(store)
					case "Direct":
						r.RelationPicker("parts", "Parts", products()).Direct(store)
					}
				}
				switch kind {
				case "JSONRows":
					f.Repeater("boxes", "Boxes", fields)
				case "HasMany":
					f.Repeater("boxes", "Boxes", fields).HasMany(store)
				case "JSONPicker":
					f.RelationPicker("boxes", "Boxes", products()).Extra(fields)
				case "Pivot":
					f.RelationPicker("boxes", "Boxes", products()).Pivot(store).Extra(fields)
				case "Direct":
					f.RelationPicker("boxes", "Boxes", products()).Direct(store).Extra(fields)
				case "ReadOnlyBelongsTo":
					f.RelationPicker("boxes", "Boxes", products()).Multiple(false).BelongsTo("box_id").Extra(fields)
				}
				if f.CheckResource() == nil {
					t.Fatal("accepted model child without stable owner")
				}
			})
		}
	}
}
