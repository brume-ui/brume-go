package brume

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

type materialDialogs struct{ *productsResource }

func (m materialDialogs) EditableRows(*http.Request) func(source.Record) bool {
	return func(rec source.Record) bool { return rec["name"] != "locked" }
}

func dialogEnv(t *testing.T, grants abilities) uploadEnv {
	t.Helper()
	e := newUploadEnv(t, admin, grants, source.Record{"name": "one"}, source.Record{"name": "locked"})
	e.res.fields = func(f *form.Form) {
		f.Text("name", "Name").Required()
		f.Select("customer_id", "Customer").Remote(customerChoices(), nil).Required()
		f.Image("cover", "Cover")
		f.Repeater("faqs", "FAQ", func(row *form.Form) { row.Text("question", "Question").Required() })
	}
	e.a.Resource("/materials", "Materials", materialDialogs{e.res}, PermissionKey("products"), DialogFormTools("materials", "Edit materials", "Add product"))
	return e
}

func TestDialogFormTools(t *testing.T) {
	for _, mode := range []string{"create", "edit"} {
		t.Run(mode, func(t *testing.T) {
			e := dialogEnv(t, productAbilities)
			const base = "/admin/materials"
			list := pageOf(t, do(e.a, "GET", base, inertiaHdr))
			contract.Assert(t, list.Props["envelope"], "PageEnvelope")
			pg := envelopePage(t, list)
			add := pg["toolbar"].([]any)[0].(map[string]any)
			tool := pg["rowTools"].([]any)[0].(map[string]any)
			rows := pg["rows"].([]any)
			if add["type"] != "dialogForm" || add["url"] != base+"/create" || tool["kind"] != "dialogForm" || tool["key"] != "materials" {
				t.Fatal(add, tool)
			}
			edit := rows[0].(map[string]any)["_meta"].(map[string]any)["tools"].(map[string]any)["materials"].(string)
			locked, _ := rows[1].(map[string]any)["_meta"].(map[string]any)
			if edit != base+"/1/edit" || locked["tools"] != nil {
				t.Fatal(rows)
			}
			target, endpoint, method, id := edit, base+"/1", "PUT", int64(1)
			if mode == "create" {
				target, endpoint, method, id = add["url"].(string), base, "POST", 3
			}
			open := func() map[string]any {
				w := do(e.a, "GET", target, formHdr)
				if w.Code != 200 || !varies(w) {
					t.Fatalf("GET %s: %d %v %s", target, w.Code, w.Header(), w.Body)
				}
				body := jsonBody(t, w)
				contract.Assert(t, body, "PageEnvelope")
				return body["page"].(map[string]any)
			}
			open()
			opts := do(e.a, "GET", endpoint+"/_brume/form-options?field=customer_id", formHdr)
			if opts.Code != 200 || !strings.Contains(opts.Body.String(), "Ann") {
				t.Fatal(opts.Code, opts.Body)
			}
			upload := func() string { return uploadPNG(t, e.a, endpoint+"/_brume/upload", "cover")["token"].(string) }
			// Closing the dialog makes no save request. The abandoned upload expires.
			upload()
			old := time.Now().Add(-48 * time.Hour)
			for _, entry := range mustReadDir(t, e.temp) {
				if err := os.Chtimes(filepath.Join(e.temp, entry), old, old); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.a.CleanUploads(context.Background()); err != nil || len(mustReadDir(t, e.temp)) != 0 {
				t.Fatal("temporary upload", err)
			}
			if len(e.src.rows) != 2 || e.src.row(1)["cover"] != nil || len(e.storedFiles(t)) != 0 {
				t.Fatal(e.src.rows)
			}
			open()
			tok := upload()
			faq := map[string]any{"_brume": map[string]any{"key": "q"}, "question": ""}
			values := map[string]any{"name": "changed", "cover": map[string]any{"token": tok}, "customer_id": "2", "faqs": []any{faq}}
			save := func(want int) map[string]any {
				t.Helper()
				w := withTokenBody(e.a, method, endpoint, saveBody(values), formHdr)
				if w.Code != want {
					t.Fatalf("%d wanted %d %s", w.Code, want, w.Body)
				}
				return jsonBody(t, w)
			}
			if errs := save(422)["errors"].(map[string]any); errs["faqs.0.question"] == nil {
				t.Fatal(errs)
			}
			faq["question"] = "Tea?"
			values["customer_id"] = "999"
			if errs := save(422)["errors"].(map[string]any); errs["customer_id"] == nil {
				t.Fatal(errs)
			}
			if len(e.src.rows) != 2 || e.src.row(1)["name"] != "one" || len(e.storedFiles(t)) != 0 {
				t.Fatal(e.src.rows)
			}
			values["customer_id"] = "2"
			saved := save(200)
			contract.Assert(t, saved, "FormSubmitResponse")
			stored := e.src.row(id)
			if stored["name"] != "changed" || fmt.Sprint(stored["customer_id"]) != "2" || !strings.Contains(fmt.Sprint(stored["faqs"]), "Tea?") || !e.stored(fmt.Sprint(stored["cover"])) || len(e.storedFiles(t)) != 1 || len(mustReadDir(t, e.temp)) != 0 {
				t.Fatal(stored)
			}
			target = fmt.Sprintf("%s/%d/edit", base, id)
			if got := open()["values"].(map[string]any); got["name"] != "changed" || got["cover"] == nil {
				t.Fatal(got)
			}
			save(422) // a successful submission consumes the token
		})
	}
}

func TestDialogFormToolsAuthorization(t *testing.T) {
	grants := abilities{"products.view": true, "products.update": true, "products.create": true}
	e := dialogEnv(t, grants)
	const base = "/admin/materials"
	check := func(id, method, path string) {
		t.Helper()
		u := base + id
		for _, get := range []string{u + path, u + "/_brume/form-options?field=customer_id"} {
			if w := do(e.a, "GET", get, formHdr); w.Code != 403 {
				t.Fatalf("GET %s: %d %s", get, w.Code, w.Body)
			}
		}
		if w := postUpload(e.a, u+"/_brume/upload", part{name: "field", content: "cover"}, part{name: "file", filename: "x.png", content: string(pngFile(t, 0))}); w.Code != 403 {
			t.Fatalf("upload %s: %d %s", u, w.Code, w.Body)
		}
		if w := withTokenBody(e.a, method, u, saveBody(map[string]any{"name": "changed", "customer_id": "2"}), formHdr); w.Code != 403 {
			t.Fatalf("%s %s: %d %s", method, u, w.Code, w.Body)
		}
	}
	check("/2", "PUT", "/edit") // row policy
	// The form was opened while authorized. Revoke permission before the
	// upload, remote lookup and save. No stale page grants access.
	if w := do(e.a, "GET", base+"/1/edit", formHdr); w.Code != 200 {
		t.Fatal(w.Body)
	}
	delete(grants, "products.update")
	delete(grants, "products.create")
	list := envelopePage(t, pageOf(t, do(e.a, "GET", base, inertiaHdr)))
	if list["rowTools"] != nil || list["toolbar"] != nil || list["resource"] != nil {
		t.Fatalf("unexpected entry points: %v", list)
	}
	check("/1", "PUT", "/edit")
	check("", "POST", "/create")
	if len(mustReadDir(t, e.temp)) != 0 || len(e.src.rows) != 2 || e.src.row(1)["name"] != "one" || e.src.row(2)["name"] != "locked" {
		t.Fatal(e.src.rows)
	}
}

func TestDialogFormToolsDeclaration(t *testing.T) {
	for _, uri := range []string{"//external.test", "https://external.test", "/../escape", "/x?redirect=bad", "/a\\b"} {
		t.Run(uri, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("expected invalid resource path")
				}
			}()
			a := newTestAdmin(t, testConfig(admin))
			a.Resource(uri, "Materials", &productsResource{}, DialogFormTools("edit", "Edit", "Add"))
		})
	}
	for _, drafts := range []bool{true, false} {
		f := form.New("Steps").Steps(drafts)
		f.Section("Step", func(s *form.Form) { s.Text("name", "Name") })
		if err := f.CheckDialogForm(); err == nil || !strings.Contains(err.Error(), "Steps") {
			t.Fatal(err)
		}
	}

	for kind, fields := range map[string]func(*form.Form){
		"file":     func(f *form.Form) { f.File("doc", "Doc") },
		"remote":   func(f *form.Form) { f.Select("customer", "Customer").Remote(customerChoices(), nil) },
		"repeater": func(f *form.Form) { f.Repeater("items", "Items", func(r *form.Form) { r.Text("sku", "SKU") }) },
		"picker":   func(f *form.Form) { f.RelationPicker("people", "People", customerChoices()) },
	} {
		for _, mode := range []string{"quick", "row", "batch", "tool"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				defer func() {
					if got := recover(); !strings.Contains(fmt.Sprint(got), "flat fields only") {
						t.Fatalf("unexpected declaration result %v", got)
					}
				}()
				g := grid.New("Items")
				switch mode {
				case "quick":
					g.QuickCreate(fields)
				case "row":
					g.RowAction("a", "A").Form(fields, "", "")
				case "batch":
					g.BatchAction("a", "A").Form(fields, "", "")
				case "tool":
					g.Tool("a", "A").Form(fields, "", "")
				}
			})
		}
	}
}

func TestDialogFormToolsPrefix(t *testing.T) {
	cfg := testConfig(admin)
	cfg.Prefix = "/back"
	a := newTestAdmin(t, cfg)
	a.Resource("shop/orders", "Orders", &ordersResource{src: newMemSource(source.Record{"customer": "Bob"})}, DialogFormTools("materials", "Edit", "Create"))
	pg := envelopePage(t, pageOf(t, do(a, "GET", "/back/shop/orders", inertiaHdr)))
	add := pg["toolbar"].([]any)[0].(map[string]any)
	row := pg["rows"].([]any)[0].(map[string]any)
	edit := row["_meta"].(map[string]any)["tools"].(map[string]any)["materials"]
	if add["url"] != "/back/shop/orders/create" || edit != "/back/shop/orders/1/edit" {
		t.Fatal(pg)
	}
}
