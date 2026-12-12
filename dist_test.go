package brume_test

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	_ "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/internal/assets"
)

// The embedded build must expose its manifest entry and serve the files the tags point at.
func TestEmbeddedDistServesEntry(t *testing.T) {
	tags, err := assets.Tags("/admin/_brume/assets", "")
	if err != nil {
		t.Fatal(err)
	}
	if assets.Version() == "" {
		t.Fatal("empty asset version")
	}
	srcs := regexp.MustCompile(`(?:href|src)="/admin/_brume/assets/([^"]+)"`).FindAllStringSubmatch(string(tags), -1)
	if len(srcs) < 2 {
		t.Fatalf("expected css and script tags, got %s", tags)
	}
	for _, m := range srcs {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL.Path = "/" + m[1]
		rec := httptest.NewRecorder()
		assets.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("%s: code %d", m[1], rec.Code)
		}
	}
}
