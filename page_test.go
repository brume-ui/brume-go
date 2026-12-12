package brume

import (
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
)

func TestDashboardBuilder(t *testing.T) {
	node := Dashboard("Title").Card("A", "a body").Card("B", "b body")
	contract.Assert(t, map[string]any{"schemaVersion": SchemaVersion, "page": node}, "PageEnvelope")
	want := `{"blocks":[{"body":"a body","title":"A","type":"card"},{"body":"b body","title":"B","type":"card"}],"title":"Title","type":"dashboard"}`
	if got := mustJSON(node); got != want {
		t.Errorf("got %s", got)
	}
	if got := mustJSON(Dashboard("Empty")); got != `{"blocks":[],"title":"Empty","type":"dashboard"}` {
		t.Errorf("empty %s", got)
	}
}

func TestErrorPageBuilder(t *testing.T) {
	node := ErrorPage(418, "Teapot", "short and stout", "", "")
	contract.Assert(t, map[string]any{"schemaVersion": SchemaVersion, "page": node}, "PageEnvelope")
	if _, ok := node["action"]; ok {
		t.Errorf("unexpected action %v", node)
	}
	node = ErrorPage(404, "t", "m", "Home", "/admin")
	if got := mustJSON(node); got != `{"action":{"label":"Home","url":"/admin"},"message":"m","status":404,"title":"t","type":"error"}` {
		t.Errorf("got %s", got)
	}
}
