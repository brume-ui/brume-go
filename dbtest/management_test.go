package dbtest

import (
	"context"
	"database/sql"
	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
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
		for _, page := range []string{"roles", "admins", "grants", "settings", "menus", "logs"} {
			w := httptest.NewRecorder()
			a.ServeHTTP(w, httptest.NewRequest("GET", "/admin/manage/"+page, nil))
			if owner == "1" && w.Code != 200 || owner != "1" && w.Code != 403 {
				t.Fatal(page, w.Code)
			}
		}
	}
}
