package dbtest

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

func txSource(db *sql.DB, d sqlsource.Dialect) *sqlsource.Source {
	return sqlsource.New(db, d, "items")
}

func count(t *testing.T, s *sqlsource.Source) int {
	t.Helper()
	return query(t, s, source.Query{}).Total
}

func TestInTxCommitAndRollback(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		ctx := context.Background()
		s := txSource(db, d)
		seed(t, db, d, item{name: "a", amount: 1})
		var tx source.Transactor = s
		if err := tx.InTx(ctx, func(ctx context.Context) error {
			if _, err := s.Create(ctx, source.Record{"name": "b"}); err != nil {
				return err
			}
			if err := s.Update(ctx, "1", source.Record{"name": "a2"}); err != nil {
				return err
			}
			// Reads inside see the uncommitted rows.
			res, err := s.Query(ctx, source.Query{})
			if err != nil || res.Total != 2 {
				t.Errorf("inside: %+v %v", res, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if n := count(t, s); n != 2 {
			t.Errorf("after commit %d rows", n)
		}
		rec, _ := s.Find(ctx, "1")
		if rec["name"] != "a2" {
			t.Errorf("update lost: %v", rec)
		}

		boom := errors.New("boom")
		err := s.InTx(ctx, func(ctx context.Context) error {
			if _, err := s.Create(ctx, source.Record{"name": "c"}); err != nil {
				return err
			}
			if err := s.Update(ctx, "1", source.Record{"name": "zzz"}); err != nil {
				return err
			}
			if n, err := s.Delete(ctx, []string{"2"}); err != nil || n != 1 {
				t.Errorf("Delete %d %v", n, err)
			}
			return boom
		})
		if err != boom {
			t.Errorf("InTx error %v", err)
		}
		if n := count(t, s); n != 2 {
			t.Errorf("rollback left %d rows", n)
		}
		rec, _ = s.Find(ctx, "1")
		if rec["name"] != "a2" {
			t.Errorf("rollback kept update: %v", rec)
		}
	})
}

func TestInTxNestedJoins(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		ctx := context.Background()
		s := txSource(db, d)
		boom := errors.New("boom")
		// An inner failure that the outer function swallows still leaves the outer deciding:
		// the inner InTx joined, so nothing was committed by it.
		err := s.InTx(ctx, func(ctx context.Context) error {
			outer, _ := sqlsource.Tx(ctx)
			if err := s.InTx(ctx, func(ctx context.Context) error {
				inner, _ := sqlsource.Tx(ctx)
				if inner != outer {
					t.Error("nested InTx opened another transaction")
				}
				_, err := s.Create(ctx, source.Record{"name": "inner"})
				return err
			}); err != nil {
				return err
			}
			return boom
		})
		if err != boom {
			t.Fatalf("err %v", err)
		}
		if n := count(t, s); n != 0 {
			t.Errorf("inner write survived the outer rollback: %d", n)
		}
		if err := s.InTx(ctx, func(ctx context.Context) error {
			return s.InTx(ctx, func(ctx context.Context) error {
				_, err := s.Create(ctx, source.Record{"name": "x"})
				return err
			})
		}); err != nil || count(t, s) != 1 {
			t.Errorf("nested commit: %v", err)
		}
	})
}

func TestInTxPanicRollsBack(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		ctx := context.Background()
		s := txSource(db, d)
		func() {
			defer func() {
				if r := recover(); r != "kaboom" {
					t.Errorf("recovered %v", r)
				}
			}()
			_ = s.InTx(ctx, func(ctx context.Context) error {
				if _, err := s.Create(ctx, source.Record{"name": "p"}); err != nil {
					t.Error(err)
				}
				panic("kaboom")
			})
		}()
		if n := count(t, s); n != 0 {
			t.Errorf("panic left %d rows", n)
		}
		// The connection went back to the pool clean: another transaction works (SQLite has one).
		if err := s.InTx(ctx, func(ctx context.Context) error {
			_, err := s.Create(ctx, source.Record{"name": "q"})
			return err
		}); err != nil || count(t, s) != 1 {
			t.Errorf("after panic: %v", err)
		}
	})
}

func TestTxAccessor(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		ctx := context.Background()
		s := txSource(db, d)
		if tx, ok := sqlsource.Tx(ctx); ok || tx != nil {
			t.Error("Tx outside InTx")
		}
		err := s.InTx(ctx, func(ctx context.Context) error {
			tx, ok := sqlsource.Tx(ctx)
			if !ok || tx == nil {
				t.Fatal("no Tx inside InTx")
			}
			// Host SQL on the same transaction rolls back with it.
			_, err := tx.ExecContext(ctx, "INSERT INTO items (name) VALUES ('host')")
			if err != nil {
				return err
			}
			return errors.New("undo")
		})
		if err == nil || count(t, s) != 0 {
			t.Errorf("host statement survived: %v", err)
		}
	})
}

func TestFindInTxLocks(t *testing.T) {
	Each(t, func(t *testing.T, db *sql.DB, d sqlsource.Dialect) {
		ctx := context.Background()
		s := txSource(db, d)
		seed(t, db, d, item{name: "a"})
		if d == sqlsource.SQLite {
			// No row locks: Find just works inside the transaction.
			if err := s.InTx(ctx, func(ctx context.Context) error {
				_, err := s.Find(ctx, "1")
				return err
			}); err != nil {
				t.Error(err)
			}
			return
		}
		held := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- s.InTx(ctx, func(ctx context.Context) error {
				if _, err := s.Find(ctx, "1"); err != nil {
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
		// The same through the source: a second InTx's Find times out while the first holds the row.
		err := s.InTx(ctx, func(ctx context.Context) error {
			tx, _ := sqlsource.Tx(ctx)
			if _, err := tx.ExecContext(ctx, timeout); err != nil {
				return err
			}
			_, err := s.Find(ctx, "1")
			return err
		})
		if err == nil {
			t.Error("second transaction's Find did not wait for the lock")
		}
		releaseOnce()
		if err := <-done; err != nil {
			t.Errorf("first transaction: %v", err)
		}
		done <- nil
		// Once released the row is free again.
		if err := s.InTx(ctx, func(ctx context.Context) error {
			_, err := s.Find(ctx, "1")
			return err
		}); err != nil {
			t.Errorf("after release: %v", err)
		}
	})
}
