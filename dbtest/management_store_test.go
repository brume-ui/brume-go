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
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

type managementUser string

func (u managementUser) ID() string        { return string(u) }
func (u managementUser) Name() string      { return string(u) }
func (u managementUser) Login() string     { return string(u) }
func (u managementUser) AvatarURL() string { return "" }

type checkedStore struct {
	*brume.SQLManagementStore
	failAudit bool
}

func (s *checkedStore) Audit(ctx context.Context, e brume.ManagementEvent) error {
	if err := s.SQLManagementStore.Audit(ctx, e); err != nil {
		return err
	}
	if s.failAudit {
		return errors.New("stop after recording audit")
	}
	return nil
}

func managementClient(t *testing.T, m *brume.Management, user auth.User) *resourceClient {
	t.Helper()
	a, err := brume.New(brume.Config{Secret: []byte(strings.Repeat("x", 32)), Authorizer: m, LoginURL: "/login", CurrentUser: func(*http.Request) (auth.User, bool) { return user, true }})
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
	return &resourceClient{a: a, cookies: w.Result().Cookies()}
}

// Generate a distinct identity and only clean up rows created by this run.
// No table in an existing management installation is truncated or dropped.
func TestManagementDrivers(t *testing.T) {
	for _, d := range Dialects {
		t.Run(d.String(), func(t *testing.T) {
			db := openDatabase(t, d)
			ctx := context.Background()
			var nonce [8]byte
			if _, err := rand.Read(nonce[:]); err != nil {
				t.Fatal(err)
			}
			suffix := hex.EncodeToString(nonce[:])
			owner := managementUser("root_" + suffix)
			user := managementUser("user_" + suffix)
			base, err := brume.NewSQLManagementStore(db, d)
			if err != nil {
				t.Fatal(err)
			}
			store := &checkedStore{SQLManagementStore: base}
			m, err := brume.NewManagementWithStore(ctx, store, owner.ID())
			if err != nil {
				t.Fatal(err)
			}
			c := managementClient(t, m, owner)
			t.Cleanup(func() { exec(t, db, d, "DELETE FROM brume_logs WHERE actor=?", owner.ID()) })
			send := func(status int, method, path string, values any) map[string]any {
				t.Helper()
				body, err := json.Marshal(values)
				if err != nil {
					t.Fatal(err)
				}
				w := c.send(method, "/admin/manage/"+path, string(body))
				if w.Code != status {
					t.Fatalf("%s %s %d: %.300s", method, path, w.Code, w.Body.String())
				}
				var out map[string]any
				if status == 200 && method != "GET" {
					if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
						t.Fatal(err)
					}
				}
				return out
			}
			type data = map[string]any
			create := func(name string, values data) string {
				t.Helper()
				out := send(200, "POST", name, data{"values": values})
				id := fmt.Sprint(out["id"])
				t.Cleanup(func() { exec(t, db, d, "DELETE FROM brume_"+name+" WHERE id=?", id) })
				return id
			}
			remove := func(name, id string) {
				t.Helper()
				send(200, "POST", name+"/_brume/actions/delete", data{"target": "row", "ids": []string{id}})
			}
			if m.Can(ctx, user, "orders", "view") {
				t.Fatal("default grant")
			}
			role := create("roles", data{"title": "editor_" + suffix})
			extra := create("roles", data{"title": "export_" + suffix})
			subject := data{"subject": user.ID(), "role_id": role, "active": true}
			adminID := create("admins", subject)
			grant := create("grants", data{"role_id": role, "resource": "orders", "ability": "view"})
			create("grants", data{"role_id": extra, "resource": "orders", "ability": "export"})
			assignment := create("assignments", data{"admin_id": adminID, "role_id": extra})
			create("grants", data{"role_id": role, "resource": "manage_admins", "ability": "view"})
			name := "currency_" + suffix
			setting := create("settings", data{"name": name, "value": "TWD"})
			create("menus", data{"title": "orders_" + suffix, "path": "/orders", "resource": "orders"})
			// Reapply all migrations to a populated database.
			again, err := brume.NewSQLManagement(db, d, owner.ID())
			if err != nil {
				t.Fatal(err)
			}
			if !again.Can(ctx, user, "orders", "view") || !m.Can(ctx, user, "orders", "export") || m.Can(ctx, user, "Orders", "view") || m.Can(ctx, user, "orders", "View") || m.Can(ctx, user, "manage_admins", "view") {
				t.Fatal("grant scope")
			}
			if v, err := again.Setting(ctx, name); v != "TWD" || err != nil {
				t.Fatal(v, err)
			}
			subject["active"] = false
			send(200, "PUT", "admins/"+adminID, data{"values": subject})
			if m.Can(ctx, user, "orders", "view") || m.Can(ctx, user, "orders", "export") {
				t.Fatal("inactive admin")
			}
			subject["active"] = true
			send(200, "PUT", "admins/"+adminID, data{"values": subject})
			if !m.Can(ctx, user, "orders", "export") {
				t.Fatal("reactivation")
			}
			remove("assignments", assignment)
			if m.Can(ctx, user, "orders", "export") || !m.Can(ctx, user, "orders", "view") {
				t.Fatal("stale additional grant")
			}
			remove("grants", grant)
			if m.Can(ctx, user, "orders", "view") {
				t.Fatal("stale primary grant")
			}
			logCount := func(operation, resource, id string, want int) {
				t.Helper()
				var count int
				if err := db.QueryRowContext(ctx, d.Bind("SELECT count(*) FROM brume_logs WHERE actor=? AND operation=? AND resource=? AND record_id=? AND created IS NOT NULL"), owner.ID(), operation, resource, id).Scan(&count); err != nil || count != want {
					t.Fatalf("%s %s %s: %d want %d %v", operation, resource, id, count, want, err)
				}
			}
			logCount("create", "admins", adminID, 1)
			logCount("update", "admins", adminID, 2)
			logCount("delete", "assignments", assignment, 1)
			logCount("delete", "grants", grant, 1)
			send(200, "GET", "logs", nil)
			send(403, "POST", "logs", data{"values": data{}})
			store.failAudit = true
			send(500, "PUT", "settings/"+setting, data{"values": data{"name": name, "value": "USD"}})
			if v, err := m.Setting(ctx, name); v != "TWD" || err != nil {
				t.Fatal("audit failure committed", v, err)
			}
			logCount("update", "settings", setting, 0)
			store.failAudit = false
			testBusinessAudit(t, db, d, m, store, owner, "audit_"+suffix, logCount)
		})
	}
}

func testBusinessAudit(t *testing.T, db *sql.DB, d sqlsource.Dialect, m *brume.Management, store *checkedStore, owner auth.User, table string, logCount func(string, string, string, int)) {
	t.Helper()
	ctx := context.Background()
	exec(t, db, d, "CREATE TABLE "+table+"(id "+autoPK(d)+",name TEXT)")
	t.Cleanup(func() { exec(t, db, d, "DROP TABLE "+table) })
	src, err := m.AuditedSource(sqlsource.New(db, d, table), table, owner)
	if err != nil {
		t.Fatal(err)
	}
	id, err := src.Create(ctx, source.Record{"name": "Tea"})
	if err != nil {
		t.Fatal(err)
	}
	logCount("create", table, id, 1)
	if err := src.Update(ctx, id, source.Record{"name": "Milk"}); err != nil {
		t.Fatal(err)
	}
	logCount("update", table, id, 1)
	store.failAudit = true
	if n, err := src.Delete(ctx, []string{id}); err == nil || n != 0 {
		t.Fatal(n, err)
	}
	if row, err := src.Find(ctx, id); err != nil || row["name"] != "Milk" {
		t.Fatal(row, err)
	}
	logCount("delete", table, id, 0)
	store.failAudit = false
	if n, err := src.Delete(ctx, []string{id}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	logCount("delete", table, id, 1)
}
