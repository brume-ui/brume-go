package sqlsource

import (
	"context"
	"database/sql"

	"github.com/brume-ui/brume-go/internal/optrace"
	"github.com/brume-ui/brume-go/source"
)

var _ source.Transactor = (*Source)(nil)

type txKey struct{}

// txState is one open transaction in a context; parent is the one it shadows (another
// database's), so a context can carry one transaction per database.
type txState struct {
	db     *sql.DB
	tx     *sql.Tx
	parent *txState
}

// Tx returns the innermost transaction InTx put in ctx, for host code that wants to run its own
// statements in the same transaction. A Source ignores a transaction opened on another *sql.DB.
func Tx(ctx context.Context) (*sql.Tx, bool) {
	if st, ok := ctx.Value(txKey{}).(*txState); ok {
		return st.tx, true
	}
	return nil, false
}

// txFor is the transaction in ctx that belongs to db.
func txFor(ctx context.Context, db *sql.DB) *sql.Tx {
	st, _ := ctx.Value(txKey{}).(*txState)
	for ; st != nil; st = st.parent {
		if st.db == db {
			return st.tx
		}
	}
	return nil
}

// runner is what Source reads and writes through: the transaction in ctx, else the database.
type runner interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Source) runner(ctx context.Context) (r runner, inTx bool) {
	if tx := txFor(ctx, s.db); tx != nil {
		return tx, true
	}
	return s.db, false
}

// lock is what a Find inside a transaction appends to hold the row until the transaction ends:
// FOR UPDATE on PostgreSQL and MySQL; SQLite has no row locks.
func (s *Source) lock(query string, inTx bool) string {
	if inTx && s.dialect != SQLite {
		return query + " FOR UPDATE"
	}
	return query
}

// InTx runs fn in one transaction on the source's database; see source.Transactor. A context
// that already carries a transaction on this database is joined: fn runs in it, and the outer
// InTx decides the outcome.
func (s *Source) InTx(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	if txFor(ctx, s.db) != nil {
		return fn(ctx)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	parent, _ := ctx.Value(txKey{}).(*txState)
	inner := context.WithValue(ctx, txKey{}, &txState{db: s.db, tx: tx, parent: parent})
	done := false
	defer func() {
		if !done { // fn panicked (or runtime.Goexit)
			optrace.SQL(ctx, "rolled_back", tx.Rollback())
		}
	}()
	if err = fn(inner); err != nil {
		done = true
		optrace.SQL(ctx, "rolled_back", tx.Rollback())
		return err
	}
	done = true
	err = tx.Commit()
	optrace.SQL(ctx, "committed", err)
	return err
}

// Transaction returns the transaction for this pool, even under another nested data source.
func (s *Source) Transaction(ctx context.Context) *sql.Tx { return txFor(ctx, s.db) }
