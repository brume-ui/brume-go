package brume

import (
	widgets "github.com/brume-ui/brume-go/page"
	"maps"
	"net/http"
)

// CustomPage builds a page of widgets from the page package.
func CustomPage(title string, body ...widgets.Node) PageNode {
	if body == nil {
		body = []widgets.Node{}
	}
	return PageNode{"type": "page", "title": title, "body": body}
}

// renderCustom handles metric visits only after the page's normal authentication,
// view permission and resource-specific build checks have run.
func (a *Admin) renderCustom(w http.ResponseWriter, r *http.Request, node PageNode) {
	w.Header().Add("Vary", "X-Brume-Metric")
	body, ok := node["body"].([]widgets.Node)
	if ok {
		resolved, card, status := widgets.ResolveMetrics(body, r, func(err error) { a.logger.Error("brume: metric", "err", err) })
		if status != 200 {
			writeJSONError(w, status, http.StatusText(status))
			return
		}
		if card != nil {
			writeJSONValue(w, 200, map[string]any{"schemaVersion": SchemaVersion, "node": card})
			return
		}
		node = maps.Clone(node)
		node["body"] = resolved
	} else if r.Header.Get("X-Brume-Metric") != "" {
		writeJSONError(w, 404, http.StatusText(404))
		return
	}
	a.render(w, r, node, http.StatusOK)
}
