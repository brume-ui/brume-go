package brume

import (
	"encoding/json"
	widgets "github.com/brume-ui/brume-go/page"
	"net/http"
	"strconv"
)

// Fragment is the content of a lazy modal or a paginated dialog table.
// Leave Page zero for an unpaged modal.
type Fragment struct {
	Nodes   []widgets.Node
	Page    int
	HasMore bool
}

// Fragment registers an authenticated read endpoint with the same view checks as Page.
func (a *Admin) Fragment(uri string, build func(*http.Request, int) (Fragment, error), opts ...RouteOption) {
	if build == nil {
		panic("brume: Fragment requires a builder")
	}
	a.Page(uri, "", func(r *http.Request) (PageNode, error) {
		if r.Header.Get("X-Brume-Fragment") != "1" {
			return nil, ErrNotFound
		}
		number, err := strconv.ParseInt(r.URL.Query().Get("page"), 10, 32)
		if err != nil || number < 1 {
			number = 1
		}
		result, err := build(r, int(number))
		if err != nil {
			return nil, err
		}
		if result.Nodes == nil {
			result.Nodes = []widgets.Node{}
		}
		return PageNode{"fragment": result}, nil
	}, opts...)
}

func renderFragment(w http.ResponseWriter, result Fragment) {
	body := map[string]any{"schemaVersion": SchemaVersion, "nodes": result.Nodes}
	if result.Page > 0 {
		body["page"] = result.Page
		body["hasMore"] = result.HasMore
	}
	data, err := json.Marshal(body)
	if err != nil {
		writeJSONError(w, 500, http.StatusText(500))
		return
	}
	writeJSONBytes(w, 200, data)
}

// GridLayout surrounds a route's Grid with page widgets. Include one page.Grid().
func GridLayout(build func(*http.Request) []widgets.Node) RouteOption {
	if build == nil {
		panic("brume: GridLayout requires a builder")
	}
	return func(rt *route) {
		rt.layout = func(r *http.Request) PageNode {
			body := build(r)
			if widgets.GridCount(body) != 1 {
				panic("brume: GridLayout requires exactly one grid")
			}
			return CustomPage(rt.title, body...)
		}
	}
}
