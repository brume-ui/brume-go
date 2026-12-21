package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

type guardedMember struct {
	managementUser
	realm string
}

func (u guardedMember) BrumeGuard() string { return u.realm }

// Run this first on an empty database to cover the upgrade. Repeat runs
// also exercise upgrades on populated current tables without resetting them.
func TestGuardDrivers(t *testing.T) {
	for _, d := range Dialects {
		t.Run(d.String(), func(t *testing.T) {
			db := openDatabase(t, d)
			ctx := context.Background()
			n := strings.ToLower(rand.Text()[:12])
			member := managementUser("member_" + n)
			owner := guardedMember{member, "staff"}
			partner := guardedMember{member, "partner"}
			id := "INTEGER PRIMARY KEY AUTOINCREMENT"
			text := "TEXT"
			switch d {
			case sqlsource.MySQL:
				id = "BIGINT PRIMARY KEY AUTO_INCREMENT"
				text = "VARCHAR(191) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin"
			case sqlsource.Postgres:
				id = "BIGSERIAL PRIMARY KEY"
			}
			exec(t, db, d, "CREATE TABLE IF NOT EXISTS brume_admins(id "+id+",subject "+text+" NOT NULL UNIQUE,role_id INTEGER NOT NULL,active INTEGER NOT NULL)")
			exec(t, db, d, "CREATE TABLE IF NOT EXISTS brume_menus(id "+id+",title "+text+" NOT NULL,path TEXT NOT NULL,resource "+text+" NOT NULL)")
			exec(t, db, d, "INSERT INTO brume_admins(subject,role_id,active) VALUES(?,0,1)", member.ID())
			t.Cleanup(func() { exec(t, db, d, "DELETE FROM brume_admins WHERE subject=?", member.ID()) })
			var originalID int64
			if err := db.QueryRow(d.Bind("SELECT id FROM brume_admins WHERE subject=?"), member.ID()).Scan(&originalID); err != nil {
				t.Fatal(err)
			}
			legacy := "legacy_" + n
			orders, stock := "orders_"+n, "stock_"+n
			exec(t, db, d, "INSERT INTO brume_menus(title,path,resource) VALUES(?,?,?)", legacy, "/"+orders, orders)
			t.Cleanup(func() { exec(t, db, d, "DELETE FROM brume_menus WHERE title=?", legacy) })
			s, err := brume.NewSQLManagementStore(db, d)
			if err != nil {
				t.Fatal(err)
			}
			m, err := brume.NewGuardedManagement(ctx, s, brume.GuardIdentity{Guard: "staff", Subject: owner.ID()})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			var guard string
			if err := db.QueryRow(d.Bind("SELECT guard_name FROM brume_admins WHERE id=?"), originalID).Scan(&guard); err != nil || guard != "default" {
				t.Fatal(guard, err)
			}
			c := managementClient(t, m, owner)
			t.Cleanup(func() { exec(t, db, d, "DELETE FROM brume_logs WHERE actor=?", auth.Subject(owner)) })
			type data = map[string]any
			send := func(method, path string, v data, status int) string {
				t.Helper()
				body, err := json.Marshal(data{"values": v})
				if err != nil {
					t.Fatal(err)
				}
				w := c.send(method, "/admin/manage/"+path, string(body))
				if w.Code != status {
					t.Fatalf("%s %s: %d %.300s", method, path, w.Code, w.Body.String())
				}
				if status != 200 {
					return ""
				}
				var out data
				if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
					t.Fatal(err)
				}
				return fmt.Sprint(out["id"])
			}
			create := func(table string, v data) string {
				t.Helper()
				key := send("POST", table, v, 200)
				t.Cleanup(func() { exec(t, db, d, "DELETE FROM brume_"+table+" WHERE id=?", key) })
				return key
			}
			base := create("roles", data{"title": "base_" + n})
			extra := create("roles", data{"title": "extra_" + n})
			exec(t, db, d, "UPDATE brume_admins SET role_id=? WHERE id=?", base, originalID)
			create("grants", data{"role_id": base, "resource": orders, "ability": "view"})
			create("grants", data{"role_id": extra, "resource": stock, "ability": "view"})
			create("grants", data{"role_id": extra, "resource": "manage_roles", "ability": "view"})
			admin := create("admins", data{"subject": member.ID(), "guard_name": "partner", "role_id": extra, "active": true})
			send("POST", "admins", data{"subject": "bad_" + n, "guard_name": "../bad", "role_id": extra, "active": true}, 422)
			group := create("menus", data{"title": "Sales"})
			child := create("menus", data{"title": "Today", "parent_id": group})
			create("menus", data{"title": "Stock", "parent_id": child, "path": "/" + stock, "resource": stock})
			create("menus", data{"title": "Empty"})
			create("menus", data{"title": "Mismatch", "path": "/" + stock, "resource": orders})
			create("menus", data{"title": "Unknown", "path": "/not-registered", "resource": orders})
			send("PUT", "menus/"+group, data{"title": "Sales", "path": "/" + orders, "resource": orders}, 422)
			send("PUT", "menus/"+child, data{"title": "Today", "parent_id": group}, 200)
			send("PUT", "menus/"+group, data{"title": "Sales", "parent_id": child}, 422)
			send("PUT", "menus/"+group, data{"title": "Sales", "parent_id": group}, 422)
			var user auth.User = member
			a, err := brume.New(brume.Config{Secret: []byte(strings.Repeat("x", 32)), LoginURL: "/login", CurrentUser: func(*http.Request) (auth.User, bool) { return user, true }, Authorizer: m})
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Register(a); err != nil {
				t.Fatal(err)
			}
			calls := 0
			for _, key := range []string{orders, stock} {
				a.Page("/"+key, key, func(*http.Request) (brume.PageNode, error) { calls++; return brume.Dashboard(key), nil }, brume.PermissionKey(key))
			}
			get := func(path string, status int) string {
				t.Helper()
				w := httptest.NewRecorder()
				r := httptest.NewRequest("GET", "/admin/"+path+"?guard=staff", nil)
				r.Header.Set("X-Inertia", "true")
				r.Header.Set("X-Brume-Guard", "staff")
				a.ServeHTTP(w, r)
				if w.Code != status {
					t.Fatalf("%v GET %s: want %d got %d %.300s", user, path, status, w.Code, w.Body.String())
				}
				return w.Body.String()
			}
			check := func(u auth.User, canOrders, canStock, canManage bool) {
				t.Helper()
				user = u
				body := get("", 200)
				if strings.Contains(body, legacy) != canOrders || strings.Contains(body, `"title":"Sales"`) != canStock || strings.Contains(body, "/admin/"+stock) != canStock || strings.Contains(body, "/admin/manage/roles") != canManage {
					t.Fatalf("menu mismatch %v %.2000s", u, body)
				}
				for _, bad := range []string{"Empty", "Mismatch", "Unknown"} {
					if strings.Contains(body, `"title":"`+bad+`"`) {
						t.Fatal(bad)
					}
				}
				if canStock && !strings.Contains(body, `"children":[{"children":[{"title":"Stock","url":"/admin/`+stock+`"}],"title":"Today"}],"title":"Sales"`) {
					t.Fatal("missing nested menu", body)
				}
				for path, allowed := range map[string]bool{orders: canOrders, stock: canStock, "manage/roles": canManage} {
					before := calls
					if allowed {
						get(path, 200)
					} else {
						get(path, 403)
						if before != calls {
							t.Fatal("forbidden builder ran")
						}
					}
				}
			}
			check(member, true, false, false)
			check(partner, false, true, false)
			check(owner, true, true, true)
			check(guardedMember{member, "other"}, false, false, false)
			assignment := create("assignments", data{"admin_id": originalID, "role_id": extra})
			check(member, true, true, false)
			w := c.send("POST", "/admin/manage/assignments/_brume/actions/delete", `{"target":"row","ids":["`+assignment+`"]}`)
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body)
			}
			check(member, true, false, false)
			send("PUT", "admins/"+admin, data{"subject": member.ID(), "role_id": extra, "active": false, "guard_name": "partner"}, 200)
			check(partner, false, false, false)
			check(member, true, false, false)
			// Corrupt rows loaded outside the management UI must not recurse.
			exec(t, db, d, "UPDATE brume_menus SET parent_id=? WHERE id=?", child, group)
			user = owner
			if strings.Contains(get("", 200), `"title":"Sales"`) {
				t.Fatal("cycle visible")
			}
			var count int
			if err := db.QueryRow(d.Bind("SELECT COUNT(*) FROM brume_logs WHERE actor=?"), auth.Subject(owner)).Scan(&count); err != nil || count == 0 {
				t.Fatal(count, err)
			}
		})
	}
}

const legacyGuardTable = "CREATE TABLE brume_admins(id INTEGER PRIMARY KEY AUTOINCREMENT,subject TEXT NOT NULL UNIQUE,role_id INTEGER NOT NULL,active INTEGER NOT NULL)"

func TestGuardSQLiteCustomSchemaPreserved(t *testing.T) {
	const d = sqlsource.SQLite
	for name, change := range map[string]string{
		"column":     "ALTER TABLE brume_admins ADD COLUMN note TEXT DEFAULT 'keep'",
		"index":      "CREATE INDEX custom_role ON brume_admins(role_id)",
		"trigger":    "CREATE TRIGGER custom_event AFTER UPDATE ON brume_admins BEGIN SELECT 1; END",
		"dependency": "CREATE TABLE custom_owner(admin_id INTEGER REFERENCES brume_admins(id) ON DELETE CASCADE)",
	} {
		t.Run(name, func(t *testing.T) {
			db := openDatabase(t, d)
			exec(t, db, d, legacyGuardTable)
			exec(t, db, d, "INSERT INTO brume_admins VALUES(1,'owner',2,1)")
			exec(t, db, d, change)
			snapshot := func() string {
				var value string
				if err := db.QueryRow("SELECT group_concat(sql) FROM (SELECT sql FROM sqlite_schema ORDER BY name)").Scan(&value); err != nil {
					t.Fatal(err)
				}
				return value
			}
			initial := snapshot()
			if _, err := brume.NewManagement(db, "owner"); err == nil || !strings.Contains(err.Error(), "manual guard migration") {
				t.Fatalf("unexpected migration result %v", err)
			}
			if snapshot() != initial {
				t.Fatal("custom schema changed")
			}
			var count int
			if err := db.QueryRow("SELECT COUNT(*) FROM brume_admins WHERE id=1 AND subject='owner' AND role_id=2 AND active=1").Scan(&count); err != nil || count != 1 {
				t.Fatal(count, err)
			}
		})
	}
}

func TestGuardSQLiteSequence(t *testing.T) {
	const d = sqlsource.SQLite
	db := openDatabase(t, d)
	exec(t, db, d, legacyGuardTable)
	exec(t, db, d, "INSERT INTO brume_admins VALUES(91,'old',2,1)")
	exec(t, db, d, "DELETE FROM brume_admins WHERE id=91")
	if _, err := brume.NewManagement(db, "owner"); err != nil {
		t.Fatal(err)
	}
	exec(t, db, d, "INSERT INTO brume_admins(subject,role_id,active) VALUES('new',2,1)")
	var id int64
	if err := db.QueryRow("SELECT id FROM brume_admins WHERE subject='new'").Scan(&id); err != nil || id != 92 {
		t.Fatal(id, err)
	}
}

func TestGuardMenuTreeWrites(t *testing.T) {
	for _, d := range Dialects {
		t.Run(d.String(), func(t *testing.T) {
			db := openDatabase(t, d)
			ctx := context.Background()
			store, err := brume.NewSQLManagementStore(db, d)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			m := store.Source(ctx, "menus")
			create := func(parent string) string {
				t.Helper()
				key, err := m.Create(ctx, map[string]any{"title": "branch", "parent_id": parent})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { exec(t, db, d, "DELETE FROM brume_menus WHERE id=?", key) })
				return key
			}
			var trunk []string
			root := ""
			for range 31 {
				root = create(root)
				trunk = append(trunk, root)
			}
			group := create("")
			child := create(group)
			if err := m.Update(ctx, group, map[string]any{"id": "987654321"}); err == nil {
				t.Fatal("renumbered group")
			}
			move := func(parent string) error {
				return m.Update(ctx, group, map[string]any{"title": "new", "parent_id": parent})
			}
			if err := move(trunk[30]); err == nil {
				t.Fatal("accepted depth 33")
			}
			if err := move(trunk[29]); err != nil {
				t.Fatal(err)
			}
			if err := move(child); err == nil {
				t.Fatal("accepted cycle")
			}
			if n, err := m.Delete(ctx, []string{group}); n != 0 || err == nil {
				t.Fatal("orphan", n, err)
			}
			if n, err := m.Delete(ctx, []string{group, child}); n != 2 || err != nil {
				t.Fatal("complete branch", n, err)
			}
			// The same snapshot would allow both moves and create a cycle.
			a, b := create(""), create("")
			start := make(chan struct{})
			done := make(chan error, 2)
			for _, pair := range [][2]string{{a, b}, {b, a}} {
				go func() {
					<-start
					done <- m.Update(ctx, pair[0], map[string]any{"title": "peer", "parent_id": pair[1]})
				}()
			}
			close(start)
			first, second := <-done, <-done
			if (first == nil) == (second == nil) {
				t.Fatal("exactly one opposing move should succeed", first, second)
			}

		})
	}
}
