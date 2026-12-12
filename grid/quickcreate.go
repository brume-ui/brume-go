package grid

import (
	"net/http"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/i18n"
)

// QuickCreate adds a 快速新增 row above the list: fields declares a flat form (no layout, upload,
// dotted name or remote options; anything else panics here) whose submit creates a record. It
// is offered only on an Admin.Resource's list whose Resource is creatable, to a user with the
// "create" ability; the record is saved by the Resource's create save, with the form's own hooks,
// and answered as a create is. Anywhere else (a plain Admin.Grid) it offers nothing.
func (g *Grid) QuickCreate(fields func(f *form.Form)) *Grid {
	if fields == nil {
		panic("brume: QuickCreate needs a func")
	}
	g.quickFields = fields
	g.quickForm().PlainFields(form.Env{}) // panics on a field quick create cannot take
	return g
}

// QuickCreateUsing sets how QuickCreate's records are saved: save answers the quick-create
// request, building the form with fields on a fresh form.Form. The grid has checked the
// "create" ability and that QuickCreate declares fields; save reads the body and answers as a
// create (FormSubmitResponse, or an ErrorResponse). Without it QuickCreate offers nothing.
//
// Plumbing used by brume.Admin.Resource; hosts declare grids through the builder methods only.
// These may change before v0.2.
func (g *Grid) QuickCreateUsing(save func(w http.ResponseWriter, r *http.Request, fields func(f *form.Form))) *Grid {
	g.quickSave = save
	return g
}

// quickForm is a fresh declaration of QuickCreate's fields.
func (g *Grid) quickForm() *form.Form {
	f := form.New("")
	g.quickFields(f)
	return f
}

// quickCreates reports whether the grid offers quick create: declared with fields and a save.
func (g *Grid) quickCreates() bool {
	return g.quickFields != nil && g.quickSave != nil && len(g.quickForm().PlainFields(form.Env{})) > 0
}

// quickCreateSchema is ListPage.quickCreate (Grid::quickSchema), or nil when the page has no
// endpoints, the user may not create or the grid does not offer it.
func (g *Grid) quickCreateSchema(env Env) map[string]any {
	if env.BaseURL == "" || !env.can("create") || !g.quickCreates() {
		return nil
	}
	return map[string]any{
		"label":     i18n.T(env.Locale, "grid.quick_create", nil),
		"fields":    g.quickForm().PlainFields(form.Env{Locale: env.Locale, Can: env.Can, User: env.User}),
		"submitUrl": endpointBase(env.BaseURL) + "/_brume/quick-create",
	}
}

// serveQuickCreate answers POST <page>/_brume/quick-create in brume-laravel's order: the route's
// "create" ability (403), a grid that does not offer it (404), then the save.
func (g *Grid) serveQuickCreate(env Env, w http.ResponseWriter, r *http.Request) {
	if !env.can("create") {
		forbidden(env, w)
		return
	}
	if !g.quickCreates() {
		g.unavailable(env, w)
		return
	}
	g.quickSave(w, r, g.quickFields)
}
