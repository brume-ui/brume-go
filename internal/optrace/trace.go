// Package optrace carries fixed operation metadata for one synchronous request.
package optrace

import "context"

type key struct{}
type watching struct{}

type Trace struct {
	Operation, Resource, Action, Target, Transaction, Actor string
	Scope                                                   []string
	Cancelled, Failed                                       bool
}

func With(ctx context.Context, t *Trace) context.Context { return context.WithValue(ctx, key{}, t) }
func From(ctx context.Context) *Trace                    { t, _ := ctx.Value(key{}).(*Trace); return t }

// Watch observes only the outer transaction. Transactions independently
// started inside host callbacks cannot prove the fate of the whole operation.
func Watch(ctx context.Context, fn func(context.Context) error) (context.Context, func(context.Context) error) {
	t := From(ctx)
	if t == nil {
		return ctx, fn
	}
	t.Transaction = "unknown"
	return context.WithValue(ctx, watching{}, true), func(inner context.Context) error {
		return fn(context.WithValue(inner, watching{}, false))
	}
}
func SQL(ctx context.Context, status string, err error) {
	if ctx.Value(watching{}) == true && err == nil {
		From(ctx).Transaction = status
	}
}
