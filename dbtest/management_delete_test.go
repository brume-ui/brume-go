package dbtest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// managementPanel drives the management routes of one Admin over HTTP. The signed-in user can
// be switched between requests; rows the run creates are removed afterwards, and nothing else.
type managementPanel struct {
	t      *testing.T
	db     *sql.DB
	d      sqlsource.Dialect
	m      *brume.Management
	c      *resourceClient
	user   auth.User
	owner  managementUser
	suffix string
}

func newManagementPanel(t *testing.T, d sqlsource.Dialect) *managementPanel {
	t.Helper()
	db := openDatabase(t, d)
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	p := &managementPanel{t: t, db: db, d: d, suffix: hex.EncodeToString(nonce[:])}
	p.owner = managementUser("root_" + p.suffix)
	p.user = p.owner
	m, err := brume.NewSQLManagement(db, d, p.owner.ID())
	if err != nil {
		t.Fatal(err)
	}
	p.m = m
	a, err := brume.New(brume.Config{Secret: []byte(strings.Repeat("x", 32)), Authorizer: m, LoginURL: "/login", CurrentUser: func(*http.Request) (auth.User, bool) { return p.user, true }})
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Register(a); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", "/admin/manage/roles", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	p.c = &resourceClient{a: a, cookies: w.Result().Cookies()}
	t.Cleanup(func() { exec(t, db, d, "DELETE FROM brume_logs WHERE actor=?", p.owner.ID()) })
	return p
}

// send answers the decoded JSON body of a request that must end with status.
func (p *managementPanel) send(status int, method, path string, body any) map[string]any {
	p.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		p.t.Fatal(err)
	}
	w := p.c.send(method, "/admin/manage/"+path, string(raw))
	if w.Code != status {
		p.t.Fatalf("%s %s: %d, want %d: %.300s", method, path, w.Code, status, w.Body.String())
	}
	var out map[string]any
	if strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			p.t.Fatal(err)
		}
	}
	return out
}

func (p *managementPanel) create(name string, values map[string]any) string {
	p.t.Helper()
	id := fmt.Sprint(p.send(200, "POST", name, map[string]any{"values": values})["id"])
	p.t.Cleanup(func() { exec(p.t, p.db, p.d, "DELETE FROM brume_"+name+" WHERE id=?", id) })
	return id
}

// remove runs the list's delete action on ids and answers the response.
func (p *managementPanel) remove(status int, name string, ids ...string) map[string]any {
	p.t.Helper()
	target := "row"
	if len(ids) > 1 {
		target = "batch"
	}
	return p.send(status, "POST", name+"/_brume/actions/delete", map[string]any{"target": target, "ids": ids})
}

// refused checks a 422 naming field.
func (p *managementPanel) refused(out map[string]any, field string) {
	p.t.Helper()
	errs, _ := out["errors"].(map[string]any)
	if msgs, _ := errs[field].([]any); len(msgs) == 0 {
		p.t.Fatalf("no error on %s: %v", field, out)
	}
}

func (p *managementPanel) count(query string, args ...any) int {
	p.t.Helper()
	var n int
	if err := p.db.QueryRow(p.d.Bind(query), args...).Scan(&n); err != nil {
		p.t.Fatal(query, err)
	}
	return n
}

func (p *managementPanel) logged(operation, resource, id string, want int) {
	p.t.Helper()
	if n := p.count("SELECT count(*) FROM brume_logs WHERE actor=? AND operation=? AND resource=? AND record_id=?", p.owner.ID(), operation, resource, id); n != want {
		p.t.Fatalf("%s %s %s: %d log rows, want %d", operation, resource, id, n, want)
	}
}

// Roles, admins, menus and settings are deleted with the list's delete action, by owners only,
// with an audit row; a refused delete is a 422 that leaves every row and writes no audit row.
func TestManagementDeleteDrivers(t *testing.T) {
	for _, d := range Dialects {
		t.Run(d.String(), func(t *testing.T) {
			p := newManagementPanel(t, d)
			ctx := context.Background()
			type data = map[string]any
			primary := p.create("roles", data{"title": "primary_" + p.suffix})
			extra := p.create("roles", data{"title": "extra_" + p.suffix})
			member := managementUser("user_" + p.suffix)
			admin := p.create("admins", data{"subject": member.ID(), "role_id": primary, "active": true})
			p.create("assignments", data{"admin_id": admin, "role_id": extra})
			p.create("grants", data{"role_id": extra, "resource": "orders", "ability": "export"})
			p.create("grants", data{"role_id": primary, "resource": "orders", "ability": "view"})
			if !p.m.Can(ctx, member, "orders", "export") {
				t.Fatal("additional role grants nothing")
			}

			// Only owners: a signed-in administrator without ownership is refused.
			p.user = member
			p.remove(403, "roles", extra)
			p.user = p.owner
			if p.count("SELECT count(*) FROM brume_roles WHERE id=?", extra) != 1 {
				t.Fatal("a non-owner deleted a role")
			}

			// A role some administrator has as the primary role stays.
			p.refused(p.remove(422, "roles", primary), "role_id")
			if p.count("SELECT count(*) FROM brume_roles WHERE id=?", primary) != 1 || p.count("SELECT count(*) FROM brume_grants WHERE role_id=?", primary) != 1 {
				t.Fatal("refused delete changed rows")
			}
			p.logged("delete", "roles", primary, 0)

			// An additional role goes with its grants and assignments.
			p.remove(200, "roles", extra)
			if p.count("SELECT count(*) FROM brume_roles WHERE id=?", extra)+p.count("SELECT count(*) FROM brume_grants WHERE role_id=?", extra)+p.count("SELECT count(*) FROM brume_assignments WHERE role_id=?", extra) != 0 {
				t.Fatal("role delete left rows")
			}
			p.logged("delete", "roles", extra, 1)
			if p.m.Can(ctx, member, "orders", "export") || !p.m.Can(ctx, member, "orders", "view") {
				t.Fatal("grants after role delete")
			}

			// An administrator goes with their assignments, and then the role is free.
			other := p.create("roles", data{"title": "other_" + p.suffix})
			p.create("assignments", data{"admin_id": admin, "role_id": other})
			p.remove(200, "admins", admin)
			if p.count("SELECT count(*) FROM brume_admins WHERE id=?", admin)+p.count("SELECT count(*) FROM brume_assignments WHERE admin_id=?", admin) != 0 {
				t.Fatal("admin delete left rows")
			}
			p.logged("delete", "admins", admin, 1)
			if p.m.Can(ctx, member, "orders", "view") {
				t.Fatal("deleted admin keeps grants")
			}
			p.remove(200, "roles", primary)
			if p.count("SELECT count(*) FROM brume_roles WHERE id=?", primary)+p.count("SELECT count(*) FROM brume_grants WHERE role_id=?", primary) != 0 {
				t.Fatal("role delete left rows")
			}

			// A group with children stays; the whole branch goes in one selection, in any order.
			group := p.create("menus", data{"title": "group_" + p.suffix})
			child := p.create("menus", data{"title": "child_" + p.suffix, "parent_id": group})
			leaf := p.create("menus", data{"title": "leaf_" + p.suffix, "parent_id": child})
			p.refused(p.remove(422, "menus", group), "parent_id")
			p.logged("delete", "menus", group, 0)
			p.refused(p.remove(422, "menus", group, leaf), "parent_id")
			if p.count("SELECT count(*) FROM brume_menus WHERE id IN (?,?,?)", group, child, leaf) != 3 {
				t.Fatal("refused delete changed menus")
			}
			p.remove(200, "menus", group, child, leaf)
			if p.count("SELECT count(*) FROM brume_menus WHERE id IN (?,?,?)", group, child, leaf) != 0 {
				t.Fatal("branch delete left menus")
			}
			for _, id := range []string{group, child, leaf} {
				p.logged("delete", "menus", id, 1)
			}

			// A setting is a free name and value: it can be removed again.
			name := "currency_" + p.suffix
			setting := p.create("settings", data{"name": name, "value": "TWD"})
			p.remove(200, "settings", setting)
			if _, err := p.m.Setting(ctx, name); !errors.Is(err, sql.ErrNoRows) {
				t.Fatal("setting remains", err)
			}
			p.logged("delete", "settings", setting, 1)

			// The log has no delete action.
			var logID string
			if err := p.db.QueryRow(d.Bind("SELECT MAX(id) FROM brume_logs WHERE actor=?"), p.owner.ID()).Scan(&logID); err != nil {
				t.Fatal(err)
			}
			if w := p.c.send("POST", "/admin/manage/logs/_brume/actions/delete", `{"target":"row","ids":["`+logID+`"]}`); w.Code != 404 {
				t.Fatal("log delete", w.Code, w.Body)
			}
			if p.count("SELECT count(*) FROM brume_logs WHERE id=?", logID) != 1 {
				t.Fatal("log row deleted")
			}
		})
	}
}

// A menu row imported by an extension is removed by uninstalling the extension.
func TestManagementDeleteExtensionMenu(t *testing.T) {
	p := newManagementPanel(t, sqlsource.SQLite)
	exec(t, p.db, p.d, "INSERT INTO brume_menus(title,path,resource) VALUES('Report','/report','report')")
	var id string
	if err := p.db.QueryRow("SELECT MAX(id) FROM brume_menus").Scan(&id); err != nil {
		t.Fatal(err)
	}
	exec(t, p.db, p.d, "INSERT INTO brume_extension_pages(name,path,title,resource,menu_id) VALUES('stats','/report','Report','report',?)", id)
	p.refused(p.remove(422, "menus", id), "id")
	if p.count("SELECT count(*) FROM brume_menus WHERE id=?", id) != 1 {
		t.Fatal("extension menu deleted")
	}
}
