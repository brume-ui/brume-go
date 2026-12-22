package brume

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/i18n"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// formHeader is the header a form dialog loads its form with: the answer is then JSON.
const formHeader = "X-Brume-Form"

// hasFormHeader reports the X-Brume-Form header, whatever its value (Laravel's hasHeader).
func hasFormHeader(r *http.Request) bool { return len(r.Header.Values(formHeader)) > 0 }

// resourceMatch is a Resource form route a path names: the action and the record segment.
type resourceMatch struct {
	rt     *route
	action string
	id     string // unescaped once; "" for create
}

// recordSegment is a path segment as a record id: unescaped once, non-empty and without "/".
func recordSegment(seg string) (string, bool) {
	id, err := url.PathUnescape(seg)
	if err != nil || id == "" || strings.Contains(id, "/") {
		return "", false
	}
	return id, true
}

// matchResource is every form route the escaped path esc (after the prefix) can name, in
// registration order: <uri>/create, <uri>/{id}/edit, <uri>/{id}. The list and store routes are
// the exact <uri>, found as an ordinary route.
func (a *Admin) matchResource(esc string) []resourceMatch {
	segs := strings.Split(strings.Trim(esc, "/"), "/")
	n := len(segs)
	resourceAt := func(segs []string) *route {
		rt := a.routeAt("/" + strings.Join(segs, "/"))
		if rt == nil || rt.res == nil {
			return nil
		}
		return rt
	}
	var out []resourceMatch
	if segs[n-1] == "create" {
		if rt := resourceAt(segs[:n-1]); rt != nil {
			out = append(out, resourceMatch{rt: rt, action: resCreate})
		}
	}
	if n >= 2 && segs[n-1] == "edit" {
		if rt := resourceAt(segs[:n-2]); rt != nil {
			if id, ok := recordSegment(segs[n-2]); ok {
				out = append(out, resourceMatch{rt: rt, action: resEdit, id: id})
			}
		}
	}
	if rt := resourceAt(segs[:n-1]); rt != nil {
		if id, ok := recordSegment(segs[n-1]); ok {
			out = append(out, resourceMatch{rt: rt, action: resUpdate, id: id})
		}
	}
	return out
}

// isResourcePath reports a path that belongs to a Resource: its list, a form route or one of its
// _brume endpoints.
func (a *Admin) isResourcePath(esc string) bool {
	if rt := a.routeAt(esc); rt != nil {
		return rt.res != nil
	}
	if len(a.matchResource(esc)) > 0 {
		return true
	}
	rt, _, _ := a.gridRouteOf(esc)
	return rt != nil && rt.res != nil
}

// serveResourcePath answers a Resource form route other than the list's own path, and reports
// whether esc was one. A path whose routes take other methods is a 405 with Allow.
func (a *Admin) serveResourcePath(w *sessionWriter, r *http.Request, esc string) bool {
	matches := a.matchResource(esc)
	if len(matches) == 0 {
		return false
	}
	var allow []string
	for _, m := range matches {
		if slices.Contains(resourceMethods[m.action], r.Method) {
			a.serveResource(w, r, m.rt, m.action, m.id)
			return true
		}
		allow = append(allow, resourceMethods[m.action]...)
	}
	methodNotAllowed(w, allow)
	return true
}

// serveResourceList answers the Resource's own path: the list (GET) or a new record's save (POST).
func (a *Admin) serveResourceList(w *sessionWriter, r *http.Request, rt *route) {
	for _, action := range []string{resIndex, resStore} {
		if slices.Contains(resourceMethods[action], r.Method) {
			a.serveResource(w, r, rt, action, "")
			return
		}
	}
	methodNotAllowed(w, append(slices.Clone(resourceMethods[resIndex]), resourceMethods[resStore]...))
}

func methodNotAllowed(w http.ResponseWriter, allow []string) {
	w.Header().Set("Allow", strings.Join(allow, ", "))
	writeJSONError(w, http.StatusMethodNotAllowed, http.StatusText(http.StatusMethodNotAllowed))
}

// serveResource answers the route action of rt for a signed-in user, in brume-laravel's order:
// view and the route's ability (403), a create route of a Resource that is not Creatable (404),
// the record (404), a record the Resource's EditableRows refuses (403), then the route itself.
func (a *Admin) serveResource(w *sessionWriter, r *http.Request, rt *route, action, id string) {
	a.serveResourceAction(w, r, rt, action, id, "")
}
func (a *Admin) serveResourceAction(w *sessionWriter, r *http.Request, rt *route, action, id, sub string) {
	st := a.state(r)
	if rt.permission != "" && (st.user == nil || !a.authorizer.Can(r.Context(), st.user, rt.permission, "view")) {
		a.fail(w, r, a.ForbiddenPage(r))
		return
	}
	env := a.gridEnv(r, rt)
	if !env.Can(resourceAbilities[action]) {
		a.fail(w, r, a.ForbiddenPage(r))
		return
	}
	if action == resIndex {
		a.serveGridPage(w, r, rt)
		return
	}
	if (action == resCreate || action == resStore) && !rt.res.creatable(r) {
		a.resourceNotFound(w, r)
		return
	}
	src := a.resourceSource(r, rt)
	if src == nil {
		a.logger.Error("brume: resource", "err", errNoSource, "path", r.URL.Path)
		a.serverError(w, r)
		return
	}
	var rec source.Record
	if id != "" {
		var ok bool
		if id, ok = source.NormalizeKey(src.Key(), id); !ok {
			a.resourceNotFound(w, r)
			return
		}
		var err error
		rec, err = src.Find(r.Context(), id)
		switch {
		case errors.Is(err, source.ErrNotFound):
			a.resourceNotFound(w, r)
			return
		case err != nil:
			a.logger.Error("brume: resource record", "err", err, "path", r.URL.Path)
			a.serverError(w, r)
			return
		}
	}
	if id != "" && !rt.res.mayEdit(r, rec) {
		a.fail(w, r, a.ForbiddenPage(r))
		return
	}
	if sub != "" {
		a.serveStep(w, r, rt, src, id, rec, sub == "/draft")
		return
	}
	switch action {
	case resCreate, resEdit:
		a.serveForm(w, r, rt, src, id, rec)
	default:
		a.saveResource(w, r, rt, src, id, rec, a.resourceForm(rt))
	}
}

// resourceNotFound is a Resource's 404: an ErrorResponse with error.not_found.message for a
// dialog or JSON request, else the 404 page.
func (a *Admin) resourceNotFound(w http.ResponseWriter, r *http.Request) {
	if wantsJSON(r) && !isInertia(r) {
		writeJSONError(w, http.StatusNotFound, i18n.T(a.locale(r), "error.not_found.message", nil))
		return
	}
	a.fail(w, r, a.NotFoundPage(r))
}

// resourceLinks is ListPage.resource for rt. A Form that fails is answered and ok is false.
func (a *Admin) resourceLinks(w http.ResponseWriter, r *http.Request, rt *route) (_ *grid.ResourceLinks, ok bool) {
	f := form.New(rt.res.name)
	if err := rt.res.res.Form(r, f); err != nil {
		a.failBuild(w, r, err, "brume: build resource form")
		return nil, false
	}
	env := a.gridEnv(r, rt)
	links := &grid.ResourceLinks{Name: rt.res.name, CreateURL: a.resourceCreateURL(r, rt, env), Presentation: f.ResolvedPresentation()}
	if env.Can("update") && rt.res.editableRows(r) == nil {
		links.EditURL = a.resourceURLs(rt).base + "/{id}/edit"
	}
	return links, true
}

// resourceCreateURL is rt's create form when the Resource is creatable and the user may create,
// else "".
func (a *Admin) resourceCreateURL(r *http.Request, rt *route, env grid.Env) string {
	if rt.res.creatable(r) && env.Can("create") {
		return a.resourceURLs(rt).create()
	}
	return ""
}

// failBuild answers a Resource callback's error as Admin.Page answers a build error.
func (a *Admin) failBuild(w http.ResponseWriter, r *http.Request, err error, what string) {
	switch {
	case errors.Is(err, ErrNotFound):
		a.resourceNotFound(w, r)
	case errors.Is(err, ErrForbidden):
		a.fail(w, r, a.ForbiddenPage(r))
	default:
		a.logger.Error(what, "err", err, "path", r.URL.Path)
		a.serverError(w, r)
	}
}

// formEnv is the form.Env of rt's form for the record id ("" on create).
func (a *Admin) formEnv(r *http.Request, rt *route, src source.DataSource, id string) form.Env {
	genv := a.gridEnv(r, rt)
	u := a.resourceURLs(rt)
	return form.Env{
		Context:    r.Context(),
		Locale:     genv.Locale,
		Can:        genv.Can,
		User:       genv.User,
		Source:     src,
		SubmitURL:  u.record(id),
		ListURL:    u.list(),
		UploadURL:  u.endpoint(id, "upload"),
		OptionsURL: u.endpoint(id, "form-options"), StepURL: u.endpoint(id, "step"), DraftURL: u.endpoint(id, "draft"),
		FormID:     a.formID(rt.uri),
		Creatable:  rt.res.creatable(r),
		RecordKey:  id,
		Uploads:    a.uploads,
		Logger:     a.logger,
		Sanitize:   a.cfg.RichText.Sanitize,
		HTMLLimits: a.cfg.RichText.Limits,
		Map:        a.cfg.Map,
		GeocodeURL: a.geocodeURL(),
		CaptchaURL: a.captchaURL(),
	}
}

// buildForm declares rt's form for rec (nil on create). An error is the Form callback's.
func (a *Admin) buildForm(r *http.Request, rt *route, rec source.Record) (*form.Form, error) {
	f := form.New(rt.res.name).ForRecord(rec)
	if err := rt.res.res.Form(r, f); err != nil {
		return nil, err
	}
	if rt.res.dialogs != nil {
		if err := f.CheckDialogForm(); err != nil {
			return nil, err
		}
	}
	if f.HasDrafts() && !a.storesDrafts(r) {
		f.Steps(false)
	}
	return f, nil
}

// serveForm answers the create or edit form: the page, or {schemaVersion, page} as JSON for the
// X-Brume-Form header.
func (a *Admin) serveForm(w *sessionWriter, r *http.Request, rt *route, src source.DataSource, id string, rec source.Record) {
	f, err := a.buildForm(r, rt, rec)
	if err != nil {
		a.failBuild(w, r, err, "brume: build resource form")
		return
	}
	mode := "create"
	if rec != nil {
		mode = "edit"
	} else {
		a.prefillParent(r, rt, src, f)
	}
	env := a.formEnv(r, rt, src, id)
	if f.HasDrafts() {
		env.Draft, err = a.loadDraft(r, rt, id, f)
		if err != nil {
			a.failBuild(w, r, err, "brume: read draft")
			return
		}
	}
	pg, err := f.Envelope(env, mode)
	if err != nil {
		a.logger.Error("brume: form envelope", "err", err, "path", r.URL.Path)
		a.serverError(w, r)
		return
	}
	if !hasFormHeader(r) {
		a.render(w, r, PageNode(pg), http.StatusOK)
		return
	}
	body, err := json.Marshal(map[string]any{"schemaVersion": SchemaVersion, "page": pg})
	if err != nil {
		a.logger.Error("brume: encode form", "err", err, "path", r.URL.Path)
		a.serverError(w, r)
		return
	}
	writeJSONBytes(w, http.StatusOK, body)
}

// parentParam is the create form's query parameter a tree's 新增子項 opens it with (grid's
// add-child action).
const parentParam = "_brume_parent"

// prefillParent is Laravel's Resource::prefillParent: with ?_brume_parent=<id>, when the
// Resource's list is a tree and its form has a field at the tree's parent column, that field
// defaults to the id of the row the Resource's Source finds for it (an int64 for an integer key,
// else a string). Anything else (no tree, no such field, an id that is not a key, no such row, an
// error) leaves the form as it is; a Source error is logged. Nothing on save checks the parent.
func (a *Admin) prefillParent(r *http.Request, rt *route, src source.DataSource, f *form.Form) {
	q := r.URL.Query()
	if !q.Has(parentParam) {
		return
	}
	g := grid.New(rt.title).Source(src)
	if err := rt.res.res.Grid(r, g); err != nil {
		return
	}
	column := g.TreeParent()
	if column == "" {
		return
	}
	k := src.Key()
	id, ok := source.NormalizeKey(k, q.Get(parentParam))
	if !ok {
		return
	}
	rec, err := src.Find(r.Context(), id)
	if err != nil {
		if !errors.Is(err, source.ErrNotFound) {
			a.logger.Error("brume: resource parent prefill", "err", err, "path", r.URL.Path)
		}
		return
	}
	if found, ok := source.NormalizeKey(k, rec[k.Field]); ok {
		id = found
	}
	f.SetDefault(column, keyValue(k, id))
}

// writeJSONBytes writes an encoded JSON body.
func writeJSONBytes(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

// writeJSONValue writes v as a JSON body.
func writeJSONValue(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// serveFormOptions answers GET <uri>[/{id}]/_brume/form-options of a Resource (view already
// checked; the route needs no other ability), in brume-laravel's order: a Resource that is not
// Creatable has no create options (404), the record must be found (404) and editable
// (EditableRows; 403), the form is declared for it, then form.RemoteOptions answers (404 for an
// unknown field, 422 for bad parameters). Everything it answers is JSON.
func (a *Admin) serveFormOptions(w *sessionWriter, r *http.Request, rt *route, id string) {
	notFound := func() {
		writeJSONError(w, http.StatusNotFound, i18n.T(a.locale(r), "error.not_found.message", nil))
	}
	serverError := func(what string, err error) {
		a.logger.Error(what, "err", err, "path", r.URL.Path)
		failJSON(w, r, a.ServerErrorPage(r))
	}
	if id == "" && !rt.res.creatable(r) {
		notFound()
		return
	}
	src := a.resourceSource(r, rt)
	if src == nil {
		serverError("brume: resource", errNoSource)
		return
	}
	var rec source.Record
	if id != "" {
		var ok bool
		if id, ok = source.NormalizeKey(src.Key(), id); !ok {
			notFound()
			return
		}
		var err error
		rec, err = src.Find(r.Context(), id)
		switch {
		case errors.Is(err, source.ErrNotFound):
			notFound()
			return
		case err != nil:
			serverError("brume: resource record", err)
			return
		}
		if !rt.res.mayEdit(r, rec) {
			failJSON(w, r, a.ForbiddenPage(r))
			return
		}
	}
	f, err := a.buildForm(r, rt, rec)
	switch {
	case errors.Is(err, ErrNotFound):
		notFound()
		return
	case errors.Is(err, ErrForbidden):
		failJSON(w, r, a.ForbiddenPage(r))
		return
	case err != nil:
		serverError("brume: build resource form", err)
		return
	}
	body, err := f.RemoteOptions(r.Context(), a.formEnv(r, rt, src, id), r.URL.Query())
	var refusal *bpage.ValidationError
	switch {
	case errors.Is(err, form.ErrUnknownOptionSource):
		writeJSONError(w, http.StatusNotFound, "Unknown option source.")
	case errors.As(err, &refusal):
		refusal.Write(w)
	case err != nil:
		serverError("brume: form options", err)
	default:
		writeJSONValue(w, http.StatusOK, body)
	}
}
