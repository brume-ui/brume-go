// Package txhook runs callbacks when the outermost transaction of a request ends: commit
// callbacks after a commit, rollback callbacks after a rollback (Laravel's
// DB::afterCommit and the rollback half of brume-laravel's UploadTransactions).
//
// Brume's saves, deletes and grid actions open their transactions through InTx. The outermost
// InTx puts a collector in the context; nested calls (which join the outer transaction, see
// source.Transactor) add to the same collector, so a callback registered deep inside a delete
// runs only once the grid action's transaction has really committed.
package txhook

import (
	"context"

	"github.com/brume-ui/brume-go/internal/optrace"
	"github.com/brume-ui/brume-go/source"
)

type key struct{}

type hooks struct {
	commit, rollback []func()
}

// InTx runs fn in one transaction of src when src is a source.Transactor, else as it is. When
// ctx carries no collector yet, this call is the outermost: once fn's transaction has ended it
// runs the commit callbacks (fn and the commit succeeded) or the rollback callbacks (fn returned
// an error, the commit failed, or fn panicked; the panic then continues), in reverse order of
// registration. Without a Transactor "commit" means fn returned nil: nothing undoes what fn
// already wrote, but the callbacks still run.
func InTx(ctx context.Context, src source.DataSource, fn func(ctx context.Context) error) (err error) {
	run := func(ctx context.Context) error {
		if t, ok := src.(source.Transactor); ok {
			return t.InTx(ctx, fn)
		}
		return fn(ctx)
	}
	if _, ok := ctx.Value(key{}).(*hooks); ok {
		return run(ctx)
	}
	if _, ok := src.(source.Transactor); ok {
		ctx, fn = optrace.Watch(ctx, fn)
	}
	h := &hooks{}
	committed := false
	defer func() {
		if !committed {
			if t := optrace.From(ctx); t != nil {
				t.Failed = true
			}
			runAll(h.rollback)
		}
	}()
	if err := run(context.WithValue(ctx, key{}, h)); err != nil {
		return err
	}
	committed = true
	runAll(h.commit)
	return nil
}

func runAll(fns []func()) {
	for i := len(fns) - 1; i >= 0; i-- {
		fns[i]()
	}
}

// AfterCommit registers fn to run after the outermost InTx of ctx commits. It panics outside
// InTx: a callback that would never run is a programming error.
func AfterCommit(ctx context.Context, fn func()) {
	collector(ctx).commit = append(collector(ctx).commit, fn)
}

// OnRollback registers fn to run after the outermost InTx of ctx rolls back. It panics outside
// InTx.
func OnRollback(ctx context.Context, fn func()) {
	collector(ctx).rollback = append(collector(ctx).rollback, fn)
}

func collector(ctx context.Context) *hooks {
	h, ok := ctx.Value(key{}).(*hooks)
	if !ok {
		panic("brume: transaction callback registered outside txhook.InTx")
	}
	return h
}
