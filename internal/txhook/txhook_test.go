package txhook

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/brume-ui/brume-go/source"
)

// fakeTx is a Transactor whose commit can fail; nested calls join.
type fakeTx struct {
	source.DataSource
	commitErr error
}

type inTxKey struct{}

func (f *fakeTx) InTx(ctx context.Context, fn func(context.Context) error) error {
	if ctx.Value(inTxKey{}) != nil {
		return fn(ctx)
	}
	if err := fn(context.WithValue(ctx, inTxKey{}, true)); err != nil {
		return err
	}
	return f.commitErr
}

func TestCallbacksRunAtOutermostEnd(t *testing.T) {
	var log []string
	note := func(s string) func() { return func() { log = append(log, s) } }
	src := &fakeTx{}
	err := InTx(context.Background(), src, func(ctx context.Context) error {
		AfterCommit(ctx, note("c1"))
		OnRollback(ctx, note("r1"))
		return InTx(ctx, src, func(ctx context.Context) error {
			AfterCommit(ctx, note("c2"))
			if len(log) != 0 {
				t.Error("callback ran inside the transaction")
			}
			return nil
		})
	})
	if err != nil || !reflect.DeepEqual(log, []string{"c2", "c1"}) {
		t.Errorf("commit: %v %v", err, log)
	}

	log = nil
	boom := errors.New("boom")
	err = InTx(context.Background(), src, func(ctx context.Context) error {
		AfterCommit(ctx, note("c"))
		OnRollback(ctx, note("r1"))
		OnRollback(ctx, note("r2"))
		return boom
	})
	if !errors.Is(err, boom) || !reflect.DeepEqual(log, []string{"r2", "r1"}) {
		t.Errorf("rollback: %v %v", err, log)
	}

	// A failed commit is a rollback.
	log = nil
	src.commitErr = errors.New("commit failed")
	_ = InTx(context.Background(), src, func(ctx context.Context) error {
		AfterCommit(ctx, note("c"))
		OnRollback(ctx, note("r"))
		return nil
	})
	if !reflect.DeepEqual(log, []string{"r"}) {
		t.Errorf("failed commit: %v", log)
	}

	// A panic rolls back and continues.
	log = nil
	func() {
		defer func() { _ = recover() }()
		_ = InTx(context.Background(), nil, func(ctx context.Context) error {
			OnRollback(ctx, note("r"))
			panic("x")
		})
	}()
	if !reflect.DeepEqual(log, []string{"r"}) {
		t.Errorf("panic: %v", log)
	}
}

func TestRegisterOutsideInTxPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	AfterCommit(context.Background(), func() {})
}
