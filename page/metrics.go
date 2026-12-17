package page

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
)

type Slice struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}
type Ring struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
	Max   float64 `json:"max,omitempty"`
}

func Bar(key, title, category string, series []Series, data []map[string]any) Node {
	n := Line(key, title, category, series, data)
	n["kind"] = "bar"
	props := n["props"].(map[string]any)
	delete(props, "xKey")
	props["categoryKey"] = category
	return n
}
func Donut(key, title string, data []Slice) Node {
	if data == nil {
		data = []Slice{}
	}
	return Node{"type": "metric", "kind": "donut", "key": key, "title": title, "props": map[string]any{"data": data}}
}
func Radial(key, title string, rings ...Ring) Node {
	if len(rings) < 1 || len(rings) > 4 {
		panic("brume: radial requires 1..4 rings")
	}
	return Node{"type": "metric", "kind": "radial", "key": key, "title": title, "props": map[string]any{"rings": rings}}
}

type Range struct {
	Value string `json:"value"`
	Label string `json:"label"`
}
type metricLoad func(string) (Node, error)

var metricKey = regexp.MustCompile("^[a-z0-9-]+$")

// Ranged defers a chart query until the page or this particular card is requested.
// load returns a Stat, Line, Bar, Donut or Radial with the same key and kind.
func Ranged(kind, key, title string, ranges []Range, def string, load func(string) (Node, error)) Node {
	if !slices.Contains([]string{"stat", "line", "bar", "donut", "radial"}, kind) || len(ranges) < 2 || load == nil {
		panic("brume: invalid metric declaration")
	}
	seen := map[string]bool{}
	for _, v := range ranges {
		if v.Value == "" || seen[v.Value] {
			panic("brume: invalid metric range")
		}
		seen[v.Value] = true
	}
	if !seen[def] {
		panic("brume: missing default metric range")
	}
	return Node{"type": "metric", "kind": kind, "key": key, "title": title, "ranges": slices.Clone(ranges), "defaultRange": def, "load": metricLoad(load)}
}

func loadCard(fn metricLoad, selection string) (card Node, err error) {
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler {
				panic(v)
			}
			err = fmt.Errorf("metric callback: %v", v)
		}
	}()
	return fn(selection)
}

// ResolveMetrics copies layout containers before evaluating callbacks. A switch
// visits declarations for uniqueness, but runs only the requested query.
func ResolveMetrics(body []Node, r *http.Request, report func(error)) ([]Node, Node, int) {
	wanted := r.Header.Get("X-Brume-Metric")
	cards := map[string]Node{}
	var walk func([]Node) []Node
	walk = func(nodes []Node) []Node {
		out := slices.Clone(nodes)
		for i, original := range nodes {
			n := maps.Clone(original)
			out[i] = n
			switch n["type"] {
			case "row":
				if cols, ok := n["columns"].([]LayoutColumn); ok {
					cols = slices.Clone(cols)
					for j, c := range cols {
						cols[j].Children = walk(c.Children)
					}
					n["columns"] = cols
				}
			case "tabs":
				if tabs, ok := n["tabs"].([]Tab); ok {
					tabs = slices.Clone(tabs)
					for j, t := range tabs {
						tabs[j].Children = walk(t.Children)
					}
					n["tabs"] = tabs
				}
			case "card", "modal":
				if children, ok := n["children"].([]Node); ok {
					n["children"] = walk(children)
				}
			case "metric":
				key, _ := n["key"].(string)
				if !metricKey.MatchString(key) || cards[key] != nil {
					panic("brume: invalid or duplicate metric key " + key)
				}
				cards[key] = n
			}
		}
		return out
	}
	out := walk(body)
	if wanted != "" && cards[wanted]["load"] == nil {
		return nil, nil, 404
	}
	query := r.URL.Query()
	for key, n := range cards {
		fn, ok := n["load"].(metricLoad)
		if !ok || wanted != "" && key != wanted {
			continue
		}
		delete(n, "load")
		value := n["defaultRange"].(string)
		if q, present := query["metric["+key+"]"]; present {
			if len(q) == 1 && slices.ContainsFunc(n["ranges"].([]Range), func(item Range) bool { return item.Value == q[0] }) {
				value = q[0]
			} else if wanted != "" {
				return nil, nil, 422
			}
		}
		n["range"] = value
		result, err := loadCard(fn, value)
		if err == nil && (result["type"] != "metric" || result["key"] != key || result["kind"] != n["kind"] || result["props"] == nil) {
			err = fmt.Errorf("invalid chart result for %s", key)
		}
		if err == nil {
			_, err = json.Marshal(result["props"])
		}
		if err != nil {
			report(err)
			if wanted != "" {
				return nil, nil, 500
			}
			n["error"] = true
		} else {
			n["props"] = result["props"]
		}
	}
	return out, cards[wanted], 200
}
