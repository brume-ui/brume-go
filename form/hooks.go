package form

import (
	"context"

	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
)

// A hook may refuse with a *page.ValidationError as its error: the save (or delete) is rolled
// back and answered with a 422 carrying exactly those keys. Any other error is a 500. A Feedback
// returned by Submitted, Saving or Deleting cancels the save (or delete) and is shown instead;
// one returned by Saved is merged into the success answer. Each kind holds one hook: setting it
// again replaces it.

// Submitted runs before validation with the submitted values (trimmed, blanks nil).
func (f *Form) Submitted(fn func(ctx context.Context, raw map[string]any) (*page.Feedback, error)) *Form {
	f.root().submitted = fn
	return f
}

// Saving runs after validation, before the record is written. rec is the record being edited
// (on create, the new record); values are the validated values by field path. It
// may change values, which are then validated again.
func (f *Form) Saving(fn func(ctx context.Context, rec source.Record, values map[string]any) (*page.Feedback, error)) *Form {
	f.root().saving = fn
	return f
}

// Saved runs after the record is written, in the same transaction.
func (f *Form) Saved(fn func(ctx context.Context, rec source.Record) (*page.Feedback, error)) *Form {
	f.root().saved = fn
	return f
}

// Deleting runs before the record is deleted.
func (f *Form) Deleting(fn func(ctx context.Context, rec source.Record) (*page.Feedback, error)) *Form {
	f.root().deleting = fn
	return f
}

// Deleted runs after the record is deleted, in the same transaction.
func (f *Form) Deleted(fn func(ctx context.Context, rec source.Record) error) *Form {
	f.root().deleted = fn
	return f
}

// The Fire methods run a hook, or return nothing when it is not set.
//
// Plumbing used by brume.Admin.Resource; hosts declare forms through the builder methods only.
// These may change before v0.2.

// FireSubmitted runs the Submitted hook.
func (f *Form) FireSubmitted(ctx context.Context, raw map[string]any) (*page.Feedback, error) {
	if fn := f.root().submitted; fn != nil {
		return fn(ctx, raw)
	}
	return nil, nil
}

// FireSaving runs the Saving hook.
func (f *Form) FireSaving(ctx context.Context, rec source.Record, values map[string]any) (*page.Feedback, error) {
	if fn := f.root().saving; fn != nil {
		return fn(ctx, rec, values)
	}
	return nil, nil
}

// FireSaved runs the Saved hook.
func (f *Form) FireSaved(ctx context.Context, rec source.Record) (*page.Feedback, error) {
	if fn := f.root().saved; fn != nil {
		return fn(ctx, rec)
	}
	return nil, nil
}

// FireDeleting runs the Deleting hook.
func (f *Form) FireDeleting(ctx context.Context, rec source.Record) (*page.Feedback, error) {
	if fn := f.root().deleting; fn != nil {
		return fn(ctx, rec)
	}
	return nil, nil
}

// FireDeleted runs the Deleted hook.
func (f *Form) FireDeleted(ctx context.Context, rec source.Record) error {
	if fn := f.root().deleted; fn != nil {
		return fn(ctx, rec)
	}
	return nil
}
