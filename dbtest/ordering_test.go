package dbtest

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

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
		if err == nil {
			t.Error("a listed row was updated while locked")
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
