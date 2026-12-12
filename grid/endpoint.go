package grid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/i18n"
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
	EndpointAction Endpoint = "action" // POST <page>/_brume/actions/{action}
	EndpointCell   Endpoint = "cell"   // PATCH <page>/_brume/cells/{id}
	EndpointExport Endpoint = "export" // GET <page>/_brume/export
)

// ServeEndpoint answers the endpoint ep of the grid, as brume-laravel's GridEndpointController:
// param is the path parameter (the action key or the row id, unescaped once), "" for export.
// Admin.Grid calls it after the page's build func ran and its view permission passed. An endpoint
// the grid declares nothing for is a 404 ErrorResponse, grid.endpoint_unavailable.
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
	body := map[string]any{"message": message}
	if len(errors) > 0 {
		body["errors"] = errors
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// endpoints is the envelope's endpoints key for the page at base: the action, cell and options
// templates, offered by every grid page whatever it declares, as brume-laravel's (Grid.php
// endpoints()); an endpoint the grid has nothing for answers 404. nil when the grid is not
// served at a page URL.
func endpoints(base string) map[string]any {
	if base == "" {
		return nil
	}
	base = endpointBase(base)
	return map[string]any{
		"action":  base + "/_brume/actions/{action}",
		"cell":    base + "/_brume/cells/{id}",
		"options": base + "/_brume/options/{source}",
	}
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
type validationErrors struct {
	keys []string
	msgs map[string][]string
}

func (v *validationErrors) add(key, msg string) {
	if v.msgs == nil {
		v.msgs = map[string][]string{}
	}
	if _, ok := v.msgs[key]; !ok {
		v.keys = append(v.keys, key)
	}
	v.msgs[key] = append(v.msgs[key], msg)
}

// write answers the 422 ErrorResponse; its message is Laravel's ValidationException summary,
// the first error and a count of the rest.
func (v *validationErrors) write(w http.ResponseWriter) {
	n := 0
	for _, k := range v.keys {
		n += len(v.msgs[k])
	}
	msg := v.msgs[v.keys[0]][0]
	switch more := n - 1; {
	case more == 1:
		msg += " (and 1 more error)"
	case more > 1:
		msg += fmt.Sprintf(" (and %d more errors)", more)
	}
	WriteError(w, http.StatusUnprocessableEntity, msg, v.msgs)
}

// readJSONBody reads a JSON object body; anything else reads as nil. tooLarge reports a body over
// the server's limit (http.MaxBytesReader), which the endpoints answer with a 413.
func readJSONBody(r *http.Request) (body map[string]any, tooLarge bool) {
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		var maxErr *http.MaxBytesError
		return nil, errors.As(err, &maxErr)
	}
	return body, false
}

// bodyTooLarge answers a body over the server's limit.
func bodyTooLarge(w http.ResponseWriter) {
	WriteError(w, http.StatusRequestEntityTooLarge, http.StatusText(http.StatusRequestEntityTooLarge), nil)
}

// blank is what Laravel's required rule refuses: null, a blank string or an empty list or object.
func blank(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// serveAction answers POST <page>/_brume/actions/{key}, as brume-laravel's ActionRunner, in its
// order: an unknown key 404; no action under the key the user may run 403, before the body is
// read; an invalid ActionRequest 422; no such action for the target 404; that action refused
// 403; an id outside the Source 404; a row its Visible refuses 403; then the action runs and
// its Feedback is answered.
func (g *Grid) serveAction(ctx context.Context, env Env, w http.ResponseWriter, r *http.Request, key string) {
	g.checkActions()
	var found []*Action
	for _, target := range actionTargets {
		if a := g.findAction(env.Locale, target, key); a != nil {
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

	target, keys, errs, tooLarge := g.readActionRequest(env.Locale, r)
	if tooLarge {
		bodyTooLarge(w)
		return
	}
	if errs != nil {
		errs.write(w)
		return
	}
	action := g.findAction(env.Locale, target, key)
	if action == nil {
		g.unavailable(env, w)
		return
	}
	if !env.may(action) {
		forbidden(env, w)
		return
	}
	rows, err := g.lookupRows(ctx, keys)
	if err != nil {
		serverError(env, w, r, "grid action lookup", err)
		return
	}
	if rows == nil {
		WriteError(w, http.StatusNotFound, i18n.T(env.Locale, "grid.action.not_found", nil), nil)
		return
	}
	if !all(rows, action.visibleFor) {
		WriteError(w, http.StatusForbidden, i18n.T(env.Locale, "grid.action.forbidden", nil), nil)
		return
	}

	call := &ActionCall{Target: target, Keys: keys, Rows: rows, User: env.User}
	var fb *Feedback
	if action.deletes {
		fb, err = g.deleteRows(ctx, env.Locale, call)
	} else {
		fb, err = action.handler(ctx, call)
	}
	if err != nil {
		serverError(env, w, r, "grid action "+key, err)
		return
	}
	if fb == nil {
		fb = Toast("success", i18n.T(env.Locale, "grid.action.done", map[string]string{"label": action.label})).Refresh()
	}
	writeJSON(w, map[string]any{"feedback": fb})
}

func all[T any](items []T, ok func(T) bool) bool {
	return !slices.ContainsFunc(items, func(v T) bool { return !ok(v) })
}

// readActionRequest reads and validates the ActionRequest body as ActionRunner::validated: target
// one of row, batch and tool; ids a list of one id for a row, 1 to the largest per-page option
// for a batch and none for a tool, each a valid key of the Source. It returns the ids normalized
// (source.NormalizeKey) and each once, in their first order. input is accepted and ignored (G2
// has no action forms). A body that is not a JSON object reads as an empty one; tooLarge
// reports a body over the server's limit. Past the batch cap the ids are not checked one by
// one: the 422 names only the cap.
//
// The rule messages besides grid.* are Laravel's stock English ones, which are what a Laravel app
// answers whatever its locale unless it ships its own validation translations.
func (g *Grid) readActionRequest(locale string, r *http.Request) (target string, keys []string, _ *validationErrors, tooLarge bool) {
	body, tooLarge := readJSONBody(r)
	if tooLarge {
		return "", nil, nil, true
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
	keys = []string{}
	seen := map[string]struct{}{}
	for i, v := range list {
		id, ok := normalizeID(k, v)
		switch {
		case !ok:
			errs.add("ids."+strconv.Itoa(i), i18n.T(locale, "grid.invalid_id", nil))
		case len(errs.keys) > 0:
		default:
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				keys = append(keys, id)
			}
		}
	}
	if len(errs.keys) > 0 {
		return "", nil, errs, false
	}
	return target, keys, nil, false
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
