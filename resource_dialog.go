package brume

import (
	"net/http"
	"strings"

	"github.com/brume-ui/brume-go/grid"
	bpage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// DialogFormTools replaces a Resource's standard create and edit links with
// dialogForm tools. Both use its full Form, record policy and native endpoints.
// Empty createLabel omits the toolbar tool; empty editKey and editLabel omit
// the row tool. No URL or client-provided redirect is accepted.
func DialogFormTools(editKey, editLabel, createLabel string) RouteOption {
	return func(rt *route) {
		if rt.res == nil || (editKey == "") != (editLabel == "") || editKey == "" && createLabel == "" {
			panic("brume: DialogFormTools requires a Resource and a row key/label or create label")
		}
		rt.res.dialogs = &dialogFormTools{editKey, editLabel, createLabel}
	}
}

type dialogFormTools struct{ editKey, editLabel, createLabel string }

func (a *Admin) addDialogTools(r *http.Request, rt *route, g *grid.Grid, src source.DataSource) {
	d := rt.res.dialogs
	env := a.gridEnv(r, rt)
	if d.createLabel != "" {
		if u := a.resourceCreateURL(r, rt, env); u != "" {
			g.Toolbar(bpage.DialogForm(d.createLabel, u))
		}
	}
	if d.editKey != "" && env.Can("update") {
		editable := rt.res.editableRows(r)
		u := a.resourceURLs(rt)
		key := src.Key()
		g.RowTool(grid.RowTool{Kind: "dialogForm", Key: d.editKey, Label: d.editLabel, Exposed: true, URL: func(row source.Record) string {
			id, ok := source.NormalizeKey(key, row[key.Field])
			if !ok || id == "." || id == ".." || !editAllowed(editable, row) {
				return ""
			}
			return u.edit(id)
		}})
	}
}

func checkDialogPath(uri string) {
	if strings.HasPrefix(uri, "//") || strings.ContainsAny(uri, "\\?#:") {
		panic("brume: dialog forms require a local resource path")
	}
	for _, segment := range strings.Split(uri, "/") {
		if segment == "." || segment == ".." {
			panic("brume: invalid dialog resource path")
		}
	}
}
