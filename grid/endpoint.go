package grid

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/brume-ui/brume-go/i18n"
)

// Endpoint names one of the grid's `<page>/_brume/...` endpoints.
type Endpoint string

// The endpoints Admin.Grid dispatches to ServeEndpoint.
const (
	EndpointAction Endpoint = "action" // POST <page>/_brume/actions/{action}
	EndpointCell   Endpoint = "cell"   // PATCH <page>/_brume/cells/{id}
	EndpointExport Endpoint = "export" // GET <page>/_brume/export
)

// ServeEndpoint answers the endpoint ep of the grid, as brume-laravel's GridEndpointController:
// param is the path parameter (the action key or the row id, unescaped once), "" for export.
// Admin.Grid calls it after the page's build func ran and its view permission passed. An endpoint
// the grid declares nothing for is a 404 ErrorResponse, grid.endpoint_unavailable.
func (g *Grid) ServeEndpoint(ctx context.Context, env Env, w http.ResponseWriter, r *http.Request, ep Endpoint, param string) {
	g.unavailable(env, w)
}

func (g *Grid) unavailable(env Env, w http.ResponseWriter) {
	WriteError(w, http.StatusNotFound, i18n.T(env.Locale, "grid.endpoint_unavailable", nil), nil)
}

// WriteError writes the protocol's ErrorResponse, {message, errors?}; errors (field → messages)
// is left out when empty.
func WriteError(w http.ResponseWriter, status int, message string, errors map[string][]string) {
	body := map[string]any{"message": message}
	if len(errors) > 0 {
		body["errors"] = errors
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// endpoints is the envelope's endpoints key for the page at base: the action template when the
// grid has actions, the cell template when a column has an editor; nil when neither (or when
// the grid is not served at a page URL).
func endpoints(base string, actions, cells bool) map[string]any {
	if base == "" {
		return nil
	}
	out := map[string]any{}
	if actions {
		out["action"] = base + "/_brume/actions/{action}"
	}
	if cells {
		out["cell"] = base + "/_brume/cells/{id}"
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// hasActions reports whether the grid declares row, batch or tool actions (Task 5).
func (g *Grid) hasActions() bool { return false }

// hasEditors reports whether a column has an inline editor (Task 6).
func (g *Grid) hasEditors() bool { return false }
