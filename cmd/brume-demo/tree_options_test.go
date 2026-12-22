package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

// /admin/category-options answers the read-only remote tree's label walk: no page parameter
// first, then ?page=N, each page a JSON object with options and a boolean hasMore.
func TestCategoryTreeOptionsPages(t *testing.T) {
	labels := map[string]string{}
	for i, query := range []string{"", "?page=2", "?page=3"} {
		w := httptest.NewRecorder()
		categoryTreeOptions(w, httptest.NewRequest("GET", "/admin/category-options"+query, nil))
		var body struct {
			Options []struct {
				Value string `json:"value"`
				Label string `json:"label"`
				Depth *int   `json:"depth"`
			} `json:"options"`
			HasMore *bool `json:"hasMore"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 || body.HasMore == nil {
			t.Fatalf("%q: %d %s %v", query, w.Code, w.Body, err)
		}
		if *body.HasMore != (i == 0) {
			t.Errorf("%q: hasMore = %v", query, *body.HasMore)
		}
		for _, o := range body.Options {
			if o.Depth == nil {
				t.Errorf("%q: %s has no depth", query, o.Value)
			}
			labels[o.Value] = o.Label
		}
	}
	if len(labels) != len(showcaseCategoryTree) || labels["10"] != "燈具" || labels["3"] != "杯盤" {
		t.Errorf("labels: %v", labels)
	}
}
