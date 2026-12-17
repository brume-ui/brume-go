package brume

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/brume-ui/brume-go/internal/contract"
	widgets "github.com/brume-ui/brume-go/page"
)

// Optional workspace integration pass. The runner supplies other connectors' output.
func TestWorkspaceContracts(t *testing.T) {
	path := os.Getenv("BRUME_CONTRACT_CASES")
	if path == "" {
		t.Skip("requires local workspace corpus")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Def string
		Valid     bool
		Data      any
	}
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) == 0 {
		t.Fatal("invalid corpus", err)
	}
	for _, c := range cases {
		errs := contract.Errors(t, c.Data, c.Def)
		if (len(errs) == 0) != c.Valid {
			t.Errorf("%s: expected valid=%t, got %v", c.Name, c.Valid, errs)
		}
	}
	doc := map[string]any{"schemaVersion": SchemaVersion, "page": CustomPage("Metrics", widgets.Card("Summary", widgets.Stat("sales", "Sales", 42)))}
	contract.Assert(t, doc, "PageEnvelope")
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".go.json", out, 0600); err != nil {
		t.Fatal(err)
	}
}
