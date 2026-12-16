package brume_test

import (
	"testing"

	"github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/page"
)

func TestCustomPage(t *testing.T) {
	cols := []page.Header{{Key: "name", Label: "Name"}}
	for _, p := range []brume.PageNode{
		brume.CustomPage("Empty"),
		brume.CustomPage("Report", page.Row(
			page.Column(4, page.Stat("count", "Count", 3), page.Button("Details", "/reports?all=1")),
			page.Column(8, page.Line("trend", "Trend", "day", []page.Series{{Key: "n", Label: "Count"}}, []map[string]any{{"day": "Mon", "n": 3}}))),
			page.Table(cols, []map[string]any{{"name": page.Link("One", "/reports/1")}}),
			page.Component("History", map[string]any{"limit": 10})),
		brume.CustomPage("Fallback", page.Table(cols, nil), page.Line("empty", "Empty", "day", []page.Series{{Key: "n", Label: "Count"}}, nil), page.MetricError("stat", "count", "Count"), page.Component("History", nil)),
	} {
		contract.Assert(t, map[string]any{"schemaVersion": brume.SchemaVersion, "page": p}, "PageEnvelope")
	}
}
