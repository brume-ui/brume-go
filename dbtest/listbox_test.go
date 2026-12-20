package dbtest

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

type listboxResource struct{ db *sql.DB }

func (s listboxResource) Source(*http.Request) source.DataSource {
	return sqlsource.New(s.db, sqlsource.SQLite, "catalog")
}
func (s listboxResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("region", "Region")
	return nil
}
func (s listboxResource) Form(_ *http.Request, f *form.Form) error {
	choices := source.Options(func(ctx context.Context, oc source.OptionContext) (source.DataSource, error) {
		u, _ := auth.UserFrom(ctx)
		region, _ := oc.Depends["region"].(string)
		return sqlsource.New(s.db, sqlsource.SQLite, "labels", sqlsource.Scope(func(q *sqlsource.Select) {
			q.Where("owner=? AND region=? AND active=1", u.ID(), region)
		})), nil
	}, "name").Search("name")
	f.Select("region", "Region").Options(form.Option{Value: "N", Label: "North"}, form.Option{Value: "S", Label: "South"}).Required()
	f.Listbox("labels", "Labels").Remote(choices, map[string]string{"region": "region"}).MaxSelections(2).Required()
	return nil
}

type listboxPermissions struct{ view, write bool }

func (p *listboxPermissions) Can(_ context.Context, _ auth.User, _, ability string) bool {
	if ability == "view" {
		return p.view
	}
	return p.write
}
func TestRemoteListboxHTTP(t *testing.T) {
	db := openDatabase(t, sqlsource.SQLite)
	if _, err := db.Exec(`
 CREATE TABLE catalog(id INTEGER PRIMARY KEY,region TEXT,labels TEXT);
 CREATE TABLE labels(id INTEGER PRIMARY KEY,owner TEXT,name TEXT,region TEXT,active INTEGER);
 INSERT INTO labels VALUES (1,'1','Amber','N',1),(2,'1','Blue','N',1),
 (3,'1','Cyan','N',1),(4,'1','Dark','S',1),(5,'2','Excluded','N',1);`); err != nil {
		t.Fatal(err)
	}
	permissions := &listboxPermissions{true, true}
	a, err := brume.New(brume.Config{Secret: []byte(strings.Repeat("x", 32)), LoginURL: "/login", CurrentUser: func(*http.Request) (auth.User, bool) { return parityUser{}, true }, Authorizer: permissions})
	if err != nil {
		t.Fatal(err)
	}
	a.Resource("/catalog", "Catalog", listboxResource{db}, brume.PermissionKey("catalog"))
	jar, _ := cookiejar.New(nil)
	c := profileBrowser{a, jar}
	const base = "/admin/catalog"
	const options = "/_brume/form-options?field=labels"
	depends := "&depends=" + url.QueryEscape(`{"region":"N"}`)
	create := c.json(t, "GET", base+"/create", "", 200)
	var envelope struct {
		Page struct {
			Form struct {
				Nodes []struct{ Field map[string]any }
			}
			Values struct{ Labels []string }
		}
	}
	if err := json.Unmarshal([]byte(create), &envelope); err != nil {
		t.Fatal(err)
	}
	field := envelope.Page.Form.Nodes[1].Field
	if _, static := field["options"]; static || field["type"] != "multipleSelect" || field["appearance"] != "listbox" || field["max"] != float64(2) {
		t.Fatal(field)
	}
	remote := field["remote"].(map[string]any)
	endpoint := remote["url"].(string)
	if endpoint != base+options || remote["dependsOn"].(map[string]any)["region"].(map[string]any)["path"] != "region" {
		t.Fatal(remote)
	}
	choices := func(path string, page int, more bool, want ...string) {
		t.Helper()
		body := c.json(t, "GET", path, "", 200)
		var result struct {
			Data       []struct{ Value, Label string }
			Pagination struct {
				Page    int
				HasMore bool
			}
		}
		if err := json.Unmarshal([]byte(body), &result); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, item := range result.Data {
			got = append(got, item.Value+":"+item.Label)
		}
		if !reflect.DeepEqual(got, want) || result.Pagination.Page != page || result.Pagination.HasMore != more {
			t.Fatalf("%s returned %s", path, body)
		}
	}
	choices(endpoint+depends+"&per_page=2", 1, true, "1:Amber", "2:Blue")
	choices(endpoint+depends+"&per_page=2&page=2", 2, false, "3:Cyan")
	choices(endpoint+depends+"&q=yan", 1, false, "3:Cyan")
	choices(endpoint+depends+"&q=Excluded", 1, false)
	c.json(t, "GET", endpoint+depends+"&per_page=51", "", 422)
	c.json(t, "GET", endpoint+"&depends="+url.QueryEscape(`{"region":"X"}`), "", 422)
	const valid = `{"values":{"region":"N","labels":["3","1"]}}`
	c.json(t, "POST", base, valid, 200)
	const edit = base + "/1"
	page := c.json(t, "GET", edit+"/edit", "", 200)
	if err := json.Unmarshal([]byte(page), &envelope); err != nil || !reflect.DeepEqual(envelope.Page.Values.Labels, []string{"3", "1"}) {
		t.Fatal("saved selection order", err, envelope.Page.Values.Labels)
	}
	editURL := envelope.Page.Form.Nodes[1].Field["remote"].(map[string]any)["url"].(string)
	if editURL != edit+options {
		t.Fatal(editURL)
	}
	choices(editURL+depends+"&value[]=3&value[]=5&value[]=4&value[]=1", 1, false, "3:Cyan", "1:Amber")
	for _, keys := range []string{`[]`, `["1","2","3"]`, `["1","1"]`, `["1","4"]`, `["5"]`, `["99"]`, `["01"]`} {
		c.json(t, "PUT", edit, `{"values":{"region":"N","labels":`+keys+`}}`, 422)
	}
	if _, err := db.Exec("UPDATE labels SET active=0 WHERE id=3"); err != nil {
		t.Fatal(err)
	}
	choices(editURL+depends+"&value[]=3&value[]=1", 1, false, "1:Amber")
	c.json(t, "PUT", edit, valid, 422)
	check := func(region, labels string) {
		t.Helper()
		var gotRegion, gotLabels string
		if err := db.QueryRow("SELECT region,labels FROM catalog WHERE id=1").Scan(&gotRegion, &gotLabels); err != nil || gotRegion != region || gotLabels != labels {
			t.Fatal(err, gotRegion, gotLabels)
		}
	}
	check("N", `["3","1"]`)
	const south = `{"values":{"region":"S","labels":["4"]}}`
	permissions.view = false
	c.json(t, "GET", endpoint+depends, "", 403)
	c.json(t, "GET", editURL+depends+"&value[]=1", "", 403)
	permissions.view, permissions.write = true, false
	c.json(t, "PUT", edit, south, 403)
	check("N", `["3","1"]`)
	permissions.write = true
	c.json(t, "PUT", edit, south, 200)
	check("S", `["4"]`)
}
