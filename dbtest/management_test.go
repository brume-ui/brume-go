package dbtest

import (
	"context"
	"database/sql"
	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/source/sqlsource"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestManagement(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	m, err := brume.NewManagement(db, "root")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	u := parityUser{}
	if m.Can(ctx, u, "orders", "view") {
		t.Fatal("default allow")
	}
	for _, q := range []string{"INSERT INTO brume_roles(title) VALUES('editor')", "INSERT INTO brume_admins(subject,role_id,active) VALUES('1',1,1)", "INSERT INTO brume_grants(role_id,resource,ability) VALUES(1,'orders','view')", "INSERT INTO brume_settings(name,value) VALUES('currency','TWD')"} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if !m.Can(ctx, u, "orders", "view") || m.Can(ctx, u, "orders", "delete") || m.Can(ctx, u, "manage_admins", "view") {
		t.Fatal("invalid permissions")
	}
	if v, err := m.Setting(ctx, "currency"); v != "TWD" || err != nil {
		t.Fatal(v, err)
	}
	for _, q := range []string{"INSERT INTO brume_roles(title) VALUES('exporter')", "INSERT INTO brume_assignments(admin_id,role_id) VALUES(1,2)", "INSERT INTO brume_grants(role_id,resource,ability) VALUES(2,'orders','export')"} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if !m.Can(ctx, u, "orders", "export") {
		t.Fatal("missing additional role")
	}
	if _, err = db.Exec("DELETE FROM brume_assignments"); err != nil {
		t.Fatal(err)
	}
	if m.Can(ctx, u, "orders", "export") {
		t.Fatal("stale grant")
	}
	for _, owner := range []string{"root", "1"} {
		m, err := brume.NewManagement(db, owner)
		if err != nil {
			t.Fatal(err)
		}
		a, err := brume.New(brume.Config{Secret: []byte(strings.Repeat("z", 32)), CurrentUser: func(*http.Request) (auth.User, bool) { return u, true }, LoginURL: "/login", Authorizer: m})
		if err != nil {
			t.Fatal(err)
		}
		if err = m.Register(a); err != nil {
			t.Fatal(err)
		}
		for _, page := range []string{"roles", "admins", "assignments", "grants", "settings", "menus", "logs"} {
			w := httptest.NewRecorder()
			a.ServeHTTP(w, httptest.NewRequest("GET", "/admin/manage/"+page, nil))
			if owner == "1" && w.Code != 200 || owner != "1" && w.Code != 403 {
				t.Fatal(page, w.Code)
			}
		}
	}
}

func TestManagementDrivers(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		m, err := brume.NewSQLManagement(db, d, "root")
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		for _, q := range []string{"INSERT INTO brume_roles(id,title) VALUES(91,'reports')", "INSERT INTO brume_admins(subject,role_id,active) VALUES('1',91,1)", "INSERT INTO brume_grants(role_id,resource,ability) VALUES(91,'orders','view')", "INSERT INTO brume_settings(name,value) VALUES('currency','TWD')"} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		if !m.Can(ctx, parityUser{}, "orders", "view") || m.Can(ctx, parityUser{}, "Orders", "view") {
			t.Fatal("grant scope")
		}
		if v, err := m.Setting(ctx, "currency"); err != nil || v != "TWD" {
			t.Fatal(v, err)
		}
	})
}

func TestAuditBusiness(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	m, err := brume.NewManagement(db, "root")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE example(id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatal(err)
	}
	audited, err := m.AuditedSource(sqlsource.New(db, sqlsource.SQLite, "example"), "example", parityUser{})
	if err != nil {
		t.Fatal(err)
	}
	id, err := audited.Create(ctx, map[string]any{"name": "Tea"})
	if err != nil {
		t.Fatal(err)
	}
	var op string
	if err = db.QueryRow("SELECT operation FROM brume_logs WHERE record_id=? AND resource='example'", id).Scan(&op); err != nil || op != "create" {
		t.Fatal(op, err)
	}
	if _, err = db.Exec("DROP TABLE brume_logs"); err != nil {
		t.Fatal(err)
	}
	if err = audited.Update(ctx, id, map[string]any{"name": "Other"}); err == nil {
		t.Fatal("lost audit")
	}
	row, err := audited.Find(ctx, id)
	if err != nil || row["name"] != "Tea" {
		t.Fatal(row, err)
	}
}

func TestExtensionLifecycle(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	m, err := brume.NewManagement(db, "root")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	run := func(q string) brume.Migration {
		return func(ctx context.Context, tx *sql.Tx) error { _, err := tx.ExecContext(ctx, q); return err }
	}
	e := brume.Extension{Name: "stats", Up: []brume.Migration{run("CREATE TABLE stats(x INTEGER)"), run("INSERT INTO stats VALUES(1)")}, Down: []brume.Migration{run("DROP TABLE stats"), run("DELETE FROM stats")}}
	for _, s := range []brume.ExtensionState{{Revision: 1, Enabled: true}, {Revision: 2, Enabled: true}, {Revision: 2}, {Revision: 1}, {}} {
		if err = m.ChangeExtension(ctx, e, s); err != nil {
			t.Fatal(err)
		}
		if got, err := m.ExtensionState(ctx, e.Name); err != nil || got != s {
			t.Fatal(got, err)
		}
	}
	e.Up[1] = run("INSERT INTO nonexistent VALUES(1)")
	if err = m.ChangeExtension(ctx, e, brume.ExtensionState{Revision: 2}); err == nil {
		t.Fatal("migration should fail")
	}
	if got, err := m.ExtensionState(ctx, e.Name); err != nil || got.Revision != 0 {
		t.Fatal(got, err)
	}
}
