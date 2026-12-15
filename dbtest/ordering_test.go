package dbtest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

func TestNullsLastOrder(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		s := sqlsource.New(db, d, "items")
		seed(t, db, d, item{name: "two", amount: 2}, item{name: "null"}, item{name: "one", amount: 1})
		if _, err := db.Exec("UPDATE items SET amount = NULL WHERE name = 'null'"); err != nil {
			t.Fatal(err)
		}
		for _, desc := range []bool{false, true} {
			res := query(t, s, source.Query{Sort: []source.Order{{Field: "amount", Desc: desc, NullsLast: true}, {Field: "id"}}})
			var got []string
			for _, r := range res.Rows {
				got = append(got, r["name"].(string))
			}
			want := []string{"one", "two", "null"}
			if desc {
				want = []string{"two", "one", "null"}
			}
			if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
				t.Errorf("desc=%v: got %v, want %v", desc, got, want)
			}
		}
	})
}

func TestReorderLocksScope(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		if d == sqlsource.SQLite {
			t.Skip("SQLite has no row locks")
		}
		ctx := context.Background()
		s := txSource(db, d)
		seed(t, db, d, item{name: "a", tenant: 1}, item{name: "b", tenant: 1})
		held := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- s.InTx(ctx, func(ctx context.Context) error {
				_, err := s.Query(ctx, source.Query{
					Conditions: []source.Condition{{Field: "tenant", Op: source.Eq, Value: 1}},
					Lock:       true, NoCount: true,
				})
				if err != nil {
					return err
				}
				close(held)
				<-release
				return nil
			})
		}()
		select {
		case <-held:
		case err := <-done:
			t.Fatalf("first transaction ended early: %v", err)
		case <-time.After(10 * time.Second):
			t.Fatal("first transaction never locked")
		}
		var once sync.Once
		releaseOnce := func() { once.Do(func() { close(release) }) }
		defer func() { releaseOnce(); <-done }()

		timeout := "SET LOCAL lock_timeout = '1s'"
		if d == sqlsource.MySQL {
			timeout = "SET SESSION innodb_lock_wait_timeout = 1"
		}
		err := s.InTx(ctx, func(ctx context.Context) error {
			tx, _ := sqlsource.Tx(ctx)
			if _, err := tx.ExecContext(ctx, timeout); err != nil {
				return err
			}
			return s.Update(ctx, "2", source.Record{"name": "b2"})
		})
		if !isLockTimeout(d, err) {
			t.Errorf("updating a locked row: %v, want a lock timeout", err)
		}
		releaseOnce()
		if err := <-done; err != nil {
			t.Errorf("first transaction: %v", err)
		}
		done <- nil
		if err := s.Update(ctx, "2", source.Record{"name": "b2"}); err != nil {
			t.Errorf("after release: %v", err)
		}
	})
}

// isLockTimeout reports whether err is d's lock wait timeout: PostgreSQL's lock_not_available
// (SQLSTATE 55P03, from lock_timeout) or MySQL's ER_LOCK_WAIT_TIMEOUT (1205).
func isLockTimeout(d sqlsource.Dialect, err error) bool {
	switch d {
	case sqlsource.Postgres:
		var pg *pgconn.PgError
		return errors.As(err, &pg) && pg.Code == "55P03"
	case sqlsource.MySQL:
		var my *mysql.MySQLError
		return errors.As(err, &my) && my.Number == 1205
	}
	return false
}

// A three-level tree moved through the reorder endpoint on every database: the rows are read
// back with SQL.
func TestReorderTreeOnDatabase(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		exec(t, db, d, "DROP TABLE IF EXISTS nav_nodes")
		exec(t, db, d, "CREATE TABLE nav_nodes (id "+autoPK(d)+", parent_id BIGINT NULL, position INTEGER NULL, name VARCHAR(50))")
		for _, r := range [][]any{
			{1, 0, 1, "A"}, {2, 1, 1, "A1"}, {3, 2, 1, "A1a"},
			{4, 0, 2, "B"}, {5, 4, 1, "B1"}, {6, 4, nil, "B2"},
		} {
			exec(t, db, d, "INSERT INTO nav_nodes (id, parent_id, position, name) VALUES (?, ?, ?, ?)", r...)
		}
		g := grid.New("Nav").Source(sqlsource.New(db, d, "nav_nodes"))
		g.Column("name", "Name").Primary()
		g.TreeView("parent_id", "position", grid.TreeOptions{Root: 0})

		post := func(body string) (int, string) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/admin/nav/_brume/reorder", strings.NewReader(body))
			g.ServeEndpoint(context.Background(), grid.Env{Locale: "en", BaseURL: "/admin/nav"}, w, r, grid.EndpointReorder, "")
			return w.Code, strings.TrimSpace(w.Body.String())
		}
		for _, c := range []struct{ body, want string }{
			{`{"id":3,"parent":5}`, `{"undo":{"id":3,"parent":2}}`},
			{`{"id":2,"parent":null,"before":1}`, `{"undo":{"id":2,"parent":1}}`},
			{`{"id":6,"parent":4,"before":5}`, `{"undo":{"id":6,"parent":4,"after":5}}`},
		} {
			status, body := post(c.body)
			var got, want any
			_ = json.Unmarshal([]byte(body), &got)
			_ = json.Unmarshal([]byte(c.want), &want)
			if status != 200 || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %d %s, want %s", c.body, status, body, c.want)
			}
		}
		if status, body := post(`{"id":4,"parent":3}`); status != 422 || !strings.Contains(body, "under itself") {
			t.Errorf("descendant: %d %s", status, body)
		}

		rows, err := db.Query("SELECT id, parent_id, position FROM nav_nodes ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var id int64
			var parent, position sql.NullInt64
			if err := rows.Scan(&id, &parent, &position); err != nil {
				t.Fatal(err)
			}
			got = append(got, fmt.Sprintf("%d:%v/%v", id, parent.Int64, position.Int64))
		}
		want := []string{"1:0/2", "2:0/1", "3:5/1", "4:0/3", "5:4/2", "6:4/1"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("rows %v, want %v", got, want)
		}
	})
}

// A reorder that waited on another's lock renumbers the order that one committed, not the order
// it would have read before it waited: PostgreSQL sorts a SELECT ... FOR UPDATE before it takes
// the locks, so grid locks the scope first and reads its order afterwards. The first move (D to
// the top) is held open in OrderSaved while the second (C before B) waits on its locks.
func TestReorderWaitsForCommittedOrder(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		if d == sqlsource.SQLite {
			t.Skip("SQLite has no row locks")
		}
		for _, tree := range []bool{false, true} {
			t.Run(map[bool]string{false: "list", true: "tree"}[tree], func(t *testing.T) {
				exec(t, db, d, "DROP TABLE IF EXISTS banners")
				exec(t, db, d, "CREATE TABLE banners (id "+autoPK(d)+", parent_id BIGINT NULL, position INTEGER NULL, name VARCHAR(50))")
				for i, n := range []string{"A", "B", "C", "D"} {
					exec(t, db, d, "INSERT INTO banners (id, parent_id, position, name) VALUES (?, 0, ?, ?)", i+1, i+1, n)
				}
				held, release := make(chan struct{}), make(chan struct{})
				var once sync.Once
				releaseOnce := func() { once.Do(func() { close(release) }) }
				defer releaseOnce()
				newGrid := func(hold bool) *grid.Grid {
					g := grid.New("Banners").Source(sqlsource.New(db, d, "banners"))
					g.Column("name", "Name").Primary()
					if tree {
						g.TreeView("parent_id", "position", grid.TreeOptions{Root: 0})
					} else {
						g.Orderable("position", false)
					}
					if hold {
						g.OrderSaved(func(context.Context, []string) error {
							close(held)
							<-release
							return nil
						})
					}
					return g
				}
				post := func(g *grid.Grid, body string) string {
					if tree {
						body = strings.Replace(body, "{", `{"parent":null,`, 1)
					}
					w := httptest.NewRecorder()
					r := httptest.NewRequest("POST", "/admin/banners/_brume/reorder", strings.NewReader(body))
					g.ServeEndpoint(context.Background(), grid.Env{Locale: "en", BaseURL: "/admin/banners"}, w, r, grid.EndpointReorder, "")
					return fmt.Sprintf("%d %s", w.Code, strings.TrimSpace(w.Body.String()))
				}

				first := make(chan string, 1)
				go func() { first <- post(newGrid(true), `{"id":4,"before":1}`) }()
				select {
				case <-held:
				case got := <-first:
					t.Fatalf("first move ended early: %s", got)
				case <-time.After(10 * time.Second):
					t.Fatal("first move never reached OrderSaved")
				}
				second := make(chan string, 1)
				go func() { second <- post(newGrid(false), `{"id":3,"before":2}`) }()
				waitForLockWait(t, db, d, second)
				releaseOnce()
				for name, ch := range map[string]chan string{"first": first, "second": second} {
					select {
					case got := <-ch:
						if !strings.HasPrefix(got, "200 ") {
							t.Errorf("%s move: %s", name, got)
						}
					case <-time.After(10 * time.Second):
						t.Fatalf("%s move never answered", name)
					}
				}

				rows, err := db.Query("SELECT name FROM banners ORDER BY position, id")
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				var got []string
				for rows.Next() {
					var name string
					if err := rows.Scan(&name); err != nil {
						t.Fatal(err)
					}
					got = append(got, name)
				}
				if want := []string{"D", "A", "C", "B"}; !reflect.DeepEqual(got, want) {
					t.Errorf("order %v, want %v (the second move undid the first)", got, want)
				}
			})
		}
	})
}

// waitForLockWait returns once some session of db waits on a row lock, or fails t after ten
// seconds; it fails at once if answered (the waiting request) answers first.
func waitForLockWait(t *testing.T, db *sql.DB, d sqlsource.Dialect, answered chan string) {
	t.Helper()
	q := "SELECT COUNT(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()"
	if d == sqlsource.MySQL {
		q = "SELECT COUNT(*) FROM performance_schema.data_lock_waits"
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case got := <-answered:
			t.Fatalf("the second move did not wait for the first: %s", got)
		default:
		}
		var n int
		if err := db.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the second move never waited on a lock")
}
