package dbtest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
)

func TestReportExtensionDrivers(t *testing.T) {
	for _, d := range Dialects {
		t.Run(d.String(), func(t *testing.T) {
			db := openDatabase(t, d)
			ctx := context.Background()
			name := "reports_" + strings.ToLower(rand.Text()[:12])
			title := "Sales " + name
			path := "/reports/" + name
			detail := "/breakdown/" + name
			owner := managementUser("owner_" + name)
			user := owner
			calls := 0
			migrate := func(query string, args ...any) brume.Migration {
				return func(ctx context.Context, tx *sql.Tx) error {
					_, err := tx.ExecContext(ctx, d.Bind(query), args...)
					return err
				}
			}
			manifest := func(revision int) brume.Extension {
				e := brume.Extension{Name: name,
					Up: []brume.Migration{
						migrate("INSERT INTO brume_settings(name,value) VALUES(?,?)", name, "summary"),
						migrate("UPDATE brume_settings SET value=? WHERE name=?", "detailed", name),
					},
					Down: []brume.Migration{
						migrate("DELETE FROM brume_settings WHERE name=?", name),
						migrate("UPDATE brume_settings SET value=? WHERE name=?", "summary", name),
					},
					Pages: []brume.ExtensionPage{{Path: path, Title: title, Permission: name,
						Build: func(r *http.Request) (brume.PageNode, error) {
							calls++
							var value string
							if err := db.QueryRowContext(r.Context(), d.Bind("SELECT value FROM brume_settings WHERE name=?"), name).Scan(&value); err != nil {
								return nil, err
							}
							return brume.Dashboard(title).Card("Revenue", fmt.Sprintf("report-v%d-%s", revision, value)), nil
						}}},
				}
				if revision >= 2 {
					e.Pages = append(e.Pages, brume.ExtensionPage{Since: 2, Path: detail, Title: "Breakdown", Permission: name,
						Build: func(*http.Request) (brume.PageNode, error) { calls++; return brume.Dashboard("Breakdown"), nil }})
				}
				e.Up, e.Down = e.Up[:revision], e.Down[:revision]
				return e
			}
			start := func(rev int) (*brume.Admin, *brume.Management) {
				t.Helper()
				store, err := brume.NewSQLManagementStore(db, d)
				if err != nil {
					t.Fatal(err)
				}
				m, err := brume.NewManagementWithStore(ctx, store, owner.ID())
				if err != nil {
					t.Fatal(err)
				}
				a, err := brume.New(brume.Config{Prefix: "/staff", Secret: []byte(strings.Repeat("s", 32)), LoginURL: "/login", Authorizer: m, CurrentUser: func(*http.Request) (auth.User, bool) { return user, true }})
				if err != nil {
					t.Fatal(err)
				}
				if err := m.Register(a); err != nil {
					t.Fatal(err)
				}
				if rev != 0 {
					if err := m.RegisterExtension(a, manifest(rev)); err != nil {
						t.Fatal(err)
					}
				}
				return a, m
			}
			first, m := start(1)
			t.Cleanup(func() {
				exec(t, db, d, "DELETE FROM brume_extension_pages WHERE name=?", name)
				exec(t, db, d, "DELETE FROM brume_extensions WHERE name=?", name)
				exec(t, db, d, "DELETE FROM brume_menus WHERE resource=?", name)
				exec(t, db, d, "DELETE FROM brume_settings WHERE name=?", name)
			})
			request := func(a *brume.Admin, route string, want int) string {
				t.Helper()
				w := httptest.NewRecorder()
				r := httptest.NewRequest("GET", "/staff"+route, nil)
				r.Header.Set("X-Inertia", "true")
				a.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("GET %s got %d expected %d %.350s", route, w.Code, want, w.Body.String())
				}
				return w.Body.String()
			}
			verify := func(a *brume.Admin, status int, content string) {
				t.Helper()
				before := calls
				home := request(a, "/", 200)
				if strings.Count(home, "/staff"+path) != map[bool]int{true: 1, false: 0}[status == 200] {
					t.Fatalf("unexpected menu %d %.1100s", status, home)
				}
				body := request(a, path, status)
				if status == 200 {
					if !strings.Contains(body, content) || calls != before+1 {
						t.Fatalf("report %.900s", body)
					}
				} else if calls != before || strings.Contains(body, "report-v") {
					t.Fatal("inactive or denied report executed")
				}
			}
			breakdown := func(a *brume.Admin, status int) {
				t.Helper()
				before := calls
				body := request(a, detail, status)
				if status == 200 {
					if !strings.Contains(body, "Breakdown") || calls != before+1 {
						t.Fatal("missing detail")
					}
				} else if calls != before {
					t.Fatal("blocked detail executed")
				}
				home := request(a, "/", 200)
				if strings.Contains(home, "/staff"+detail) != (status == 200) {
					t.Fatal("detail link visibility")
				}
			}
			change := func(e brume.Extension, revision int, enabled bool) {
				t.Helper()
				want := brume.ExtensionState{Revision: revision, Enabled: enabled}
				if err := m.ChangeExtension(ctx, e, want); err != nil {
					t.Fatal(err)
				}
				if got, err := m.ExtensionState(ctx, name); err != nil || got != want {
					t.Fatal(got, err)
				}
			}
			v1, v2 := manifest(1), manifest(2)
			verify(first, 404, "")
			change(v1, 1, true)
			change(v1, 1, true)
			verify(first, 200, "report-v1-summary")
			user = managementUser("other_" + name)
			verify(first, 403, "")
			user = owner
			latest, _ := start(2)
			verify(latest, 404, "")
			missing, _ := start(0)
			verify(missing, 404, "")
			broken := manifest(2)
			broken.Up[1] = func(ctx context.Context, tx *sql.Tx) error {
				if err := v2.Up[1](ctx, tx); err != nil {
					return err
				}
				return errors.New("abort after migration write")
			}
			if err := m.ChangeExtension(ctx, broken, brume.ExtensionState{Revision: 2, Enabled: true}); err == nil {
				t.Fatal("failed upgrade accepted")
			}
			verify(first, 200, "report-v1-summary")
			change(v2, 2, true)
			verify(first, 404, "")
			verify(latest, 200, "report-v2-detailed")
			breakdown(latest, 200)
			breakdown(first, 404)
			breakdown(missing, 404)
			user = managementUser("other_" + name)
			breakdown(latest, 403)
			user = owner
			reboot, restarted := start(2)
			verify(reboot, 200, "report-v2-detailed")
			if err := restarted.ChangeExtension(ctx, v2, brume.ExtensionState{Revision: 2}); err != nil {
				t.Fatal(err)
			}
			verify(latest, 404, "")
			verify(reboot, 404, "")
			breakdown(reboot, 404)
			change(v2, 2, true)
			change(v2, 1, true)
			breakdown(latest, 404)
			var count int
			if err := db.QueryRow(d.Bind("SELECT COUNT(*) FROM brume_menus WHERE path=?"), detail).Scan(&count); err != nil || count != 0 {
				t.Fatal("downgrade left menu", count, err)
			}
			verify(first, 200, "report-v1-summary")
			verify(latest, 404, "")
			change(v2, 0, false)
			verify(first, 404, "")
			if _, err := m.Setting(ctx, name); !errors.Is(err, sql.ErrNoRows) {
				t.Fatal("uninstall left report data")
			}
			change(v2, 2, true)
			verify(reboot, 200, "report-v2-detailed")
			host, hostManagement := start(0)
			host.Page(path, "Host", func(*http.Request) (brume.PageNode, error) { return brume.Dashboard("Host-owned"), nil })
			if err := hostManagement.RegisterExtension(host, v2); err == nil {
				t.Fatal("overwrote host route")
			}
			if !strings.Contains(request(host, path, 200), "Host-owned") {
				t.Fatal("host route lost")
			}
			if err := m.RegisterExtension(first, v1); err == nil {
				t.Fatal("duplicate registration")
			}
			colliding := manifest(2)
			colliding.Pages[0].Path = "/manage/admins"
			if err := m.RegisterExtension(first, colliding); err == nil {
				t.Fatal("reserved page")
			}
			custom := strings.ToLower(title)
			exec(t, db, d, "UPDATE brume_menus SET title=? WHERE path=?", custom, path)
			change(v2, 2, false)
			change(v2, 2, true)
			if !strings.Contains(request(latest, "/", 200), custom) {
				t.Fatal("manual title replaced")
			}
			change(v2, 0, false)
			if err := m.ChangeExtension(ctx, v2, brume.ExtensionState{Revision: 2, Enabled: true}); err == nil {
				t.Fatal("host menu hijacked")
			}
			if _, err := m.Setting(ctx, name); !errors.Is(err, sql.ErrNoRows) {
				t.Fatal("conflicting install leaked migration")
			}
			var retained string
			if err := db.QueryRow(d.Bind("SELECT title FROM brume_menus WHERE path=?"), path).Scan(&retained); err != nil || retained != custom {
				t.Fatal(retained, err)
			}
			verify(latest, 404, "")
		})
	}
}
