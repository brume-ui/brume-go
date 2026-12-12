package contract

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/schema"
)

func TestSchemaMatchesProvenance(t *testing.T) {
	readme, err := os.ReadFile("../../schema/README.md")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile("(?i)schema sha-256:?\\s*`([0-9a-f]{64})`")
	m := re.FindSubmatch(readme)
	if m == nil {
		t.Fatal("no Schema SHA-256 line in schema/README.md")
	}
	sum := sha256.Sum256(schema.V0)
	if got := hex.EncodeToString(sum[:]); got != string(m[1]) {
		t.Fatalf("schema.V0 sha256 = %s, README says %s", got, m[1])
	}
}

func validSharedProps() map[string]any {
	return map[string]any{
		"brume": map[string]any{
			"schemaVersion": "0.4.0",
			"app": map[string]any{
				"name":      "Brume",
				"locale":    "zh-TW",
				"locales":   []string{"zh-TW", "en", "zh-CN"},
				"homeUrl":   "/admin",
				"logoutUrl": "/admin/logout",
				"layout": map[string]any{
					"menuPosition":       "side",
					"accent":             "blue",
					"sidebarCollapsible": true,
					"breadcrumbs":        true,
				},
			},
			"auth":        map[string]any{"user": nil},
			"menu":        []any{},
			"breadcrumbs": []any{},
			"flash":       nil,
		},
	}
}

func TestValidSharedProps(t *testing.T) {
	if errs := Errors(t, validSharedProps(), "SharedProps"); errs != nil {
		t.Fatalf("expected valid, got %v", errs)
	}
	Assert(t, validSharedProps(), "SharedProps")

	p := validSharedProps()
	delete(p["brume"].(map[string]any), "schemaVersion")
	errs := Errors(t, p, "SharedProps")
	if len(errs) == 0 {
		t.Fatal("expected errors when schemaVersion is missing")
	}
	if !strings.Contains(strings.Join(errs, "\n"), "schemaVersion") {
		t.Fatalf("errors do not mention schemaVersion: %v", errs)
	}
}
