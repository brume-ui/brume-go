package grid

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/i18n"
	"github.com/brume-ui/brume-go/internal/optrace"
	"github.com/brume-ui/brume-go/internal/phpval"
	"github.com/brume-ui/brume-go/internal/txhook"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// Endpoint names one of the grid's `<page>/_brume/...` endpoints.
//
// Plumbing used by brume.Admin.Grid; hosts declare grids through the builder methods only.
// These may change before v0.2.
type Endpoint string

// The endpoints Admin.Grid dispatches to ServeEndpoint.
//
// Plumbing used by brume.Admin.Grid; hosts declare grids through the builder methods only.
// These may change before v0.2.
const (
	EndpointAction  Endpoint = "action"  // POST <page>/_brume/actions/{action}
	EndpointCell    Endpoint = "cell"    // PATCH <page>/_brume/cells/{id}
	EndpointExport  Endpoint = "export"  // GET <page>/_brume/export
	EndpointOptions Endpoint = "options" // GET <page>/_brume/options/{source}
	// EndpointQuickCreate is POST <page>/_brume/quick-create.
	EndpointQuickCreate Endpoint = "quick-create"
	// EndpointReorder is GET (the 調整順序 dialog's rows) and POST (a move or a whole order)
	// <page>/_brume/reorder of an Orderable or TreeView grid.
	EndpointReorder Endpoint = "reorder"
)

// ServeEndpoint answers the endpoint ep of the grid, as brume-laravel's GridEndpointController:
// param is the path parameter (the action key, the row id or the filter key, unescaped once), ""
// for export, quick-create and reorder. Admin.Grid calls it after the page's build func ran and its view permission passed. An endpoint
// the grid declares nothing for is a 404 ErrorResponse, grid.endpoint_unavailable. Call it on a
// Grid built for this request (see Grid).
//
// Plumbing used by brume.Admin.Grid; hosts declare grids through the builder methods only.
// These may change before v0.2.
func (g *Grid) ServeEndpoint(ctx context.Context, env Env, w http.ResponseWriter, r *http.Request, ep Endpoint, param string) {
	switch {
	case ep == EndpointAction && g.hasActions():
		g.serveAction(ctx, env, w, r, param)
	case ep == EndpointCell && g.editsInline():
		g.serveCell(ctx, env, w, r, param)
	case ep == EndpointExport:
		g.serveExport(ctx, env, w, r)
	case ep == EndpointOptions && g.filters.remote(param) != nil:
		g.serveOptions(ctx, env, w, r, g.filters.remote(param))
	case ep == EndpointQuickCreate:
		g.serveQuickCreate(env, w, r)
	case ep == EndpointReorder:
		g.serveReorder(ctx, env, w, r)
	default:
		g.unavailable(env, w)
	}
}

func (g *Grid) unavailable(env Env, w http.ResponseWriter) {
	WriteError(w, http.StatusNotFound, i18n.T(env.Locale, "grid.endpoint_unavailable", nil), nil)
}

// WriteError writes the protocol's ErrorResponse, {message, errors?}; errors (field → messages)
// is left out when empty.
//
// Plumbing used by brume.Admin.Grid; hosts declare grids through the builder methods only.
// These may change before v0.2.
func WriteError(w http.ResponseWriter, status int, message string, errors map[string][]string) {
	page.WriteError(w, status, message, errors)
}

// endpoints is the envelope's endpoints key for the page at base: the action, cell and options
// templates, offered by every grid page whatever it declares, as brume-laravel's (Grid.php
// endpoints()); an endpoint the grid has nothing for answers 404. reorder adds the reorder
// endpoint (a grid with ordering, for a user who may update). nil when the grid is not served at
// a page URL.
func endpoints(base string, reorder bool) map[string]any {
	if base == "" {
		return nil
	}
	base = endpointBase(base)
	ep := map[string]any{
		"action":  base + "/_brume/actions/{action}",
		"cell":    base + "/_brume/cells/{id}",
		"options": base + "/_brume/options/{source}",
	}
	if reorder {
		ep["reorder"] = base + "/_brume/reorder"
	}
	return ep
}

// endpointBase is the path the _brume endpoints hang under: base without a trailing slash, so a
// page at the root ("/") has them at "/_brume/...", not "//_brume/...".
func endpointBase(base string) string { return strings.TrimSuffix(base, "/") }

// writeJSON writes a 200 JSON body.
func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(body)
}

// forbidden is the 403 an ability refusal answers, as the page's own permission check does.
func forbidden(env Env, w http.ResponseWriter) {
	WriteError(w, http.StatusForbidden, i18n.T(env.Locale, "error.forbidden.title", nil), nil)
}

// serverError logs err and answers a 500 ErrorResponse.
func serverError(env Env, w http.ResponseWriter, r *http.Request, what string, err error) {
	env.logger().Error("brume: "+what, "err", err, "path", r.URL.Path)
	WriteError(w, http.StatusInternalServerError, i18n.T(env.Locale, "error.server_error.title", nil), nil)
}

// validationErrors are a 422's field errors in the order the rules found them.
type validationErrors struct{ page.ValidationError }

func (v *validationErrors) add(key, msg string) { v.Add(key, msg) }

// write answers the 422 ErrorResponse; its message is Laravel's ValidationException summary,
// the first error and a count of the rest.
func (v *validationErrors) write(w http.ResponseWriter) { v.Write(w) }

// readJSONBody reads a JSON object body; see phpval.ReadJSONBody.
func readJSONBody(r *http.Request) (map[string]any, bool) { return phpval.ReadJSONBody(r) }

// bodyTooLarge answers a body over the server's limit.
func bodyTooLarge(w http.ResponseWriter) {
	WriteError(w, http.StatusRequestEntityTooLarge, http.StatusText(http.StatusRequestEntityTooLarge), nil)
}

func blank(v any) bool { return phpval.Blank(v) }

// serveAction answers POST <page>/_brume/actions/{key}, as brume-laravel's ActionRunner, in its
// order: an unknown key 404; no action under the key the user may run 403, before the body is
// read; an invalid ActionRequest 422; no such action for the target 404; that action refused
// 403; an id outside the Source 404; a row its Visible refuses 403; the input of an action with
// Form 422 (validateInput); then the action runs in a transaction of the Source (when it is a
// source.Transactor) and its Feedback is answered after the commit. A handler error rolls back:
// a *page.ValidationError is its ErrorResponse (422 unless its Status), a *Rollback its Feedback
// (see Rollback), anything else a 500.
func (g *Grid) serveAction(ctx context.Context, env Env, w http.ResponseWriter, r *http.Request, key string) {
	g.checkActions()
	var found []*Action
	for _, target := range actionTargets {
		if a := g.findAction(ctx, env, target, key); a != nil {
			found = append(found, a)
		}
	}
	if len(found) == 0 {
		g.unavailable(env, w)
		return
	}
	if !slices.ContainsFunc(found, env.may) {
		forbidden(env, w)
		return
	}
	if g.src == nil {
		serverError(env, w, r, "grid action", errors.New("brume: the grid has no Source"))
		return
	}

	req, errs, tooLarge := g.readActionRequest(env.Locale, r)
	if tooLarge {
		bodyTooLarge(w)
		return
	}
	if errs != nil {
		errs.write(w)
		return
	}
	action := g.findAction(ctx, env, req.target, key)
	if action == nil {
		g.unavailable(env, w)
		return
	}
	if t := optrace.From(ctx); t != nil {
		t.Action, t.Target = action.key, action.target
		t.Scope = slices.Clone(req.keys)
		slices.Sort(t.Scope)
		if action.deletes {
			t.Operation = "delete"
		} else if action.target == targetBatch {
			t.Operation = "batch"
		}
	}
	if !env.may(action) {
		forbidden(env, w)
		return
	}
	rows, err := g.lookupRows(ctx, req.keys)
	if err != nil {
		serverError(env, w, r, "grid action lookup", err)
		return
	}
	if rows == nil {
		WriteError(w, http.StatusNotFound, i18n.T(env.Locale, "grid.action.not_found", nil), nil)
		return
	}
	// 新增子項's visibility reads the tree (cached for the request): read it here, so that a
	// read error is a logged 500 and not the 403 of a row it hides.
	if key == addChildKey && g.tree != nil && !g.tree.opts.NoAddChild && g.tree.opts.MaxDepth > 0 {
		if _, err := g.treeRows(ctx, false); err != nil {
			serverError(env, w, r, "grid tree for add-child", err)
			return
		}
	}
	if !all(rows, action.visibleFor) {
		WriteError(w, http.StatusForbidden, i18n.T(env.Locale, "grid.action.forbidden", nil), nil)
		return
	}
	input, err := g.validateInput(ctx, env, action, req)
	var refusal *page.ValidationError
	if errors.As(err, &refusal) {
		refusal.Write(w)
		return
	}
	if err != nil {
		serverError(env, w, r, "grid action input "+key, err)
		return
	}

	call := &ActionCall{Target: req.target, Keys: req.keys, Rows: rows, User: env.User, Input: input}
	var fb *Feedback
	err = g.inTx(ctx, func(ctx context.Context) error {
		var err error
		if action.deletes {
			fb, err = g.deleteRows(ctx, env.Locale, call)
		} else {
			fb, err = action.handler(ctx, call)
		}
		return err
	})
	var rollback *Rollback
	switch {
	case errors.As(err, &refusal):
		refusal.Write(w)
		return
	case errors.As(err, &rollback):
		if t := optrace.From(ctx); t != nil {
			t.Cancelled = true
		}
		fb = rollback.Feedback
		if fb == nil {
			fb = Toast("error", i18n.T(env.Locale, "grid.action.not_done", map[string]string{"label": action.label})).Refresh()
		}
	case err != nil:
		serverError(env, w, r, "grid action "+key, err)
		return
	}
	if fb == nil {
		fb = Toast("success", i18n.T(env.Locale, "grid.action.done", map[string]string{"label": action.label})).Refresh()
	}
	writeJSON(w, map[string]any{"feedback": fb})
}

// Rollback is the error an action's handler (or DeleteUsing's func) returns to roll the action's
// transaction back and still answer Feedback, with a 200. Without Feedback the answer is an
// error toast that the action was not done (grid.action.not_done), never the success one.
//
// Only a Source that is a source.Transactor has a transaction: on any other Source nothing is
// rolled back, and whatever the handler already wrote stays written.
//
// Plumbing used by brume.Admin.Resource; hosts declare grids through the builder methods only.
// These may change before v0.2.
type Rollback struct{ Feedback *Feedback }

func (*Rollback) Error() string { return "brume: the action was rolled back" }

// inTx runs fn in one transaction of the grid's Source when it is a source.Transactor, else as
// it is; callbacks registered with internal/txhook run once it has ended.
func (g *Grid) inTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return txhook.InTx(ctx, g.src, fn)
}

// validateInput is Action::validateInput: an action without Form takes no input (an empty map,
// whatever was sent); with one, input must be a JSON object (absent, null or a list is a 422 on
// "input"), validated against the form's fields as a save is (form.Validate) with the grid's
// Source for Unique. A refusal is a *page.ValidationError keyed by field name, without an
// "input." prefix. The values the handler gets are canonical, as their columns would store them
// (form.CanonicalInput): a time "22:00" as "22:00:00", a colour "#ABC" as "#aabbcc".
func (g *Grid) validateInput(ctx context.Context, env Env, a *Action, req actionRequest) (map[string]any, error) {
	if a.formFields == nil {
		return map[string]any{}, nil
	}
	input, ok := req.input.(map[string]any)
	if !ok {
		return nil, page.Invalid("input", "Input must be an object.")
	}
	f := a.inputForm()
	clean, err := f.Validate(ctx, form.Env{Locale: env.Locale, Can: env.Can, User: env.User, Source: g.src}, input)
	if err != nil {
		return nil, err
	}
	return f.CanonicalInput(clean), nil
}

func all[T any](items []T, ok func(T) bool) bool {
	return !slices.ContainsFunc(items, func(v T) bool { return !ok(v) })
}

// readActionRequest reads and validates the ActionRequest body as ActionRunner::validated: target
// one of row, batch and tool; ids a list of one id for a row, 1 to the largest per-page option
// for a batch and none for a tool, each a valid key of the Source. It returns the ids normalized
// (source.NormalizeKey) and each once, in their first order, and input as sent (nil when absent;
// validateInput judges it). A body that is not a JSON object reads as an empty one; tooLarge
// reports a body over the server's limit. Past the batch cap the ids are not checked one by
// one: the 422 names only the cap.
//
// The rule messages besides grid.* are Laravel's stock English ones, which are what a Laravel app
// answers whatever its locale unless it ships its own validation translations.
func (g *Grid) readActionRequest(locale string, r *http.Request) (_ actionRequest, _ *validationErrors, tooLarge bool) {
	body, tooLarge := readJSONBody(r)
	if tooLarge {
		return actionRequest{}, nil, true
	}
	errs := &validationErrors{}

	target, isString := body["target"].(string)
	switch {
	case blank(body["target"]):
		errs.add("target", "The target field is required.")
	case !isString:
		errs.add("target", "The target field must be a string.")
		errs.add("target", "The selected target is invalid.")
	case !slices.Contains(actionTargets, target):
		errs.add("target", "The selected target is invalid.")
	}

	raw, present := body["ids"]
	list, isList := raw.([]any)
	obj, isObject := raw.(map[string]any)
	maxBatch := slices.Max(g.perPageChoices())
	switch {
	case !present:
		errs.add("ids", "The ids field must be present.")
	case !isList && !isObject:
		errs.add("ids", "The ids field must be an array.")
		errs.add("ids", "The ids field must be a list.")
	case isObject:
		errs.add("ids", "The ids field must be a list.")
	}
	if isList || isObject {
		n := len(list) + len(obj)
		switch {
		case target == targetRow && n != 1:
			errs.add("ids", "The ids field must contain 1 items.")
		case target == targetBatch && n < 1:
			errs.add("ids", "The ids field must have at least 1 items.")
		case target == targetBatch && n > maxBatch:
			errs.add("ids", i18n.T(locale, "grid.action.too_many", map[string]string{"max": strconv.Itoa(maxBatch)}))
		case target == targetTool && n > 0:
			errs.add("ids", "The ids field must not have more than 0 items.")
		}
	}

	// Every id is checked, so the 422 names each bad one, unless there are more than the cap; the
	// keys are only collected (each once, in linear time) when nothing failed.
	if len(list) > maxBatch {
		list = nil
	}
	k := g.src.Key()
	keys := []string{}
	seen := map[string]struct{}{}
	for i, v := range list {
		id, ok := normalizeID(k, v)
		switch {
		case !ok:
			errs.add("ids."+strconv.Itoa(i), i18n.T(locale, "grid.invalid_id", nil))
		case len(errs.Errors) > 0:
		default:
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				keys = append(keys, id)
			}
		}
	}
	if len(errs.Errors) > 0 {
		return actionRequest{}, errs, false
	}
	return actionRequest{target: target, keys: keys, input: body["input"]}, nil, false
}

// actionRequest is a valid ActionRequest: its target, normalized ids and input as sent.
type actionRequest struct {
	target string
	keys   []string
	input  any
}

// normalizeID is source.NormalizeKey for a JSON id: a number must be a whole number within
// int64, as PHP decodes only those as integers (1.0, 1e3 and 2^64 are floats there).
func normalizeID(k source.Key, v any) (string, bool) {
	if n, ok := v.(json.Number); ok {
		i, err := strconv.ParseInt(string(n), 10, 64)
		if err != nil {
			return "", false
		}
		return source.NormalizeKey(k, i)
	}
	return source.NormalizeKey(k, v)
}

// lookupRows is the rows of keys in the Source's base scope (no search, filters, sort or
// paging), each once and in the order of keys (rows[i] is the row of keys[i]), or nil when any
// key is not among them. A row matches only by its exact normalized key, whatever the source's
// collation returned.
func (g *Grid) lookupRows(ctx context.Context, keys []string) ([]source.Record, error) {
	if len(keys) == 0 {
		return []source.Record{}, nil
	}
	res, err := g.src.Query(ctx, source.Query{Keys: keys, NoCount: true})
	if err != nil {
		return nil, err
	}
	k := g.src.Key()
	asked := make(map[string]bool, len(keys))
	for _, id := range keys {
		asked[id] = true
	}
	byKey := make(map[string]source.Record, len(keys))
	for _, row := range res.Rows {
		id, ok := source.NormalizeKey(k, row[k.Field])
		if _, dup := byKey[id]; !ok || dup || !asked[id] {
			continue
		}
		byKey[id] = row
	}
	if len(byKey) != len(keys) {
		return nil, nil
	}
	rows := make([]source.Record, len(keys))
	for i, id := range keys {
		rows[i] = byKey[id]
	}
	return rows, nil
}
