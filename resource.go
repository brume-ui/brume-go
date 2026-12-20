package brume

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
)

// Resource is a list with create and edit forms over one DataSource, as brume-laravel's
// Resource. Admin.Resource calls it on every request: Source for the records, Grid to declare the
// list (its Source is already set), Form to declare the create and edit form (f.Record() is the
// record being edited, nil on create). Errors map as Admin.Page's: ErrNotFound, ErrForbidden,
// anything else a logged 500; from Form during a save, a *page.ValidationError is a 422.
//
// A Resource may also implement Creatable(r *http.Request) bool: false hides 新增 and answers 404
// to the create page and to every save without a record. It may implement EditableRows to refuse
// editing some records.
type Resource interface {
	Source(r *http.Request) source.DataSource
	Grid(r *http.Request, g *grid.Grid) error
	Form(r *http.Request, f *form.Form) error
}

// DetailResource opts in to a read-only row page. Source scopes the lookup.
// Show can return ErrForbidden for per-record checks.
type DetailResource interface {
	Resource
	Show(*http.Request, source.Record) (PageNode, error)
}

var errNoSource = errors.New("brume: the Resource's Source returned nil")

// EditableRows is an optional Resource method: which rows the signed-in user may edit, on top of
// the route's update permission, as brume-laravel's Resource::editableRows. A nil func means every
// row. A refused row has no edit link in the list (and the list sends no editUrl template while
// the func is non-nil), and its edit form, record form-options, save and record upload answer 403
// once the record is found. Only those form endpoints: row actions (delete included), editable
// cells and create do not consult it.
type EditableRows interface {
	EditableRows(r *http.Request) func(rec source.Record) bool
}

// mayEdit reports whether the Resource lets the user edit rec (EditableRows).
func (rr *resourceRoute) mayEdit(r *http.Request, rec source.Record) bool {
	return editAllowed(rr.editableRows(r), rec)
}

// editAllowed reports whether editable (an EditableRows func, nil for every row) lets rec be edited.
func editAllowed(editable func(source.Record) bool, rec source.Record) bool {
	return editable == nil || editable(rec)
}

// editableRows is the Resource's EditableRows func, nil for every row.
func (rr *resourceRoute) editableRows(r *http.Request) func(rec source.Record) bool {
	if e, ok := rr.res.(EditableRows); ok {
		return e.EditableRows(r)
	}
	return nil
}

// creatable is the optional Resource method Creatable.
type creatable interface {
	Creatable(r *http.Request) bool
}

// resourceRoute is what Admin.Resource adds to its route.
type resourceRoute struct {
	dialogs *dialogFormTools
	res     Resource
	name    string
}

// The form routes of a Resource, by the action they run.
const (
	resIndex  = "index"
	resCreate = "create"
	resStore  = "store"
	resEdit   = "edit"
	resUpdate = "update"
)

// resourceAbilities is the ability each route needs besides view (Permissions::FORM in
// brume-laravel). The grid endpoints keep their own (G2).
var resourceAbilities = map[string]string{
	resIndex:  "view",
	resCreate: "create",
	resStore:  "create",
	resEdit:   "update",
	resUpdate: "update",
}

// resourceMethods is the methods each route answers.
var resourceMethods = map[string][]string{
	resIndex:  {http.MethodGet, http.MethodHead},
	resStore:  {http.MethodPost},
	resCreate: {http.MethodGet, http.MethodHead},
	resEdit:   {http.MethodGet, http.MethodHead},
	resUpdate: {http.MethodPut},
}

// Resource registers res at uri (relative to the prefix, as Admin.Grid): the list page and its
// grid endpoints as Admin.Grid's, plus
//
//	GET  <uri>/create     the create form
//	POST <uri>            save a new record
//	GET  <uri>/{id}/edit  the edit form
//	PUT  <uri>/{id}       save the record
//	GET  <uri>[/{id}]/_brume/form-options  a remote field's choices (view only)
//	POST <uri>[/{id}]/_brume/upload        a file for an image or file field (create / update)
//
// Uploaded files wait in Config.UploadTemp until the save that uses their token stores them on
// Config.Storage (see Admin.CleanUploads); a temp image is previewed at
// <prefix>/_brume/uploads/{token}. Deleting a row deletes its stored files after the commit.
//
// A form opens as a page, or as JSON {schemaVersion, page} for the X-Brume-Form header (the
// dialog). A save answers JSON: 200 FormSubmitResponse, or a 422 ErrorResponse. There is no
// DELETE route: deleting is the list's delete action (declare g.Deletable() in Grid), which runs
// the form's Deleting and Deleted hooks for each row in one transaction.
//
// name names the records (訂單): the list title, the form titles (新增訂單) and the toasts. With
// PermissionKey(key) every route needs <key>.view; the create form and new-record save need
// <key>.create, the edit form and save <key>.update. Without a key the view check is skipped,
// but create and update are still asked of the Authorizer with an empty key.
//
// A save runs in one transaction when the Source implements source.Transactor; otherwise the
// same steps run without one, and a failure part way leaves what was already written.
func (a *Admin) Resource(uri, name string, res Resource, opts ...RouteOption) {
	if res == nil {
		panic("brume: Resource " + uri + " is nil")
	}
	rt := &route{title: name, uri: normalizeURI(uri), res: &resourceRoute{res: res, name: name}}
	rt.grid = func(r *http.Request, g *grid.Grid) error { return a.resourceGrid(r, rt, g) }
	for _, o := range opts {
		o(rt)
	}
	if rt.res.dialogs != nil {
		checkDialogPath(uri)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.protectExtension(rt.uri)
	a.routes[rt.uri] = rt
	if detail, ok := res.(DetailResource); ok {
		pattern := strings.TrimSuffix(rt.uri, "/") + "/show"
		if a.details[pattern] != nil {
			panic("brume: ambiguous detail page")
		}
		a.details[pattern] = &route{uri: rt.uri, title: name, permission: rt.permission, param: "id", build: func(r *http.Request) (PageNode, error) {
			src := a.resourceSource(r, rt)
			if src == nil {
				return nil, errNoSource
			}
			id, valid := source.NormalizeKey(src.Key(), r.PathValue("id"))
			if !valid {
				return nil, ErrNotFound
			}
			row, err := src.Find(r.Context(), id)
			if errors.Is(err, source.ErrNotFound) {
				return nil, ErrNotFound
			}
			if err != nil {
				return nil, err
			}
			return detail.Show(r, row)
		}}
	}
}

// resourceGrid declares rt's list: the Resource's Source and Grid, its delete through the form
// hooks, and, when the Resource is creatable, its quick create through the create save.
func (a *Admin) resourceGrid(r *http.Request, rt *route, g *grid.Grid) error {
	src := a.resourceSource(r, rt)
	if src == nil {
		return errNoSource
	}
	g.Source(src)
	if err := rt.res.res.Grid(r, g); err != nil {
		return err
	}
	if rt.res.dialogs != nil {
		a.addDialogTools(r, rt, g, src)
	}
	if _, ok := rt.res.res.(DetailResource); ok {
		g.RowTool(grid.RowTool{Key: "show", Label: "查看", Kind: "link", URL: func(row source.Record) string {
			key := src.Key()
			id, ok := source.NormalizeKey(key, row[key.Field])
			if !ok {
				return ""
			}
			return a.resourceURLs(rt).base + "/show/" + url.PathEscape(id)
		}})
	}
	g.DeleteUsing(a.resourceDeleter(r, rt, src))
	if rt.res.creatable(r) {
		g.QuickCreateUsing(func(w http.ResponseWriter, r *http.Request, fields func(f *form.Form)) {
			a.saveResource(w, r, rt, src, "", nil, quickForm(rt, fields))
		})
	}
	return nil
}

// creatable reports whether rt's Resource takes new records.
func (rr *resourceRoute) creatable(r *http.Request) bool {
	if c, ok := rr.res.(creatable); ok {
		return c.Creatable(r)
	}
	return true
}

// formID is a Resource's formId: "brume." and its uri with slashes as dots ("brume.orders"),
// Laravel's route-name prefix, whatever Config.Prefix is.
func (a *Admin) formID(uri string) string {
	if a.profile != nil {
		uri = "/" + a.profile.name + uri
	}
	if p := strings.Trim(uri, "/"); p != "" {
		return "brume." + strings.ReplaceAll(p, "/", ".")
	}
	return "brume"
}

// resourceURLs are the escaped paths of rt's routes.
type resourceURLs struct{ base string }

func (a *Admin) resourceURLs(rt *route) resourceURLs {
	return resourceURLs{base: strings.TrimSuffix(a.gridPath(rt), "/")}
}

// list is the list page ("/" for a root list without a prefix).
func (u resourceURLs) list() string {
	if u.base == "" {
		return "/"
	}
	return u.base
}

func (u resourceURLs) create() string { return u.base + "/create" }

// record is <uri>/{id} for the normalized key id ("" for none: <uri>).
func (u resourceURLs) record(id string) string {
	if id == "" {
		return u.list()
	}
	return u.base + "/" + url.PathEscape(id)
}

func (u resourceURLs) edit(id string) string { return u.record(id) + "/edit" }

// endpoint is <uri>[/{id}]/_brume/<name>.
func (u resourceURLs) endpoint(id, name string) string {
	if id == "" {
		return u.base + "/_brume/" + name
	}
	return u.record(id) + "/_brume/" + name
}

// keyValue is a normalized key as the protocol sends a record id: a number for an integer key.
func keyValue(k source.Key, id string) any {
	if k.Integer {
		if n, err := strconv.ParseInt(id, 10, 64); err == nil {
			return n
		}
	}
	return id
}
