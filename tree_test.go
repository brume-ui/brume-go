package brume

import (
	"bytes"
	"context"
	"errors"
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
	extra func(f *form.Form) // more fields, after the tree
}

func (p *treeResource) Source(*http.Request) source.DataSource { return p.src }

func (p *treeResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("title", "標題")
	return nil
}

func (p *treeResource) Form(_ *http.Request, f *form.Form) error {
	f.Text("title", "標題")
	f.Tree("cats", "分類").NodesFunc(p.nodes)
	if p.extra != nil {
		p.extra(f)
	}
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

// A failing tree fails only the requests that need it (G5a-R5): the options endpoint of another
// field answers, an unknown field is a 404, the page a logged 500; NodesFunc runs once per request.
func TestTreeNodesOnlyWhenNeeded(t *testing.T) {
	var logs bytes.Buffer
	src := newMemSource(source.Record{"title": "a", "cats": `["2"]`, "region": "n"})
	cfg := testConfig(admin)
	cfg.Authorizer = abilities{"cats.view": true, "cats.create": true, "cats.update": true}
	cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	calls := 0
	fail := true
	res := &treeResource{src: src, extra: func(f *form.Form) {
		f.Select("region", "地區").Options(form.Option{Value: "n", Label: "北"}, form.Option{Value: "s", Label: "南"})
		f.Select("customer_id", "客戶ID").Remote(customerChoices(), map[string]string{"region": "region"})
	}}
	res.nodes = func(context.Context) ([]map[string]any, error) {
		calls++
		if fail {
			return nil, errors.New("db down")
		}
		return []map[string]any{{"id": 1, "name": "a", "parent_id": 0}, {"id": 2, "name": "b", "parent_id": 1}}, nil
	}
	a := newTestAdmin(t, cfg)
	a.Resource("cats", "分類", res, PermissionKey("cats"))
	jsonHdr := map[string]string{"Accept": "application/json"}

	if w := withToken(a, "GET", "/admin/cats/_brume/form-options?field=nope", jsonHdr); w.Code != 404 {
		t.Errorf("unknown field: %d %s", w.Code, w.Body)
	}
	if w := withToken(a, "GET", "/admin/cats/1/_brume/form-options?field=customer_id", jsonHdr); w.Code != 200 {
		t.Errorf("remote select: %d %s", w.Code, w.Body)
	}
	if calls != 0 {
		t.Errorf("NodesFunc called %d times for options", calls)
	}
	logs.Reset()
	if w := withToken(a, "GET", "/admin/cats/1/edit", formHdr); w.Code != 500 || !strings.Contains(logs.String(), "db down") {
		t.Errorf("page: %d %s", w.Code, logs.String())
	}
	if calls != 1 {
		t.Errorf("page: NodesFunc called %d times", calls)
	}

	fail = false
	calls = 0
	if w := withToken(a, "GET", "/admin/cats/1/edit", formHdr); w.Code != 200 || calls != 1 {
		t.Errorf("page: %d, %d calls", w.Code, calls)
	}
	calls = 0
	if w := withTokenBody(a, "PUT", "/admin/cats/1", saveBody(map[string]any{"title": "a", "cats": []any{"1"}, "region": "n"}), formHdr); w.Code != 200 || calls != 1 {
		t.Errorf("save: %d %s, %d calls", w.Code, w.Body, calls)
	}
}
