package brume

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestFrontendIsolation(t *testing.T) {
	makeAdmin := func(name string) *Admin {
		cfg := testConfig(admin)
		cfg.Frontend = fstest.MapFS{
			".vite/manifest.json":    {Data: []byte(`{"src/app.tsx":{"file":"assets/` + name + `.js"}}`)},
			"assets/" + name + ".js": {Data: []byte(name)},
		}
		return newTestAdmin(t, cfg)
	}
	a, b := makeAdmin("alpha"), makeAdmin("beta")
	if a.frontend.Version() == b.frontend.Version() {
		t.Fatal("shared version")
	}
	for name, h := range map[string]*Admin{"alpha": a, "beta": b} {
		w := do(h, "GET", "/admin", nil)
		if !strings.Contains(w.Body.String(), "assets/"+name+".js") || pageOf(t, w).Version != h.frontend.Version() {
			t.Fatal(name)
		}
		if got := do(h, "GET", "/admin/_brume/assets/assets/"+name+".js", nil).Body.String(); got != name {
			t.Fatal(got)
		}
	}
	cfg := testConfig(admin)
	cfg.Frontend = fstest.MapFS{}
	if _, err := New(cfg); err == nil {
		t.Fatal("missing manifest")
	}
}
