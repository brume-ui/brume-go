package brume

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/internal/contract"
	"github.com/brume-ui/brume-go/source"
)

// treeResource's form holds one tree whose rows come from nodes.
type treeResource struct {
	src   *memSource
	nodes func(ctx context.Context) ([]map[string]any, error)
}

func (p *treeResource) Source(*http.Request) source.DataSource { return p.src }

func (p *treeResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("title", "標題")
	return nil
}

func (p *treeResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("title", "標題")
	f.Tree("cats", "分類").NodesFunc(p.nodes)
	return nil
}

func TestTreeNodesFail500(t *testing.T) {
	var logs bytes.Buffer
	src := newMemSource(source.Record{"title": "a", "cats": `["2"]`})
	cfg := testConfig(admin)
	cfg.Authorizer = abilities{"cats.view": true, "cats.create": true, "cats.update": true}
	cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	rows := []map[string]any{{"id": 1, "name": "a", "parent_id": 0}, {"id": 2, "name": "b", "parent_id": 1}}
	res := &treeResource{src: src}
	res.nodes = func(context.Context) ([]map[string]any, error) {
		return rows, nil
	}
	a := newTestAdmin(t, cfg)
	a.Resource("cats", "分類", res, PermissionKey("cats"))

	if w := withToken(a, "GET", "/admin/cats/1/edit", formHdr); w.Code != 200 || !strings.Contains(w.Body.String(), `"cats":["2"]`) {
		t.Fatalf("edit: %d %s", w.Code, w.Body)
	}
	if w := withTokenBody(a, "PUT", "/admin/cats/1", saveBody(map[string]any{"title": "a", "cats": []any{"1"}}), formHdr); w.Code != 200 || src.row(1)["cats"] != `["2"]` {
		t.Fatalf("save: %d %v", w.Code, src.row(1))
	}

	for name, c := range map[string]struct {
		rows []map[string]any
		line string
	}{
		"cycle":        {[]map[string]any{{"id": 1, "name": "a", "parent_id": 2}, {"id": 2, "name": "b", "parent_id": 1}}, "Tree rows form a cycle: 1, 2"},
		"duplicate id": {[]map[string]any{{"id": 1, "name": "a"}, {"id": "1", "name": "b"}}, "Duplicate tree node id: 1"},
	} {
		t.Run(name, func(t *testing.T) {
			rows = c.rows
			for _, target := range []string{"/admin/cats/1/edit", "/admin/cats/create"} {
				logs.Reset()
				w := withToken(a, "GET", target, formHdr)
				if w.Code != 500 || !strings.Contains(logs.String(), c.line) {
					t.Errorf("%s: %d %s", target, w.Code, logs.String())
				}
				contract.Assert(t, jsonBody(t, w), "ErrorResponse")
				if strings.Contains(w.Body.String(), "cycle") || strings.Contains(w.Body.String(), "Duplicate") {
					t.Errorf("the cause in the body: %s", w.Body)
				}
			}
			logs.Reset()
			w := withTokenBody(a, "PUT", "/admin/cats/1", saveBody(map[string]any{"title": "z", "cats": []any{"1"}}), formHdr)
			if w.Code != 500 || !strings.Contains(logs.String(), c.line) {
				t.Errorf("save: %d %s", w.Code, logs.String())
			}
			if src.row(1)["title"] != "a" {
				t.Errorf("written: %v", src.row(1))
			}
		})
	}
}
